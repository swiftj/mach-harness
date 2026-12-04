package verify

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mach/internal/cli"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/store"
)

// ---- mach verify do: the commands a check's driver calls ----
//
// A driver is a shell script (evidence/checks/<ID>/driver.sh) that capture runs with sh. It drives the app through
// these commands, each of which saves what it saw into the check's own folder with a name that says what it is
// (0.38.1 mach_verify.py, one function each). What a script needs (a response body, a saved file's path) is printed on
// standard output; a line saying what was done goes to standard error, so both end in the check's run.log. A command
// exits 1 when an expectation does not hold, so `set -e` and a plain `if` work; DRIVERS.md is the reference.
//
// The driver's context comes from the environment capture sets, under 0.38.1's names: MACH_BASE_URL, MACH_VERIFY_CHECK,
// MACH_VERIFY_CHECK_DIR, MACH_VERIFY_EVIDENCE, MACH_VERIFY_WORKDIR and MACH_VERIFY_KIT.

// The environment a driver runs in.
const (
	envBaseURL  = "MACH_BASE_URL"
	envCheck    = "MACH_VERIFY_CHECK"
	envCheckDir = "MACH_VERIFY_CHECK_DIR"
	envEvidence = "MACH_VERIFY_EVIDENCE"
	envWorkdir  = "MACH_VERIFY_WORKDIR"
	envKit      = "MACH_VERIFY_KIT"
)

// discoverLimit is how many paths discover lists at most (0.38.1 discover).
const discoverLimit = 60

// drv is one helper command's view of the driver that called it.
type drv struct {
	c *cli.Call
	n *Needs
}

func (d drv) env(name string) string {
	if d.c.Env == nil {
		return ""
	}
	return d.c.Env(name)
}

// abs is a path from the driver's environment or arguments, relative to the folder the command was run from.
func (d drv) abs(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(d.c.Dir, p)
}

func (d drv) baseURL() string { return strings.TrimRight(d.env(envBaseURL), "/") }

func (d drv) check() string {
	if id := d.env(envCheck); id != "" {
		return id
	}
	return "check"
}

func (d drv) workdir() string {
	if w := d.env(envWorkdir); w != "" {
		return d.abs(w)
	}
	return d.c.Dir
}

// folder is the check's evidence folder: everything a helper saves goes there.
func (d drv) folder() (string, error) {
	place := d.abs(d.env(envCheckDir))
	if place == "" {
		evidence := d.abs(d.env(envEvidence))
		if evidence == "" {
			evidence = d.c.Dir
		}
		place = filepath.Join(evidence, checksDir, d.check())
	}
	if err := os.MkdirAll(place, 0o755); err != nil {
		return "", fmt.Errorf("making the check's folder: %w", err)
	}
	return place, nil
}

// path is a file in the check's folder; the name stays inside the folder.
func (d drv) path(name string) (string, error) {
	clean := filepath.Base(filepath.FromSlash(name))
	if name == "" || clean == "." || clean == ".." || clean == string(filepath.Separator) {
		return "", refusal.Newf("bad-name", "'%s' is not a usable file name.", name).Then("Give a plain file name, such as cart-after-add.json.")
	}
	folder, err := d.folder()
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, clean), nil
}

var numbered = regexp.MustCompile(`^(\d{2,})-`)

// next is the file for one more piece of evidence: the name given (with suffix added when it has none), or the next
// number in the folder with a slug of label, as 0.38.1 named them (01-get-invites.http, 02-tool.log). Each helper is
// its own process, so the number is read from the folder; capture removes a check's earlier files first, so a capture
// counts from 01 as 0.38.1's did.
func (d drv) next(label, suffix, name string) (string, error) {
	if name != "" {
		if filepath.Ext(name) == "" {
			name += suffix
		}
		return d.path(name)
	}
	folder, err := d.folder()
	if err != nil {
		return "", err
	}
	high := 0
	if entries, err := os.ReadDir(folder); err == nil {
		for _, e := range entries {
			if m := numbered.FindStringSubmatch(e.Name()); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil && n > high {
					high = n
				}
			}
		}
	}
	for n := high + 1; ; n++ { // claimed with O_EXCL, so two helpers at once never write one file
		path := filepath.Join(folder, fmt.Sprintf("%02d-%s%s", n, slug(label), suffix))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			return path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
}

var nonWord = regexp.MustCompile(`[^A-Za-z0-9]+`)

func slug(text string) string {
	s := strings.ToLower(strings.Trim(nonWord.ReplaceAllString(text, "-"), "-"))
	if len(s) > 60 {
		s = s[:60]
	}
	if s == "" {
		return "item"
	}
	return s
}

// tell writes a line about what a helper did on standard error, tagged with the check.
func (d drv) tell(format string, args ...any) {
	d.c.Out.Note("[%s] %s", d.check(), fmt.Sprintf(format, args...))
}

