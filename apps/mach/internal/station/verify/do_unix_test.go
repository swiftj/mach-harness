//go:build unix

package verify

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The helper commands a driver calls (0.38.1 mach_verify.py, tests/test_verify_faster.py HelperTest), each run as the
// driver would, with the context capture gives in the environment. The app is a server this test starts on a local port.

type doFx struct {
	t      *testing.T
	p      *testkit.Project
	folder string
	sys    *System
}

func newDo(t *testing.T) *doFx {
	t.Helper()
	t.Parallel()
	p := testkit.New(t)
	d := &doFx{t: t, p: p, folder: filepath.Join(p.Dir, "evidence", checksDir, "AC-07"), sys: &System{Which: func(string) string { return "" }}}
	p.Env[envCheck] = "AC-07"
	p.Env[envCheckDir] = d.folder
	p.Env[envEvidence] = filepath.Join(p.Dir, "evidence")
	p.Env[envWorkdir] = p.Dir
	d.rebuild()
	return d
}

func (d *doFx) rebuild() { d.p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{System: *d.sys})} }

// app is a local server for the helpers to drive; its address becomes MACH_BASE_URL.
func (d *doFx) app() *httptest.Server {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/items":
			fmt.Fprint(w, `{"items": [{"name": "tea", "count": 2}], "total": 1}`)
		case "/echo":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Seen-Type", r.Header.Get("Content-Type"))
			w.Header().Set("X-Seen-Token", r.Header.Get("X-Test"))
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, "%s %s", r.Method, body)
		case "/away":
			http.Redirect(w, r, "https://example.com/", http.StatusFound)
		case "/here":
			http.Redirect(w, r, "/items", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	d.t.Cleanup(site.Close)
	d.p.Env[envBaseURL] = site.URL + "/"
	return site
}

// do runs one helper and returns its answer.
func (d *doFx) do(args ...string) map[string]any {
	d.t.Helper()
	got := map[string]any{}
	d.p.Mach(append([]string{"verify", "do"}, args...)...).OK().Into(&got)
	return got
}

// not runs one helper that must exit 1 under code and returns its message.
func (d *doFx) not(code string, args ...string) string {
	d.t.Helper()
	msg, next := d.p.Mach(append([]string{"verify", "do"}, args...)...).Refused(code)
	return msg + " " + next
}

func (d *doFx) read(name string) string {
	d.t.Helper()
	data, err := os.ReadFile(filepath.Join(d.folder, name))
	if err != nil {
		d.t.Fatal(err)
	}
	return string(data)
}

func (d *doFx) files() string {
	entries, _ := os.ReadDir(d.folder)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, ",")
}

func TestHTTPSavesTheRequestAndTheWholeResponse(t *testing.T) {
	d := newDo(t)
	d.app()
	got := d.do("http", "GET", "/items")
	eq(t, got["status"], any(float64(200)))
	has(t, got["body"].(string), `"total": 1`)
	saved := d.read("01-get-items.http")
	has(t, saved, "### AC-07\nGET http://127.0.0.1:")
	has(t, saved, "/items\n\n--- response ---\nHTTP 200\n")
	has(t, saved, `{"items": [{"name": "tea", "count": 2}], "total": 1}`)
	// A JSON body, a header, a form; numbered on; a name of the driver's own.
	sent := d.do("http", "POST", "echo", "--json-body", `{"item": 42}`, "--header", "X-Test: synthetic")
	eq(t, sent["body"], any(`POST {"item": 42}`))
	echo := d.read("02-post-echo.http")
	has(t, echo, "Content-Type: application/json\nX-Test: synthetic\n\n{\"item\": 42}\n")
	has(t, echo, "HTTP 201\n")
	has(t, echo, "X-Seen-Type: application/json\n")
	form := d.do("http", "put", "/echo", "--form", "a=1", "--form", "b=two words", "--name", "form-sent")
	eq(t, form["body"], any("PUT a=1&b=two+words"))
	has(t, d.read("form-sent.http"), "Content-Type: application/x-www-form-urlencoded")
	// A 4xx is an answer, not a failure; --print says what the script reads.
	eq(t, d.do("http", "GET", "/nothing")["status"], any(float64(404)))
	eq(t, d.files(), "01-get-items.http,02-post-echo.http,03-get-nothing.http,form-sent.http")
	// What a driver reads: words, not JSON.
	eq(t, d.words("http", "GET", "/nothing", "--print", "status"), "404\n")
	eq(t, d.words("http", "GET", "/items", "--print", "path"), filepath.Join(d.folder, "05-get-items.http")+"\n")
	eq(t, d.words("http", "GET", "/items"), `{"items": [{"name": "tea", "count": 2}], "total": 1}`+"\n")
}

