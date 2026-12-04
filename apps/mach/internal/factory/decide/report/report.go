// Package report files MACH's own defects as GitHub issues, only on a person's yes (`mach report`, M14 part E).
//
//	report [<fault-id>] ["<what went wrong>"]   preview: the exact title and body, and a code that expires
//	report ... --print                          only print the text, for a person to file by hand
//	report --confirm <code>                     file exactly the previewed text (checked by its SHA-256)
//	report ... --new                            preview a new issue even when an open one has the same fingerprint
//
// The text comes from one fixed template: what happened; the command; MACH's version and how it is installed; the
// failure's kind, its scrubbed message and MACH's own frames; how many times and when; the doctor's findings as check
// names and states only; the platform; and, when the person gave them, their own words, bounded and made inert. The
// finished text is redacted once more and refused if anything shaped like a credential is still found.
//
// It goes to report.repository (default swiftj/mach-harness, owner/name on github.com) with gh, and nowhere else.
// Before a preview offers a new issue it searches that repository's open issues for the fault's fingerprint, carried in
// a hidden marker in the body; when one is found it offers a short fixed comment there instead. The mach:self-report
// label is added only if it already exists there. The gh commands it runs are exactly: auth status --hostname
// github.com, issue list (search), label list (search), issue create and issue comment, each with --repo
// github.com/<owner>/<name>.
//
// This package is the one writer of pending-report.json, beside the fault records in the same private folder.
package report

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/fault"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/scan"
	"mach/internal/store"
)

const (
	// DefaultRepository is where reports go unless report.repository names another.
	DefaultRepository = "swiftj/mach-harness"
	// Label is added to a new issue only where the repository already has it.
	Label         = "mach:self-report"
	host          = "github.com"
	confirmWithin = 10 * time.Minute
	ghTimeout     = 30 * time.Second
	pendingFile   = "pending-report.json"
	wordsLimit    = 2000
	wordsLines    = 20
)

var (
	repositoryRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	issueURLRE   = regexp.MustCompile(`^https://github\.com/([^/\s]+)/([^/\s]+)/issues/(\d+)(?:#issuecomment-\d+)?$`)
	faultIDRE    = regexp.MustCompile(`^[0-9a-f]{12}$`)
	networkWords = []string{"error connecting", "could not resolve", "dial tcp", "timeout", "timed out", "no such host", "network is unreachable", "connection refused"}
	installWords = map[string]string{"plugin": "the Claude Code plugin", "project": "copied into the project by the installer"}
)

func marker(fingerprint string) string {
	return "<!-- mach:self-report v1 fingerprint=" + fingerprint + " -->"
}
func seenMarker(fingerprint string) string {
	return "<!-- mach:self-report-seen v1 fingerprint=" + fingerprint + " -->"
}

// Runner runs gh with argv, giving it stdin when not nil; code is -1 when gh could not be run.
type Runner func(ctx context.Context, argv []string, stdin *string) (code int, stdout, stderr string)

// GH is gh found on PATH, or nil when it is not installed.
func GH(project string) Runner {
	program, err := exec.LookPath("gh")
	if err != nil {
		return nil
	}
	return func(ctx context.Context, argv []string, stdin *string) (int, string, string) {
		cmd := proc.Cmd{Argv: append([]string{program}, argv...), Dir: project, Timeout: ghTimeout}
		if stdin != nil {
			cmd.Stdin = strings.NewReader(*stdin)
		}
		res, err := proc.Run(ctx, cmd)
		if err != nil {
			return -1, "", ""
		}
		return res.Code, res.Stdout, res.Stderr
	}
}

// Input is one report command.
type Input struct {
	Project string
	Config  *config.Config
	Target  []string // a fault's id, and/or a person's words
	Print   bool
	Confirm *string
	New     bool
	Drafted bool
	Command string // the command a person typed: "/mach report"
	Version string // mach's own version
	Doctor  func() ([][2]string, error)
	GH      Runner
	Now     time.Time
	// Known are values of the person's, the project's or the machine's that never go into a report.
	Known []string
}