// observe keeps a line in observed.txt in the check's folder and returns it as printed (0.38.1 note).
func (d drv) observe(text string) (string, error) {
	line := fmt.Sprintf("[%s] %s", d.check(), text)
	path, err := d.path(observedFile)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("keeping the note: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		return "", fmt.Errorf("keeping the note: %w", err)
	}
	return line, nil
}

// judge notes whether what the spec says was seen (0.38.1 expect) and refuses, so the command exits 1, when it was
// not. detail says what was seen instead.
func (d drv) judge(held bool, what, detail string) (string, error) {
	text := "seen: " + what
	if !held {
		text = "NOT seen: " + what
		if detail != "" {
			text += " (" + detail + ")"
		}
	}
	line, err := d.observe(text)
	if err != nil {
		return "", err
	}
	if !held {
		return "", refusal.New("not-seen", line).Then("It is kept in observed.txt in the check's folder, so a pass cannot be recorded for this check. " +
			"If the driver looked in the wrong place, fix it and capture again; otherwise record the check as failed with this folder as its evidence.")
	}
	return line, nil
}

// said is a helper's answer: words is what a script reads on standard output, fields what --json gives.
type said struct {
	words  string
	fields map[string]any
}

func (s *said) Words() string                { return strings.TrimSuffix(s.words, "\n") }
func (s *said) MarshalJSON() ([]byte, error) { return store.Marshal(s.fields) }

// signalled is the command's context, ended also when the driver's process group is asked to end (at capture's time
// limit, or when the verification is stopped), so a program a helper started is ended with it and never left behind.
func signalled(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// ---- the command group ----

type helper struct {
	name, args, summary string
	flags               func(fs *flag.FlagSet) any
	run                 func(d drv, f any) (any, error)
}

func (s *station) doCommand() *cli.Command {
	helpers := []helper{s.doHTTP(), s.doScreenshot(), s.doRun(), s.doExpect(), s.doSave(), s.doNote(), s.doWaitFor(), s.doPortOpen(),
		s.doDiscover(), s.doPath()}
	var subs []*cli.Command
	for _, h := range helpers {
		subs = append(subs, &cli.Command{Name: h.name, Args: h.args, Summary: h.summary, Flags: h.flags, NoProject: true,
			Run: func(c *cli.Call) (any, error) { return h.run(drv{c: c, n: s.n}, c.Flags) }})
	}
	return &cli.Command{Name: "do", Summary: "what a check's driver (a shell script that capture runs) calls to drive the app and keep what it saw", Sub: subs}
}

// ---- addresses: this machine only ----

// target is the full address of a path of the app (joined to MACH_BASE_URL) or of a local URL.
func (d drv) target(t string) (string, error) {
	if strings.Contains(t, "://") {
		if !isLocal(t) {
			return "", refusal.Newf("not-local", "%s is not on this machine. MACH drives the app on localhost only.", t).
				Then("Give a path of the app, such as /cart, or an address on localhost, 127.0.0.1 or ::1.")
		}
		return t, nil
	}
	base := d.baseURL()
	if base == "" {
		return "", refusal.New("no-app", "MACH started no app, so there is no base address ("+envBaseURL+" is not set).").
			Then("Give a full address on this machine, or set verify.run so MACH starts the app (mach verify save-run).")
	}
	if !strings.HasPrefix(t, "/") {
		t = "/" + t
	}
	return base + t, nil
}

// localOnly is an HTTP client that never leaves this machine: no proxy, and a redirect is followed only while it stays
// here (a redirect elsewhere is returned as the answer, not followed).
func localOnly(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: timeout}).DialContext},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !isLocal(req.URL.String()) || len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			return nil
		}}
}

// ---- http ----

type httpFlags struct {
	jsonBody, data, dataFile, name, print, what, expectText *string
	form, header                                            *cli.List
	expectStatus                                            *int
	timeout                                                 *float64
}

func (s *station) doHTTP() helper {
	return helper{name: "http", args: "<method> <path or local URL>",
		summary: "send one request to the app and save it with the whole response as a .http file; prints the response body",
		flags: func(fs *flag.FlagSet) any {
			return &httpFlags{jsonBody: fs.String("json-body", "", "a JSON body (Content-Type: application/json)"),
				data:         fs.String("data", "", "a body as given"),
				dataFile:     fs.String("data-file", "", "a body read from this file"),
				form:         list(fs, "form", "NAME=VALUE for a form body (repeatable)"),
				header:       list(fs, "header", "'Name: value' (repeatable)"),
				name:         fs.String("name", "", "the saved file's name in the check's folder (default: numbered, from the method and path)"),
				print:        fs.String("print", "body", "what to print: body, status or path (the saved file)"),
				expectStatus: fs.Int("expect-status", 0, "the status the spec expects; exits 1 when another comes back"),
				expectText:   fs.String("expect-text", "", "text the response body must contain; exits 1 when it does not"),
				what:         fs.String("what", "", "what the expectation shows, in the spec's words, for observed.txt"),
				timeout:      fs.Float64("timeout", 30, "seconds to wait for the answer")}
		},
		run: func(d drv, f any) (any, error) { return d.http(f.(*httpFlags)) }}
}