// words runs a helper as a driver does, without --json, and returns its standard output.
func (d *doFx) words(args ...string) string {
	d.t.Helper()
	var out, errs strings.Builder
	code := cli.Run(d.t.Context(), d.p.Root, append([]string{"verify", "do"}, args...), cli.IO{Stdout: &out, Stderr: &errs,
		Stdin: strings.NewReader(""), Env: func(name string) string { return d.p.Env[name] }, Environ: d.p.Environ(), Now: d.p.Now, Dir: d.p.Dir})
	if code != 0 {
		d.t.Fatalf("ended with %d: %s %s", code, out.String(), errs.String())
	}
	return out.String()
}

func TestHTTPExpectationsExitOneWhenTheyDoNotHold(t *testing.T) {
	d := newDo(t)
	d.app()
	d.do("http", "GET", "/items", "--expect-status", "200", "--expect-text", `"tea"`, "--what", "the list has tea")
	has(t, d.not("not-seen", "http", "GET", "/nothing", "--expect-status", "200", "--what", "the page is there"),
		"[AC-07] NOT seen: the page is there (it answered 404, not 200)")
	has(t, d.not("not-seen", "http", "GET", "/items", "--expect-text", "coffee"), `NOT seen: the answer to GET /items says "coffee"`)
	observed := d.read(observedFile)
	has(t, observed, "[AC-07] seen: the list has tea\n")
	has(t, observed, "[AC-07] NOT seen: the page is there")
	// The request is saved all the same: it is the evidence of what was not seen.
	has(t, d.read("02-get-nothing.http"), "HTTP 404")
}

// The local-only rule: no request leaves this machine, a redirect included.
func TestNothingLeavesThisMachine(t *testing.T) {
	d := newDo(t)
	d.app()
	has(t, d.not("not-local", "http", "GET", "https://example.com/"), "https://example.com/ is not on this machine. MACH drives the app on localhost only.")
	has(t, d.not("not-local", "http", "GET", "http://10.0.0.2:8080/admin"), "not on this machine")
	has(t, d.not("not-local", "screenshot", "http://example.com/", "home"), "not on this machine")
	has(t, d.not("not-local", "wait-for", "the site", "--url", "https://example.com/"), "not on this machine")
	has(t, d.not("not-local", "port-open", "443", "--host", "example.com"), "not on this machine")
	eq(t, d.do("http", "GET", "/away")["status"], any(float64(302))) // a redirect off this machine is not followed
	has(t, d.read("01-get-away.http"), "Location: https://example.com/")
	eq(t, d.do("http", "GET", "/here")["status"], any(float64(200))) // one that stays here is
	// Without an app there is no base address; a full local address still works.
	delete(d.p.Env, envBaseURL)
	has(t, d.not("no-app", "http", "GET", "/items"), "MACH started no app")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	has(t, d.not("no-answer", "http", "GET", "http://"+closed+"/"), "No answer from GET http://"+closed+"/")
}

func TestRunSavesATranscriptAndItsExitCode(t *testing.T) {
	d := newDo(t)
	got := d.do("run", "--", "sh", "-c", "echo out; echo err >&2; exit 3")
	eq(t, got["exit_code"], any(float64(3)))
	eq(t, got["stdout"], any("out\n"))
	log := d.read("01-sh.log")
	has(t, log, "$ sh -c echo out; echo err >&2; exit 3\n\n--- standard output ---\nout\n\n--- standard error ---\nerr\n\nexit code: 3\n")
	eq(t, d.words("run", "--input", "yes", "--", "cat"), "yes\n")
	has(t, d.read("02-cat.log"), `(standard input: "yes")`)
	eq(t, d.words("run", "--print", "code", "--", "sh", "-c", "exit 4"), "4\n")
	eq(t, d.words("run", "--env", "SEATS=5", "--", "sh", "-c", "echo $SEATS; pwd -P"), "5\n"+d.p.Dir+"\n")
	has(t, d.not("not-seen", "run", "--expect-exit", "0", "--what", "the tool accepts the file", "--", "sh", "-c", "exit 2"),
		"NOT seen: the tool accepts the file (it ended with 2)")
	timedOut := d.do("run", "--timeout", "1", "--", "sleep", "20")
	eq(t, timedOut["exit_code"], any(float64(124)))
	has(t, timedOut["stderr"].(string), "Still running after 1 seconds; stopped.")
	missing := d.do("run", "--", "no-such-program-here")
	eq(t, missing["exit_code"], any(float64(127)))
	var codes []exitCode
	if err := json.Unmarshal([]byte(d.read(exitCodesFile)), &codes); err != nil {
		t.Fatal(err)
	}
	eq(t, len(codes), 7)
	eq(t, codes[0], exitCode{Command: "sh -c echo out; echo err >&2; exit 3", ExitCode: 3, Check: "AC-07"})
	eq(t, codes[6].ExitCode, 127)
}