// Pending is pending-report.json: the text a preview showed, waiting for the person's yes.
type Pending struct {
	Kind       string     `json:"kind"` // "issue" or "comment"
	Repository string     `json:"repository"`
	Title      *string    `json:"title"`
	Body       string     `json:"body"`
	Label      *string    `json:"label"`
	Issue      *int       `json:"issue"`
	IssueURL   *string    `json:"issue_url"`
	FaultID    *string    `json:"fault_id"`
	SHA256     string     `json:"sha256"`
	Code       string     `json:"code"`
	ExpiresAt  string     `json:"expires_at"`
	Rest       store.Rest `json:"-"`
}

// Preview is what a report command answers before anything is sent.
type Preview struct {
	Sent        bool    `json:"sent"`
	CanFile     bool    `json:"can_file"`
	Kind        string  `json:"kind,omitzero"`
	Why         string  `json:"why,omitzero"`
	Repository  string  `json:"repository"`
	Public      bool    `json:"public,omitzero"`
	Title       *string `json:"title"`
	Body        string  `json:"body"`
	Label       *string `json:"label,omitzero"`
	SHA256      string  `json:"sha256,omitzero"`
	ConfirmWith string  `json:"confirm_with,omitzero"`
	ExpiresAt   string  `json:"expires_at,omitzero"`
	ByHand      string  `json:"by_hand,omitzero"`
	Duplicate   *Issue  `json:"duplicate,omitzero"`
	NewInstead  string  `json:"new_issue_instead,omitzero"`
	Next        string  `json:"next"`
}

// Issue is an open issue found with the same fingerprint.
type Issue struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

func (p *Preview) Words() string {
	title := ""
	if p.Title != nil {
		title = "Title: " + *p.Title + "\n\n"
	}
	if !p.CanFile {
		return p.Why + " Nothing was sent.\n\n" + title + p.Body
	}
	return fmt.Sprintf("%s%s\nNothing has been sent. It goes to %s, a public repository; on the person's yes: report --confirm %s", title, p.Body, p.Repository, p.ConfirmWith)
}

// Filed is what --confirm did.
type Filed struct {
	Sent       bool    `json:"sent"`
	Kind       string  `json:"kind"`
	Repository string  `json:"repository"`
	URL        string  `json:"url"`
	Issue      int     `json:"issue"`
	FaultID    *string `json:"fault_id"`
}

func (f *Filed) Words() string { return "Filed on " + f.Repository + ": " + f.URL }

// Text is the --print answer: the text to file by hand.
type Text string

func (t Text) Words() string { return string(t) }

func refuse(code, format string, args ...any) error { return refusal.Newf(code, format, args...) }

// Repository is report.repository, or why it cannot be used; refused when reporting is switched off.
func Repository(cfg *config.Config) (string, error) {
	if !cfg.Report.Enabled {
		return "", refuse("report-off", "Reporting MACH's own errors is switched off in this project's settings (report.enabled is false).")
	}
	r := cfg.Report.Repository
	if r == "" {
		r = DefaultRepository
	}
	if !repositoryRE.MatchString(r) || strings.HasSuffix(r, ".") || strings.HasSuffix(r, ".git") {
		return "", refuse("report-repository", "report.repository in .factory/config.json must be an owner/name on github.com, such as swiftj/mach-harness.")
	}
	return r, nil
}