// response is what came back from one request.
type response struct {
	status  int
	headers http.Header
	body    []byte
	url     string
	file    string
}

func (d drv) http(f *httpFlags) (any, error) {
	if len(d.c.Args) != 2 {
		return nil, cli.Usagef("give the method and the path: mach verify do http GET /cart")
	}
	if !slices.Contains([]string{"body", "status", "path"}, *f.print) {
		return nil, cli.Usagef("--print is body, status or path")
	}
	if *f.what != "" && *f.expectStatus == 0 && *f.expectText == "" {
		return nil, cli.Usagef("--what says what --expect-status or --expect-text shows")
	}
	var body []byte
	headers := http.Header{}
	given := 0
	for _, set := range []bool{*f.jsonBody != "", *f.data != "", *f.dataFile != "", len(*f.form) > 0} {
		if set {
			given++
		}
	}
	if given > 1 {
		return nil, cli.Usagef("give one body: --json-body, --data, --data-file or --form")
	}
	switch {
	case *f.jsonBody != "":
		if !jsontext.Value(*f.jsonBody).IsValid() {
			return nil, refusal.Newf("bad-json", "--json-body is not JSON: %s", *f.jsonBody).Then(`Quote it for the shell, such as --json-body '{"item": 42}'.`)
		}
		body = []byte(*f.jsonBody)
		headers.Set("Content-Type", "application/json")
	case *f.data != "":
		body = []byte(*f.data)
	case *f.dataFile != "":
		data, err := os.ReadFile(d.abs(*f.dataFile))
		if err != nil {
			return nil, refusal.Newf("no-file", "Could not read %s: %v.", *f.dataFile, err)
		}
		body = data
	case len(*f.form) > 0:
		values := url.Values{}
		for _, item := range *f.form {
			k, v, ok := strings.Cut(item, "=")
			if !ok {
				return nil, cli.Usagef("--form takes NAME=VALUE; '%s' is not that", item)
			}
			values.Add(k, v)
		}
		body = []byte(values.Encode())
		headers.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, h := range *f.header {
		k, v, ok := strings.Cut(h, ":")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, cli.Usagef("--header takes 'Name: value'; '%s' is not that", h)
		}
		headers.Set(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	method := strings.ToUpper(d.c.Args[0])
	r, err := d.request(method, d.c.Args[1], headers, body, *f.name, *f.timeout)
	if err != nil {
		return nil, err
	}
	words := string(r.body)
	switch *f.print {
	case "status":
		words = strconv.Itoa(r.status)
	case "path":
		words = r.file
	}
	out := &said{words: words, fields: map[string]any{"status": r.status, "url": r.url, "file": r.file, "body": string(r.body)}}
	if *f.expectStatus != 0 {
		what := *f.what
		if what == "" {
			what = fmt.Sprintf("%s %s answers %d", method, d.c.Args[1], *f.expectStatus)
		}
		if _, err := d.judge(r.status == *f.expectStatus, what, fmt.Sprintf("it answered %d, not %d", r.status, *f.expectStatus)); err != nil {
			return nil, err
		}
	}
	if *f.expectText != "" {
		what := *f.what
		if what == "" {
			what = fmt.Sprintf("the answer to %s %s says %q", method, d.c.Args[1], *f.expectText)
		}
		if _, err := d.judge(bytes.Contains(r.body, []byte(*f.expectText)), what, fmt.Sprintf("the answer does not contain %q", *f.expectText)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// request sends one request and saves it with the whole response as a .http file (0.38.1 http). A 4xx or 5xx answer
// is an answer, not an error: it may be exactly what the spec expects.
func (d drv) request(method, t string, headers http.Header, body []byte, name string, timeout float64) (*response, error) {
	address, err := d.target(t)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 30
	}
	limit := time.Duration(timeout * float64(time.Second))
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(d.c, method, address, reader)
	if err != nil {
		return nil, refusal.Newf("bad-request", "%s %s cannot be sent: %v.", method, address, err)
	}
	req.Header = headers.Clone()
	resp, err := localOnly(limit).Do(req)
	if err != nil {
		return nil, refusal.Newf("no-answer", "No answer from %s %s: %v.", method, address, err).
			Then("Check that the app is running (MACH starts it from verify.run) and that the path is right.")
	}
	answer, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, refusal.Newf("no-answer", "The answer from %s %s broke off: %v.", method, address, err)
	}
	r := &response{status: resp.StatusCode, headers: resp.Header, body: answer, url: address}
	var dump strings.Builder
	fmt.Fprintf(&dump, "### %s\n%s %s\n", d.check(), method, address)
	writeHeaders(&dump, headers)
	if len(body) > 0 {
		fmt.Fprintf(&dump, "\n%s\n", strings.ToValidUTF8(string(body), "�"))
	}
	fmt.Fprintf(&dump, "\n--- response ---\nHTTP %d\n", r.status)
	writeHeaders(&dump, r.headers)
	fmt.Fprintf(&dump, "\n%s\n", strings.ToValidUTF8(string(answer), "�"))
	u, _ := url.Parse(address)
	r.file, err = d.next(method+"-"+u.Path, ".http", name)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(r.file, []byte(dump.String()), 0o644); err != nil {
		return nil, fmt.Errorf("saving the request: %w", err)
	}
	d.tell("%s %s -> %d (saved %s)", method, address, r.status, filepath.Base(r.file))
	return r, nil
}

func writeHeaders(w *strings.Builder, h http.Header) {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		for _, v := range h[k] {
			fmt.Fprintf(w, "%s: %s\n", k, v)
		}
	}
}

// ---- discover ----

type discoverFlags struct{ name *string }

func (s *station) doDiscover() helper {
	return helper{name: "discover", args: "[<start path>]",
		summary: "what the app answers, without reading its code: the start page and each same-origin link on it, one level deep, with its status",
		flags: func(fs *flag.FlagSet) any {
			return &discoverFlags{name: fs.String("name", "discovered.json", "the saved list's name in the check's folder")}
		},
		run: func(d drv, f any) (any, error) { return d.discover(*f.(*discoverFlags).name) }}
}

var linkRE = regexp.MustCompile(`(?i)(?:href|action)\s*=\s*["']([^"'#]+)`)

// discovered is one path the app answers.
type discovered struct {
	Path   string `json:"path"`
	Status any    `json:"status"` // the HTTP status, or "no answer: ..." (0.38.1's list)
}

// discover is 0.38.1 discover: for a verifier the builder left no entry points note, instead of guessing routes.
func (d drv) discover(name string) (any, error) {
	start := "/"
	if len(d.c.Args) > 0 {
		start = d.c.Args[0]
	}
	first, err := d.request("GET", start, http.Header{}, nil, "discover-start", 30)
	if err != nil {
		return nil, err
	}
	origin, _ := url.Parse(first.url)
	path := origin.Path
	if path == "" {
		path = "/"
	}
	seen := []discovered{{Path: path, Status: first.status}}
	client := localOnly(10 * time.Second)
	for _, m := range linkRE.FindAllStringSubmatch(string(first.body), -1) {
		link, err := origin.Parse(m[1])
		if err != nil || link.Scheme != origin.Scheme || link.Host != origin.Host {
			continue
		}
		p := link.Path
		if link.RawQuery != "" {
			p += "?" + link.RawQuery
		}
		if slices.ContainsFunc(seen, func(s discovered) bool { return s.Path == p }) {
			continue
		}
		var status any
		req, _ := http.NewRequestWithContext(d.c, "GET", link.String(), nil)
		if resp, err := client.Do(req); err != nil {
			status = "no answer: " + err.Error()
		} else {
			resp.Body.Close()
			status = resp.StatusCode
		}
		seen = append(seen, discovered{Path: p, Status: status})
		if len(seen) >= discoverLimit {
			break
		}
	}
	file, err := d.path(name)
	if err != nil {
		return nil, err
	}
	data, err := store.Marshal(seen)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return nil, fmt.Errorf("saving what the app answers: %w", err)
	}
	var lines []string
	for _, s := range seen {
		lines = append(lines, fmt.Sprintf("%v  %s", s.Status, s.Path))
	}
	d.tell("saved %s", filepath.Base(file))
	return &said{words: strings.Join(lines, "\n"), fields: map[string]any{"file": file, "paths": seen}}, nil
}

// ---- screenshot ----

type screenshotFlags struct {
	selector *string
	viewport *bool
	timeout  *float64
}

func (s *station) doScreenshot() helper {
	return helper{name: "screenshot", args: "<path or local URL> <name>",
		summary: "a PNG of a page of the app in the check's folder, through the Playwright command line; prints the file's path",
		flags: func(fs *flag.FlagSet) any {
			return &screenshotFlags{selector: fs.String("selector", "", "wait until this CSS selector is on the page before the picture"),
				viewport: fs.Bool("viewport", false, "only what fits in the window, not the whole page"),
				timeout:  fs.Float64("timeout", 30, "seconds for the page")}
		},
		run: func(d drv, f any) (any, error) { return d.screenshot(f.(*screenshotFlags)) }}
}

// playwright is the Playwright command line: the project's own first, then one on PATH (0.38.1 _playwright_cli).
func (d drv) playwright() string {
	for _, local := range []string{"playwright", "playwright.cmd"} {
		if p := filepath.Join(d.workdir(), "node_modules", ".bin", local); isFile(p) {
			return p
		}
	}
	return d.n.System.which("playwright")
}

// screenshot is 0.38.1 screenshot through the Playwright command line. When no browser can take it, it refuses as
// "no-screen" (0.38.1 NoScreen), so the driver can save the page as text instead.
func (d drv) screenshot(f *screenshotFlags) (any, error) {
	if len(d.c.Args) != 2 {
		return nil, cli.Usagef("give the page and a name: mach verify do screenshot /cart cart-after-add")
	}
	address, err := d.target(d.c.Args[0])
	if err != nil {
		return nil, err
	}
	name := d.c.Args[1]
	if ext := strings.ToLower(filepath.Ext(name)); ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
		name += ".png"
	}
	out, err := d.path(name)
	if err != nil {
		return nil, err
	}
	last := "no Playwright here"
	if cli := d.playwright(); cli != "" {
		argv := []string{cli, "screenshot"}
		if !*f.viewport {
			argv = append(argv, "--full-page")
		}
		if *f.selector != "" {
			argv = append(argv, "--wait-for-selector", *f.selector)
		}
		argv = append(argv, address, out)
		ctx, stop := signalled(d.c)
		defer stop()
		res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: d.workdir(), Env: d.c.Environ, Timeout: time.Duration((*f.timeout + 30) * float64(time.Second))})
		switch {
		case err != nil:
			last = err.Error()
		case res.TimedOut:
			last = fmt.Sprintf("Playwright was still running after %v seconds", *f.timeout+30)
		case res.Code == 0 && isFile(out):
			d.tell("screenshot of %s saved as %s", address, filepath.Base(out))
			return &said{words: out, fields: map[string]any{"file": out, "url": address}}, nil
		default:
			last = strings.TrimSpace(res.Stderr)
			if last == "" {
				last = strings.TrimSpace(res.Stdout)
			}
			if len(last) > 300 {
				last = last[len(last)-300:]
			}
		}
	}
	return nil, refusal.Newf("no-screen", "No screenshot of %s: %s.", address, last).
		Then(fmt.Sprintf("Save the page's HTML instead (mach verify do http GET %s --name %s.html) and say so in the record's note.",
			d.c.Args[0], strings.TrimSuffix(name, filepath.Ext(name))))
}