func TestExpect(t *testing.T) {
	d := newDo(t)
	page := `{"items": [{"name": "tea", "count": 2}], "message": "Invitation sent to sam@example.com"}`
	eq(t, d.words("expect", "the exact message", "--text", page, "--contains", "Invitation sent to sam@example.com"), "[AC-07] seen: the exact message\n")
	d.do("expect", "no error is shown", "--text", page, "--lacks", "Error")
	d.do("expect", "two of tea", "--text", page, "--field", "items.0.count", "--equals", "2")
	d.do("expect", "the item is tea", "--text", page, "--field", "items.0.name", "--equals", "tea")
	d.do("expect", "an address", "--text", page, "--matches", `\w+@example\.com`)
	store.WriteFile(filepath.Join(d.p.Dir, "page.html"), []byte("<p>4 of 5 seats</p>"), 0o644)
	d.do("expect", "4 of 5 seats", "--file", "page.html", "--contains", "4 of 5")
	d.do("expect", "worked out by the driver", "--held", "yes")
	has(t, d.not("not-seen", "expect", "three of tea", "--text", page, "--field", "items.0.count", "--equals", "3"), `NOT seen: three of tea (it is "2")`)
	has(t, d.not("not-seen", "expect", "a price", "--text", page, "--field", "items.0.price", "--equals", "3"), "there is no items.0.price in it")
	has(t, d.not("not-seen", "expect", "no address", "--text", page, "--lacks", "@example.com"), `it contains "@example.com"`)
	has(t, d.not("not-seen", "expect", "worked out by the driver", "--held", "no"), "NOT seen: worked out by the driver")
	eq(t, d.p.Mach("verify", "do", "expect", "nothing to look for", "--text", page).Code, 2)
	observed := d.read(observedFile)
	eq(t, strings.Count(observed, "] seen: "), 7)
	eq(t, strings.Count(observed, "] NOT seen: "), 4)
}

func TestSaveNoteAndPathStayInTheChecksFolder(t *testing.T) {
	d := newDo(t)
	eq(t, d.words("save", "db-after.json", "--text", `{"seats": 4}`), filepath.Join(d.folder, "db-after.json")+"\n")
	eq(t, d.read("db-after.json"), `{"seats": 4}`)
	store.WriteFile(filepath.Join(d.p.Dir, "dump.txt"), []byte("rows: 4\n"), 0o644)
	d.do("save", "../../dump.txt", "--file", "dump.txt") // the name stays inside the folder
	eq(t, d.read("dump.txt"), "rows: 4\n")
	eq(t, d.words("note", "the", "cart", "shows 1 item"), "[AC-07] the cart shows 1 item\n")
	eq(t, d.read(observedFile), "[AC-07] the cart shows 1 item\n")
	eq(t, d.words("path", "report.pdf"), filepath.Join(d.folder, "report.pdf")+"\n")
	d.not("bad-name", "path", "..")
	// Without a check's folder, a check's files go under the evidence folder, as 0.38.1's did.
	delete(d.p.Env, envCheckDir)
	delete(d.p.Env, envCheck)
	eq(t, d.words("path", "x.txt"), filepath.Join(d.p.Dir, "evidence", checksDir, "check", "x.txt")+"\n")
}