func day(value string) string {
	if len(value) >= 10 && regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`).MatchString(value) {
		return value[:10]
	}
	return "unknown"
}

// inert is one piece of text made safe for an issue: printable, bounded, no code mark, no mention, no issue link.
func inert(text string, limit int) string {
	var b strings.Builder
	for _, r := range cut(text, limit*4) {
		if r < 0x20 || r == 0x7f {
			r = ' '
		}
		b.WriteRune(r)
	}
	value := strings.ReplaceAll(strings.Join(strings.Fields(b.String()), " "), "`", "'")
	if r := []rune(value); len(r) > limit {
		value = strings.TrimRight(string(r[:limit-1]), " ") + "…"
	}
	return rules.Quiet(value, limit+1)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// theirWords is the person's words: cleaned, redacted and bounded, with every value of the project's or the machine's
// replaced, mentions and issue links broken, as quoted lines.
func theirWords(in Input, words string) []string {
	quiet := rules.Quiet(words, wordsLimit)
	var out []string
	for _, line := range strings.Split(quiet, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		for _, v := range in.Known {
			if len(v) >= 3 {
				line = strings.ReplaceAll(line, v, "<held back>")
			}
		}
		out = append(out, "> "+inert(scan.MaskText(line), wordsLimit))
		if len(out) == wordsLines {
			break
		}
	}
	return out
}

func platformWords(p fault.Platform) string {
	system, machine := p.System, p.Machine
	if system == "" {
		system = "?"
	}
	if machine == "" {
		machine = "?"
	}
	return inert(fmt.Sprintf("%s %s (%s)", system, p.Release, machine), 100)
}

func thisPlatform() fault.Platform {
	return fault.Platform{System: runtime.GOOS, Machine: runtime.GOARCH}
}

func installOf(m fault.Mach) string {
	if m.Install != nil {
		if w, ok := installWords[*m.Install]; ok {
			return w
		}
	}
	return "not known"
}

// composed is the title and body from the fixed template.
type composed struct {
	title, body, fingerprint string
}

func compose(in Input, f *fault.Record, words string, checks [][2]string) composed {
	var lines []string
	var c composed
	mach := fault.Mach{}
	platform := thisPlatform()
	language := runtime.Version()
	if f != nil {
		mach, platform, language = f.Mach, f.Platform, orStr(f.Python, language)
	} else if in.Version != "" {
		mach.Version = &in.Version
	}
	version := "version not known"
	if mach.Version != nil && *mach.Version != "" {
		version = inert(*mach.Version, 40)
	}
	system := platformWords(platform)
	runtimeWord := "Go " + inert(language, 20)
	if f != nil {
		c.fingerprint = cut(f.Fingerprint, 16)
		script := inert(f.Script, 80)
		shown := inert(strings.Join(append([]string{filepath.Base(f.Script)}, f.Command...), " "), 120)
		exception := inert(f.Exception, 120)
		message := "(left out: the redaction could not be loaded)"
		if !f.MessageLeftOut {
			message = "`" + inert(val(f.Message), 300) + "`"
		}
		c.title = inert("Internal error: "+exception+" in "+shown, 120)
		lines = append(lines, marker(c.fingerprint), "## What happened", "",
			fmt.Sprintf("MACH stopped with an internal error: an uncaught `%s` in `%s`, running `%s`. It was not one of MACH's own refusals.", exception, script, shown), "",
			"## Details", "",
			"- Fingerprint: `"+c.fingerprint+"`",
			"- MACH: "+version+", "+installOf(mach),
			"- Program: `"+script+"`",
			"- Command: `"+shown+"`",
			"- Exception: `"+exception+"`",
			"- Message, redacted: "+message,
			fmt.Sprintf("- Seen: %d %s on this machine, first %s, last %s", f.Count, plural(f.Count, "time", "times"), day(f.FirstSeen), day(f.LastSeen)),
			"- In a supervised Factory execution the last time: "+yesNo(f.Supervised),
			"- Platform: "+system+", "+runtimeWord, "",
			"## Traceback", "")
		outside := "."
		if f.FramesOutside > 0 {
			outside = fmt.Sprintf("; %d %s outside MACH left out.", f.FramesOutside, plural(f.FramesOutside, "frame", "frames"))
		}
		lines = append(lines, "MACH's own frames, outermost first. Paths are inside MACH; source lines are left out"+outside, "", "```text")
		frames := f.Traceback
		if len(frames) > 30 {
			frames = frames[len(frames)-30:]
		}
		for _, fr := range frames {
			lines = append(lines, inert(fmt.Sprintf("%s, line %d, in %s", fr.File, fr.Line, fr.Function), 160))
		}
		lines = append(lines, "```", "")
	} else {
		c.title = inert("A problem reported by a person using MACH "+version, 120)
		what := "A person using MACH described a problem in their own words, below. No internal error was recorded with it."
		if in.Drafted {
			what = "A problem met while using MACH is described below, as the agent working with the person wrote it and the person read it. No internal error was recorded with it."
		}
		lines = append(lines, "## What happened", "", what, "", "## Details", "",
			"- MACH: "+version+", "+installOf(mach),
			"- Platform: "+system+", "+runtimeWord, "")
	}
	lines = append(lines, "## Doctor", "", "The doctor's checks on this machine, by name and state only.", "")
	if len(checks) == 0 {
		lines = append(lines, "- (the doctor could not be run)")
	}
	for i, check := range checks {
		if i == 60 {
			break
		}
		lines = append(lines, "- "+inert(check[0], 60)+": "+inert(check[1], 20))
	}
	lines = append(lines, "")
	if strings.TrimSpace(words) != "" {
		if quoted := theirWords(in, words); len(quoted) > 0 {
			if in.Drafted {
				lines = append(lines, "## What went wrong", "", "Written by the agent working with the person, who read it and could change it before it was filed.", "")
			} else {
				lines = append(lines, "## In the reporter's words", "")
			}
			lines = append(append(lines, quoted...), "")
		}
	}
	lines = append(lines, "---", "Filed with `"+inert(in.Command, 40)+"` after the person who ran it read this text. It carries no repository or "+
		"ticket names, no specification or file contents and no environment values.")
	c.body = strings.Join(lines, "\n") + "\n"
	return c
}

func seenAgain(f *fault.Record) string {
	version := "version not known"
	if f.Mach.Version != nil && *f.Mach.Version != "" {
		version = inert(*f.Mach.Version, 40)
	}
	return fmt.Sprintf("%s\nSeen again on another machine: %d %s, last %s. MACH %s, %s; %s, Go %s.\n", seenMarker(cut(f.Fingerprint, 16)), f.Count,
		plural(f.Count, "time", "times"), day(f.LastSeen), version, installOf(f.Mach), platformWords(f.Platform), inert(orStr(f.Python, "?"), 20))
}

// checked is the finished text, redacted once more; refused when something shaped like a credential is still in it.
func checked(texts ...string) ([]string, error) {
	done := make([]string, len(texts))
	kinds := map[string]bool{}
	for i, t := range texts {
		done[i] = scan.MaskText(rules.Redact(t))
		for _, k := range scan.InText(done[i]) {
			kinds[k] = true
		}
	}
	if len(kinds) > 0 {
		var left []string
		for k := range kinds {
			left = append(left, k)
		}
		return nil, refuse("report-secret", "The report would still carry something shaped like a credential (%s), so it is not offered.", strings.Join(sorted(left), ", "))
	}
	return done, nil
}

func digest(kind, repository string, title *string, body string, label *string, issue *int) string {
	data, _ := store.Marshal([]any{kind, repository, title, body, label, issue})
	sum := sha256.Sum256([]byte(strings.TrimSpace(string(data))))
	return hex.EncodeToString(sum[:])
}

// reach is why gh cannot file on that repository from here, in a plain sentence; "" when it can. gh's output is never
// shown.
func reach(ctx context.Context, gh Runner) string {
	if gh == nil {
		return "The GitHub command-line program (gh) is not installed here."
	}
	code, out, errText := gh(ctx, []string{"auth", "status", "--hostname", host}, nil)
	switch {
	case code < 0:
		return "The GitHub command-line program (gh) did not answer."
	case code != 0:
		said := strings.ToLower(out + "\n" + errText)
		for _, w := range networkWords {
			if strings.Contains(said, w) {
				return "GitHub could not be reached from here."
			}
		}
		return "The GitHub command-line program (gh) is not signed in to github.com."
	}
	return ""
}

func issueNumber(repository, url string) int {
	m := issueURLRE.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil || !strings.EqualFold(m[1]+"/"+m[2], repository) {
		return 0
	}
	var n int
	fmt.Sscan(m[3], &n)
	return n
}

func findOpen(ctx context.Context, gh Runner, repository, fingerprint string) (*Issue, string) {
	code, out, _ := gh(ctx, []string{"issue", "list", "--repo", host + "/" + repository, "--state", "open", "--search", fingerprint,
		"--json", "number,url,body", "--limit", "20"}, nil)
	if code != 0 {
		return nil, repository + " could not be searched from this account (no access, or GitHub could not be reached)."
	}
	var found []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		Body   string `json:"body"`
	}
	if store.Unmarshal([]byte(out), &found) != nil {
		return nil, "GitHub's answer about " + repository + " could not be read."
	}
	for _, item := range found {
		if strings.Contains(item.Body, marker(fingerprint)) && issueNumber(repository, item.URL) != 0 {
			return &Issue{Number: item.Number, URL: item.URL}, ""
		}
	}
	return nil, ""
}