// ---- run ----

type runFlags struct {
	name, input, dir, expectExit, what, print *string
	env                                       *cli.List
	timeout                                   *float64
}

func (s *station) doRun() helper {
	return helper{name: "run", args: "-- <command> [<argument>...]",
		summary: "run one command (no shell) and save its transcript, and its exit code in exit-codes.json; prints its standard output",
		flags: func(fs *flag.FlagSet) any {
			return &runFlags{name: fs.String("name", "", "the transcript's name in the check's folder (default: numbered, from the command)"),
				input:      fs.String("input", "", "text for its standard input"),
				dir:        fs.String("dir", "", "the folder to run it in (default: the build's checkout)"),
				env:        list(fs, "env", "NAME=VALUE for it (repeatable)"),
				expectExit: fs.String("expect-exit", "", "the exit code the spec expects; exits 1 when another comes back"),
				what:       fs.String("what", "", "what --expect-exit shows, in the spec's words, for observed.txt"),
				print:      fs.String("print", "output", "what to print: output, errors, code or path (the transcript)"),
				timeout:    fs.Float64("timeout", 120, "seconds before it is stopped")}
		},
		run: func(d drv, f any) (any, error) { return d.run(f.(*runFlags)) }}
}

// exitCode is one entry of a check's exit-codes.json.
type exitCode struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exit_code"`
	Check    string `json:"check"`
}