func TestWaitForAndPortOpen(t *testing.T) {
	d := newDo(t)
	site := d.app()
	defer site.Close()
	port := site.Listener.Addr().(*net.TCPAddr).Port
	d.do("wait-for", "the list", "--url", "/items", "--status", "200", "--contains", "tea", "--timeout", "5")
	d.do("wait-for", "the port", "--port", fmt.Sprint(port), "--timeout", "5")
	store.WriteFile(filepath.Join(d.p.Dir, "ready.flag"), []byte("x"), 0o644)
	d.do("wait-for", "the flag", "--file", "ready.flag", "--timeout", "5")
	d.do("wait-for", "the command", "--timeout", "5", "--", "sh", "-c", "exit 0")
	has(t, d.not("did-not-happen", "wait-for", "the missing page", "--url", "/nothing", "--status", "200", "--timeout", "0.3", "--every", "0.1"),
		"waited 0.3 seconds for the missing page: it did not happen")
	observed := d.read(observedFile)
	has(t, observed, "[AC-07] waited for the list: yes\n")
	has(t, observed, "[AC-07] waited 0.3 seconds for the missing page: it did not happen\n")
	eq(t, d.words("port-open", fmt.Sprint(port)), "open\n")
	// A port that is taken and not listening: nothing accepts a connection, and no other program can take it meanwhile.
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	bound, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	closed := bound.(*syscall.SockaddrInet4).Port
	has(t, d.not("port-closed", "port-open", fmt.Sprint(closed)), "Nothing accepts a connection")
}

// A screenshot goes through the Playwright command line; here a stand-in, so no browser starts.
func TestScreenshotThroughPlaywrightOrNoScreen(t *testing.T) {
	d := newDo(t)
	d.app()
	bin := t.TempDir()
	good, bad := filepath.Join(bin, "good"), filepath.Join(bin, "bad")
	store.WriteFile(good, []byte("#!/bin/sh\necho \"$@\" > \"$0.args\"\nfor a; do last=$a; done\necho png > \"$last\"\n"), 0o755)
	store.WriteFile(bad, []byte("#!/bin/sh\necho \"browserType.launch: Executable doesn't exist\" >&2\nexit 1\n"), 0o755)
	has(t, d.not("no-screen", "screenshot", "/items", "list"), "no Playwright here")
	d.sys.Which = func(name string) string {
		if name == "playwright" {
			return good
		}
		return ""
	}
	d.rebuild()
	eq(t, d.words("screenshot", "/items", "list", "--selector", ".list"), filepath.Join(d.folder, "list.png")+"\n")
	eq(t, d.read("list.png"), "png\n")
	args, _ := os.ReadFile(good + ".args")
	has(t, string(args), "screenshot --full-page --wait-for-selector .list http://127.0.0.1:")
	d.sys.Which = func(string) string { return bad }
	d.rebuild()
	msg := d.not("no-screen", "screenshot", "/items", "after.jpg")
	has(t, msg, "No screenshot of http://127.0.0.1:")
	has(t, msg, "Executable doesn't exist")
	has(t, msg, "mach verify do http GET /items --name after.html")
}

func TestDiscoverListsWhatTheAppAnswers(t *testing.T) {
	d := newDo(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<a href="/team">Team</a> <form action="/invite?x=1"></form> <a href="https://example.com/x">x</a> <a href="/team#top">again</a>`)
		case "/team":
			fmt.Fprint(w, "team")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	d.p.Env[envBaseURL] = site.URL
	eq(t, d.words("discover"), "200  /\n200  /team\n404  /invite?x=1\n")
	var found []discovered
	if err := json.Unmarshal([]byte(d.read("discovered.json")), &found); err != nil {
		t.Fatal(err)
	}
	eq(t, len(found), 3)
	has(t, d.read("discover-start.http"), "HTTP 200")
}

// A driver finds this program as mach: its own folder when it is named mach (an install's .factory/bin), else a mach
// in the project's cache that hands everything to it.
func TestADriverFindsThisProgramAsMach(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	named := filepath.Join(t.TempDir(), "bin", "mach")
	dir, err := machDir(project, System{Self: func() (string, error) { return named, nil }})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, dir, filepath.Dir(named))
	other := "/opt/it's here/mach-darwin-arm64"
	dir, err = machDir(project, System{Self: func() (string, error) { return other, nil }})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, dir, store.In(project).Cache("mach-verify", "bin"))
	data, _ := os.ReadFile(filepath.Join(dir, "mach"))
	eq(t, string(data), "#!/bin/sh\nexec '/opt/it'\\''s here/mach-darwin-arm64' \"$@\"\n")
	env := withPath([]string{"HOME=/h", "PATH=/usr/bin:/bin"}, "/first")
	eq(t, join(env), "HOME=/h,PATH=/first:/usr/bin:/bin")
	eq(t, join(withPath([]string{"Path=C:\\Windows"}, "/first")), "Path=/first:C:\\Windows")
}