func labelThere(ctx context.Context, gh Runner, repository string) bool {
	code, out, _ := gh(ctx, []string{"label", "list", "--repo", host + "/" + repository, "--search", Label, "--json", "name", "--limit", "20"}, nil)
	if code != 0 {
		return false
	}
	var names []struct {
		Name string `json:"name"`
	}
	if store.Unmarshal([]byte(out), &names) != nil {
		return false
	}
	for _, n := range names {
		if n.Name == Label {
			return true
		}
	}
	return false
}

func pendingPath(project string) string { return filepath.Join(fault.Folder(project), pendingFile) }

func propose(in Input, p *Pending) error {
	code := make([]byte, 3)
	_, _ = rand.Read(code)
	p.Code = hex.EncodeToString(code)
	p.ExpiresAt = in.Now.Add(confirmWithin).UTC().Format("2006-01-02T15:04:05Z")
	data, err := store.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(fault.Folder(in.Project), 0o700); err != nil {
		return err
	}
	return store.WriteFile(pendingPath(in.Project), data, 0o600)
}

func take(in Input, code string) (*Pending, error) {
	path := pendingPath(in.Project)
	var p Pending
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || store.Read(path, &p) != nil {
		return nil, refuse("nothing-to-confirm", "Nothing is waiting to be confirmed. Ask for the report first; it shows the exact text and gives a code.")
	}
	expires, err := time.Parse("2006-01-02T15:04:05Z", p.ExpiresAt)
	if err != nil || in.Now.After(expires) {
		_ = os.Remove(path)
		return nil, refuse("confirmation-expired", "That confirmation has expired. Ask for the report again and read what it shows.")
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(p.Code)) != 1 {
		return nil, refuse("wrong-code", "That is not the code of the report waiting to be confirmed. Nothing was sent.")
	}
	_ = os.Remove(path)
	if digest(p.Kind, p.Repository, p.Title, p.Body, p.Label, p.Issue) != p.SHA256 {
		return nil, refuse("text-changed", "The waiting report is not the text that was shown, so nothing was sent. Ask for the report again.")
	}
	return &p, nil
}