// run is 0.38.1 run: the command's own exit code is what it saw, not a failure of the helper, unless --expect-exit
// says otherwise.
func (d drv) run(f *runFlags) (any, error) {
	argv := d.c.Args
	if len(argv) == 0 {
		return nil, cli.Usagef("name the command after --: mach verify do run -- ./tool count a.txt")
	}
	if !slices.Contains([]string{"output", "errors", "code", "path"}, *f.print) {
		return nil, cli.Usagef("--print is output, errors, code or path")
	}
	want := -1
	if *f.expectExit != "" {
		n, err := strconv.Atoi(*f.expectExit)
		if err != nil {
			return nil, cli.Usagef("--expect-exit is a number")
		}
		want = n
	} else if *f.what != "" {
		return nil, cli.Usagef("--what says what --expect-exit shows")
	}
	env := append([]string{}, d.c.Environ...)
	for _, item := range *f.env {
		k, v, ok := strings.Cut(item, "=")
		if !ok || !envNameRE.MatchString(k) {
			return nil, cli.Usagef("--env takes NAME=VALUE; '%s' is not that", item)
		}
		env = setEnv(env, k, v)
	}
	dir := d.workdir()
	if *f.dir != "" {
		dir = d.abs(*f.dir)
	}
	timeout := *f.timeout
	if timeout <= 0 {
		timeout = 120
	}
	cmd := proc.Cmd{Argv: argv, Dir: dir, Env: env, Timeout: time.Duration(timeout * float64(time.Second))}
	if *f.input != "" {
		cmd.Stdin = strings.NewReader(*f.input)
	}
	ctx, stop := signalled(d.c)
	defer stop()
	res, err := proc.Run(ctx, cmd)
	code, stdout, stderr := res.Code, res.Stdout, res.Stderr
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, fmt.Errorf("stopped while running %s", argv[0])
	case err != nil:
		code, stdout, stderr = 127, "", "Could not run it: "+err.Error()
	case res.TimedOut:
		stderr = fmt.Sprintf("Still running after %v seconds; stopped.", timeout)
	}
	shown := strings.Join(argv, " ")
	file, err := d.next(filepath.Base(argv[0]), ".log", *f.name)
	if err != nil {
		return nil, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "$ %s\n", shown)
	if *f.input != "" {
		fmt.Fprintf(&text, "(standard input: %q)\n", *f.input)
	}
	fmt.Fprintf(&text, "\n--- standard output ---\n%s\n\n--- standard error ---\n%s\n\nexit code: %d\nseconds: %v\n",
		strings.TrimRight(stdout, " \t\r\n"), strings.TrimRight(stderr, " \t\r\n"), code, seconds(res.Took))
	if err := os.WriteFile(file, []byte(text.String()), 0o644); err != nil {
		return nil, fmt.Errorf("saving the transcript: %w", err)
	}
	if err := d.addExitCode(exitCode{Command: shown, ExitCode: code, Check: d.check()}); err != nil {
		return nil, err
	}
	d.tell("$ %s -> exit %d (saved %s)", shown, code, filepath.Base(file))
	words := stdout
	switch *f.print {
	case "errors":
		words = stderr
	case "code":
		words = strconv.Itoa(code)
	case "path":
		words = file
	}
	if want >= 0 {
		what := *f.what
		if what == "" {
			what = fmt.Sprintf("%s ends with exit code %d", shown, want)
		}
		if _, err := d.judge(code == want, what, fmt.Sprintf("it ended with %d", code)); err != nil {
			return nil, err
		}
	}
	return &said{words: words, fields: map[string]any{"command": shown, "exit_code": code, "stdout": stdout, "stderr": stderr, "file": file}}, nil
}

// addExitCode adds one entry to the check's exit-codes.json; a file that is not a list starts again.
func (d drv) addExitCode(e exitCode) error {
	path, err := d.path(exitCodesFile)
	if err != nil {
		return err
	}
	var listed []exitCode
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &listed) != nil {
			listed = nil
		}
	}
	listed = append(listed, e)
	data, err := store.Marshal(listed)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ---- expect ----

type expectFlags struct {
	text, file, field, equals, matches, held *string
	contains, lacks                          *cli.List
}

func (s *station) doExpect() helper {
	return helper{name: "expect", args: "<what the spec says, in its words>",
		summary: "note in observed.txt whether what the spec says was seen; exits 1 when it was not",
		flags: func(fs *flag.FlagSet) any {
			return &expectFlags{text: fs.String("text", "", "the text to look in (default: standard input)"),
				file:     fs.String("file", "", "a file to look in"),
				field:    fs.String("field", "", "look at one value of JSON text, by a dotted path such as items.0.name"),
				contains: list(fs, "contains", "text that must be there (repeatable)"),
				lacks:    list(fs, "lacks", "text that must not be there (repeatable)"),
				equals:   fs.String("equals", "", "what the text (or the field) must be, exactly, leading and trailing space aside"),
				matches:  fs.String("matches", "", "a regular expression the text must match"),
				held:     fs.String("held", "", "yes or no, worked out by the driver itself")}
		},
		run: func(d drv, f any) (any, error) { return d.expect(f.(*expectFlags)) }}
}

func (d drv) expect(f *expectFlags) (any, error) {
	what := strings.Join(d.c.Args, " ")
	if strings.TrimSpace(what) == "" {
		return nil, cli.Usagef("say what the spec says: mach verify do expect \"the cart shows 1 item\" --text \"$page\" --contains \"1 item\"")
	}
	compares := len(*f.contains) > 0 || len(*f.lacks) > 0 || *f.equals != "" || *f.matches != ""
	if *f.held != "" {
		if compares || *f.text != "" || *f.file != "" || *f.field != "" {
			return nil, cli.Usagef("--held stands alone")
		}
		var held bool
		switch strings.ToLower(*f.held) {
		case "yes", "true", "1":
			held = true
		case "no", "false", "0":
		default:
			return nil, cli.Usagef("--held is yes or no")
		}
		line, err := d.judge(held, what, "")
		if err != nil {
			return nil, err
		}
		return &said{words: line, fields: map[string]any{"seen": true, "note": line}}, nil
	}
	if !compares {
		return nil, cli.Usagef("say what to look for: --contains, --lacks, --equals, --matches, or --held yes|no")
	}
	if *f.text != "" && *f.file != "" {
		return nil, cli.Usagef("give --text or --file, not both")
	}
	var subject string
	switch {
	case *f.text != "":
		subject = *f.text
	case *f.file != "":
		data, err := os.ReadFile(d.abs(*f.file))
		if err != nil {
			return nil, refusal.Newf("no-file", "Could not read %s: %v.", *f.file, err)
		}
		subject = string(data)
	default:
		if d.c.Stdin == nil {
			return nil, cli.Usagef("give --text or --file")
		}
		data, err := io.ReadAll(d.c.Stdin)
		if err != nil {
			return nil, fmt.Errorf("reading standard input: %w", err)
		}
		subject = string(data)
	}
	held, detail := true, ""
	fail := func(why string) {
		if held {
			held, detail = false, why
		}
	}
	if *f.field != "" {
		value, ok := field(subject, *f.field)
		if !ok {
			fail(fmt.Sprintf("there is no %s in it", *f.field))
		}
		subject = value
	}
	if held {
		for _, s := range *f.contains {
			if !strings.Contains(subject, s) {
				fail(fmt.Sprintf("it does not contain %q", s))
			}
		}
		for _, s := range *f.lacks {
			if strings.Contains(subject, s) {
				fail(fmt.Sprintf("it contains %q", s))
			}
		}
		if *f.equals != "" && strings.TrimSpace(subject) != strings.TrimSpace(*f.equals) {
			fail(fmt.Sprintf("it is %q", cut(strings.TrimSpace(subject), 120)))
		}
		if *f.matches != "" {
			re, err := regexp.Compile(*f.matches)
			if err != nil {
				return nil, cli.Usagef("--matches is not a regular expression: %v", err)
			}
			if !re.MatchString(subject) {
				fail(fmt.Sprintf("it does not match %s", *f.matches))
			}
		}
	}
	line, err := d.judge(held, what, detail)
	if err != nil {
		return nil, err
	}
	return &said{words: line, fields: map[string]any{"seen": true, "note": line}}, nil
}