// choose is the fault and the person's words a command names. No fault named and no words: the latest unreported.
func choose(in Input) (*fault.Record, string, error) {
	target := in.Target
	var f *fault.Record
	if len(target) > 0 && faultIDRE.MatchString(target[0]) {
		found, ok := fault.Load(in.Project, target[0])
		if !ok {
			return nil, "", refuse("no-fault", "No internal error %s is recorded on this machine. The status, next and doctor commands list them.", target[0])
		}
		f, target = &found, target[1:]
	}
	words := strings.TrimSpace(strings.Join(target, " "))
	if f == nil && words == "" {
		waiting := fault.Unreported(in.Project, in.Version)
		if len(waiting) == 0 {
			return nil, "", refuse("no-fault", "MACH has recorded no unreported internal error on this machine. To report another problem, describe it: report \"<what went wrong>\".")
		}
		f = &waiting[0]
	}
	return f, words, nil
}

// Run previews, prints or confirms a report.
func Run(ctx context.Context, in Input) (any, error) {
	repository, err := Repository(in.Config)
	if err != nil {
		return nil, err
	}
	if in.Confirm != nil {
		if len(in.Target) > 0 || in.Print || in.New || in.Drafted {
			return nil, refuse("confirm-alone", "--confirm takes only the code: it files exactly the text that was shown.")
		}
		p, err := take(in, *in.Confirm)
		if err != nil {
			return nil, err
		}
		return file(ctx, in, p)
	}
	f, words, err := choose(in)
	if err != nil {
		return nil, err
	}
	var checks [][2]string
	if in.Doctor != nil {
		checks, _ = in.Doctor() // a report is still possible without the doctor's findings
	}
	if in.Drafted && words == "" {
		return nil, refuse("drafted-alone", "--drafted goes with the description the agent wrote: report --drafted \"<what went wrong>\".")
	}
	made := compose(in, f, words, checks)
	texts, err := checked(made.title, made.body)
	if err != nil {
		return nil, err
	}
	title, body := texts[0], texts[1]
	if in.Print {
		return Text(fmt.Sprintf("Nothing was sent. To file it by hand, open https://github.com/%s/issues/new and paste this title and body.\n\nTitle: %s\n\n%s",
			repository, title, body)), nil
	}
	why := reach(ctx, in.GH)
	var duplicate *Issue
	if why == "" && f != nil && !in.New {
		duplicate, why = findOpen(ctx, in.GH, repository, made.fingerprint)
	}
	if why != "" {
		return &Preview{CanFile: false, Why: why, Repository: repository, Title: &title, Body: body, ByHand: "https://github.com/" + repository + "/issues/new",
			Next: "Nothing was sent. Tell the person why in one sentence, and give them the title and body to file by hand if they want to."}, nil
	}
	p := &Pending{Kind: "issue", Repository: repository, Title: &title, Body: body}
	if f != nil {
		p.FaultID = &f.ID
	}
	if duplicate != nil {
		comment, err := checked(seenAgain(f))
		if err != nil {
			return nil, err
		}
		p = &Pending{Kind: "comment", Repository: repository, Body: comment[0], Issue: &duplicate.Number, IssueURL: &duplicate.URL, FaultID: &f.ID}
	} else if labelThere(ctx, in.GH, repository) {
		label := Label
		p.Label = &label
	}
	p.SHA256 = digest(p.Kind, repository, p.Title, p.Body, p.Label, p.Issue)
	if err := propose(in, p); err != nil {
		return nil, fmt.Errorf("keeping the report until it is confirmed: %w", err)
	}
	shown := &Preview{CanFile: true, Kind: p.Kind, Repository: repository, Public: true, Title: p.Title, Body: p.Body, Label: p.Label, SHA256: p.SHA256,
		ConfirmWith: p.Code, ExpiresAt: p.ExpiresAt,
		Next: "Nothing has been sent. Show the person the title and body in full, say it goes to a public repository, and only on their yes run " +
			"report --confirm with this code. Add nothing to the text."}
	if duplicate != nil {
		shown.Duplicate, shown.NewInstead = duplicate, "report "+f.ID+" --new"
		shown.Next = "Nothing has been sent. An open issue there already has this fingerprint: show the person its address and this comment in full, " +
			"say it goes to a public repository, and only on their yes run report --confirm with this code."
	}
	return shown, nil
}