// field is one value of JSON text by a dotted path (a number picks from a list): a string as it is, anything else as
// compact JSON.
func field(text, path string) (string, bool) {
	var v any
	if json.Unmarshal([]byte(text), &v) != nil {
		return "", false
	}
	for _, part := range strings.Split(path, ".") {
		switch node := v.(type) {
		case map[string]any:
			next, ok := node[part]
			if !ok {
				return "", false
			}
			v = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node) {
				return "", false
			}
			v = node[i]
		default:
			return "", false
		}
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return "", false
	}
	return string(data), true
}

// ---- save, note, path ----

type saveFlags struct{ text, file *string }

func (s *station) doSave() helper {
	return helper{name: "save", args: "<name>", summary: "save text or a file into the check's folder; prints the saved file's path",
		flags: func(fs *flag.FlagSet) any {
			return &saveFlags{text: fs.String("text", "", "the text to save (default: standard input)"), file: fs.String("file", "", "a file to copy in")}
		},
		run: func(d drv, f any) (any, error) { return d.save(f.(*saveFlags)) }}
}

func (d drv) save(f *saveFlags) (any, error) {
	if len(d.c.Args) != 1 {
		return nil, cli.Usagef("name the file: mach verify do save db-after.json --file /tmp/dump.json")
	}
	if *f.text != "" && *f.file != "" {
		return nil, cli.Usagef("give --text or --file, not both")
	}
	target, err := d.path(d.c.Args[0])
	if err != nil {
		return nil, err
	}
	var data []byte
	switch {
	case *f.text != "":
		data = []byte(*f.text)
	case *f.file != "":
		if data, err = os.ReadFile(d.abs(*f.file)); err != nil {
			return nil, refusal.Newf("no-file", "Could not read %s: %v.", *f.file, err)
		}
	case d.c.Stdin != nil:
		if data, err = io.ReadAll(d.c.Stdin); err != nil {
			return nil, fmt.Errorf("reading standard input: %w", err)
		}
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return nil, fmt.Errorf("saving %s: %w", d.c.Args[0], err)
	}
	d.tell("saved %s", filepath.Base(target))
	return &said{words: target, fields: map[string]any{"file": target, "bytes": len(data)}}, nil
}

func (s *station) doNote() helper {
	return helper{name: "note", args: "<text>", summary: "print an observation and keep it in observed.txt in the check's folder",
		run: func(d drv, _ any) (any, error) {
			text := strings.Join(d.c.Args, " ")
			if strings.TrimSpace(text) == "" {
				return nil, cli.Usagef("say what was observed: mach verify do note \"the cart shows 1 item\"")
			}
			line, err := d.observe(text)
			if err != nil {
				return nil, err
			}
			return &said{words: line, fields: map[string]any{"note": line}}, nil
		}}
}

func (s *station) doPath() helper {
	return helper{name: "path", args: "<name>", summary: "print the path of a file in the check's folder, for a program that writes evidence itself",
		run: func(d drv, _ any) (any, error) {
			if len(d.c.Args) != 1 {
				return nil, cli.Usagef("name the file: mach verify do path report.pdf")
			}
			p, err := d.path(d.c.Args[0])
			if err != nil {
				return nil, err
			}
			return &said{words: p, fields: map[string]any{"file": p}}, nil
		}}
}

// ---- wait-for and port-open ----

type waitFlags struct {
	url, contains, file *string
	status, port        *int
	timeout, every      *float64
}

func (s *station) doWaitFor() helper {
	return helper{name: "wait-for", args: "<what> (--url PATH | --port N | --file NAME | -- <command>...)",
		summary: "ask again until something is so or the time is up; notes the answer, and exits 1 when it did not happen",
		flags: func(fs *flag.FlagSet) any {
			return &waitFlags{url: fs.String("url", "", "a path of the app (or a local URL) that answers"),
				status:   fs.Int("status", 0, "with --url: the status it must answer"),
				contains: fs.String("contains", "", "with --url: text its answer must contain"),
				port:     fs.Int("port", 0, "a port on this machine that accepts a connection"),
				file:     fs.String("file", "", "a file that exists (relative to the folder the driver runs in)"),
				timeout:  fs.Float64("timeout", 30, "seconds to wait"),
				every:    fs.Float64("every", 0.5, "seconds between two tries")}
		},
		run: func(d drv, f any) (any, error) { return d.waitFor(f.(*waitFlags)) }}
}

func (d drv) waitFor(f *waitFlags) (any, error) {
	if len(d.c.Args) == 0 {
		return nil, cli.Usagef("say what to wait for: mach verify do wait-for \"the order is shipped\" --url /orders/1 --contains shipped")
	}
	what, command := d.c.Args[0], d.c.Args[1:]
	kinds := 0
	for _, set := range []bool{*f.url != "", *f.port != 0, *f.file != "", len(command) > 0} {
		if set {
			kinds++
		}
	}
	if kinds != 1 {
		return nil, cli.Usagef("give one thing to wait for: --url, --port, --file, or a command after --")
	}
	var cond func(ctx context.Context) bool
	switch {
	case *f.url != "":
		address, err := d.target(*f.url)
		if err != nil {
			return nil, err
		}
		client := localOnly(5 * time.Second)
		cond = func(ctx context.Context) bool {
			req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
			if err != nil {
				return false
			}
			resp, err := client.Do(req)
			if err != nil {
				return false
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			return (*f.status == 0 || resp.StatusCode == *f.status) && (*f.contains == "" || bytes.Contains(body, []byte(*f.contains)))
		}
	case *f.port != 0:
		cond = func(context.Context) bool { return portOpen(*f.port) }
	case *f.file != "":
		path := d.abs(*f.file)
		cond = func(context.Context) bool { _, err := os.Stat(path); return err == nil }
	default:
		cond = func(ctx context.Context) bool {
			res, err := proc.Run(ctx, proc.Cmd{Argv: command, Dir: d.workdir(), Env: d.c.Environ, Timeout: 10 * time.Second})
			return err == nil && res.Code == 0
		}
	}
	timeout, every := *f.timeout, *f.every
	if timeout <= 0 {
		timeout = 30
	}
	if every <= 0 {
		every = 0.5
	}
	sig, stop := signalled(d.c)
	defer stop()
	ctx, cancel := context.WithTimeout(sig, time.Duration(timeout*float64(time.Second)))
	defer cancel()
	for {
		if cond(ctx) {
			line, err := d.observe("waited for " + what + ": yes")
			if err != nil {
				return nil, err
			}
			return &said{words: line, fields: map[string]any{"happened": true, "note": line}}, nil
		}
		select {
		case <-ctx.Done():
			if sig.Err() != nil {
				return nil, fmt.Errorf("stopped while waiting for %s", what)
			}
			line, err := d.observe(fmt.Sprintf("waited %v seconds for %s: it did not happen", timeout, what))
			if err != nil {
				return nil, err
			}
			return nil, refusal.New("did-not-happen", line).Then("It is kept in observed.txt. Read app.log in the check's folder after the capture, " +
				"or wait longer with --timeout.")
		case <-time.After(time.Duration(every * float64(time.Second))):
		}
	}
}

type portFlags struct{ host *string }

func (s *station) doPortOpen() helper {
	return helper{name: "port-open", args: "<port>", summary: "whether a port on this machine accepts a connection: prints open, or exits 1",
		flags: func(fs *flag.FlagSet) any {
			return &portFlags{host: fs.String("host", "127.0.0.1", "the address on this machine: localhost, 127.0.0.1 or ::1")}
		},
		run: func(d drv, f any) (any, error) {
			host := *f.(*portFlags).host
			if len(d.c.Args) != 1 {
				return nil, cli.Usagef("name the port: mach verify do port-open 5432")
			}
			port, err := strconv.Atoi(d.c.Args[0])
			if err != nil || port < 1 || port > 65535 {
				return nil, cli.Usagef("a port is a number from 1 to 65535")
			}
			if !isLocal("http://" + net.JoinHostPort(host, "1")) {
				return nil, refusal.Newf("not-local", "%s is not on this machine. MACH drives the app on localhost only.", host)
			}
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
			if err != nil {
				return nil, refusal.Newf("port-closed", "Nothing accepts a connection on %s port %d.", host, port)
			}
			conn.Close()
			return &said{words: "open", fields: map[string]any{"open": true, "port": port, "host": host}}, nil
		}}
}