// file files the confirmed text, exactly as previewed.
func file(ctx context.Context, in Input, p *Pending) (*Filed, error) {
	repository := p.Repository
	if why := reach(ctx, in.GH); why != "" {
		return nil, refuse("gh-unavailable", "%s Nothing was sent; the report command with --print gives the text to file by hand.", why)
	}
	var argv []string
	if p.Kind == "comment" {
		argv = []string{"issue", "comment", fmt.Sprint(*p.Issue), "--repo", host + "/" + repository, "--body-file", "-"}
	} else {
		argv = []string{"issue", "create", "--repo", host + "/" + repository, "--title", val(p.Title), "--body-file", "-"}
		if val(p.Label) == Label {
			argv = append(argv, "--label", Label)
		}
	}
	code, out, _ := in.GH(ctx, argv, &p.Body)
	url := ""
	if lines := strings.Split(strings.TrimSpace(out), "\n"); code == 0 && len(lines) > 0 {
		url = strings.TrimSpace(lines[len(lines)-1])
	}
	number := issueNumber(repository, url)
	if code != 0 || number == 0 {
		return nil, refuse("not-filed", "GitHub did not accept it, or its answer could not be read; nothing is known to have been filed on %s. "+
			"The report command with --print gives the text to file by hand.", repository)
	}
	address := url
	as := "new"
	if p.Kind == "comment" {
		address, as = val(p.IssueURL), "comment"
	}
	if p.FaultID != nil {
		_ = fault.MarkReported(in.Project, *p.FaultID, address, as, in.Now) // it was filed; failing to note that only means the offer stays
	}
	return &Filed{Sent: true, Kind: p.Kind, Repository: repository, URL: url, Issue: number, FaultID: p.FaultID}, nil
}

func val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func sorted(list []string) []string {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	return list
}
