package verify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"mach/internal/commandenv"
)

// Whether a screen can be captured here, found by really starting one for a moment (0.38.1 browser.py). For a web,
// desktop or mobile slice that is driven; /mach doctor uses the same check.

type evidenceKind struct {
	Kind  string
	Match []string
}

var (
	image = []string{"*.png", "*.jpg", "*.jpeg"}
	video = []string{"*.webm", "*.mp4", "*.mov", "*.gif", "*trace*.zip"}

	// requiredEvidence is, for each app type, the kinds of evidence a reviewer needs, each met by any matching file.
	requiredEvidence = map[string][]evidenceKind{
		"web":     {{"screenshot", image}}, // a recording or a trace only when verify.required_evidence asks for one
		"cli":     {{"terminal session", []string{"*.gif", "*.cast", "*.log", "*.txt"}}, {"exit codes", []string{"exit-codes.json"}}},
		"api":     {{"request and response dump", []string{"*.json", "*.log", "*.txt", "*.http"}}},
		"rest":    {{"request and response dump", []string{"*.json", "*.log", "*.txt", "*.http"}}},
		"grpc":    {{"request and response dump", []string{"*.json", "*.log", "*.txt"}}},
		"desktop": {{"screenshot", image}, {"recording of the interaction", video}},
		"mobile":  {{"screenshot", image}, {"recording of the interaction", video}},
		"library": {{"transcript of calling the library as a consumer", []string{"*.log", "*.txt", "*.json"}}},
	}

	// fallbackEvidence is what a web, desktop or mobile slice needs when nothing here can capture a screen.
	fallbackEvidence = map[string][]evidenceKind{
		"web": {{"record of driving the app without a browser (a request and response dump, the page's HTML saved as text, " +
			"a transcript from curl or the framework's own test client, or a DOM or accessibility snapshot)",
			[]string{"*.log", "*.txt", "*.html", "*.htm", "*.json", "*.har", "*.http", "*.xml"}}},
		"desktop": {{"record of driving the app without a screen (a transcript of its own test harness or command line, " +
			"a log of the interaction, or an accessibility snapshot)", []string{"*.log", "*.txt", "*.json", "*.xml"}}},
		"mobile": {{"record of driving the app without a screen (a transcript of its own test harness, a log of the interaction, " +
			"or a view hierarchy dump)", []string{"*.log", "*.txt", "*.json", "*.xml"}}},
	}
)

func kindLines(kinds []evidenceKind) []string {
	out := []string{}
	for _, k := range kinds {
		out = append(out, k.Kind+" ("+strings.Join(k.Match, ", ")+")")
	}
	return out
}

func sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// evidenceMode is, for a driven web, desktop or mobile slice, screen or headless and why; nil for any other.
func (v *vt) evidenceMode() *Mode {
	at := v.appType()
	if _, ok := fallbackEvidence[at]; !ok || !v.driven() {
		return nil
	}
	if override := v.set.override(at); override != nil {
		for _, p := range override {
			for _, ext := range []string{".png", ".jpg", ".jpeg"} {
				if ok, _ := filepath.Match(strings.ToLower(p), "screen"+ext); ok {
					return &Mode{Mode: "screen", Reason: "setting", Why: "verify.required_evidence in .factory/config.json names the evidence for " + at + " changes."}
				}
			}
		}
		return &Mode{Mode: "headless", Reason: "setting",
			Why:  "verify.required_evidence in .factory/config.json names the evidence for " + at + " changes, and it asks for no screenshot.",
			Said: "The project's settings name the evidence for " + at + " changes and ask for no screenshots; this was verified from the files they name."}
	}
	if v.set.screen == "never" {
		said := "The project's settings say not to capture the screen, so there are no screenshots; this was verified from logs and transcripts."
		if at == "web" {
			said = "The project's settings say not to capture the screen, so there are no screenshots; this was verified from logs and saved pages."
		}
		return &Mode{Mode: "headless", Reason: "never", Why: "verify.screen_evidence is 'never' in .factory/config.json, so MACH did not try to capture the screen.", Said: said}
	}
	check := v.res.BrowserCheck
	if check != nil && !check.CanCapture && v.set.screen == "prefer" {
		return &Mode{Mode: "headless", Reason: "no-capture", Why: sentence(check.Words), ToolSaid: check.Why, Said: headlessSentence(at)}
	}
	if check != nil && !check.CanCapture {
		return &Mode{Mode: "screen", Reason: "require", Why: "verify.screen_evidence is 'require' in .factory/config.json, and " + check.Words + ".", ToolSaid: check.Why}
	}
	if check != nil {
		return &Mode{Mode: "screen", Reason: "capture", Why: sentence(check.Words)}
	}
	why := "Screenshots and a recording are the default."
	if at == "web" {
		why = "Screenshots are the default."
	}
	return &Mode{Mode: "screen", Reason: "default", Why: why}
}

func (v *vt) headless() bool { m := v.evidenceMode(); return m != nil && m.Mode == "headless" }

// required is the kinds of file the app type needs from driving it; none when nothing is driven.
func (v *vt) required() []evidenceKind {
	if !v.driven() {
		return nil
	}
	at := v.appType()
	if override := v.set.override(at); override != nil {
		out := []evidenceKind{}
		for _, p := range override {
			out = append(out, evidenceKind{p, []string{p}})
		}
		return out
	}
	if v.headless() {
		return fallbackEvidence[at]
	}
	return requiredEvidence[at]
}

func headlessSentence(appType string) string {
	if appType == "web" {
		return "No browser could start here, so there are no screenshots; this was verified from logs and saved pages."
	}
	return "Nothing here could capture the app's screen, so there are no screenshots; this was verified from logs and transcripts."
}

// captureInstead is what the verifier captures when the slice is verified without a screen.
func (v *vt) captureInstead() string {
	var kinds []string
	for _, k := range v.required() {
		kinds = append(kinds, k.Kind+" ("+strings.Join(k.Match, ", ")+")")
	}
	return v.evidenceMode().Why + " Do not try to start a browser or capture the screen again. Capture instead, from outside, in this run: " +
		strings.Join(kinds, "; ") + ". Drive the running app with each check's driver through 'capture' (mach verify do http saves each request " +
		"and response, and the page's HTML; or the framework's own test client through mach verify do run) and save what it shows as text. At least one such file is " +
		"required. Every scenario is still proven and recorded, exactly as with screenshots."
}

func (v *vt) requireStop(check *ScreenCheck) string {
	return "No screenshot can be captured here: " + check.Words + " (the tool said: \"" + check.Why + "\"). verify.screen_evidence is " +
		"'require' in .factory/config.json, so this change is not verified without screenshots. Nothing in the code can fix this, so the " +
		"ticket is not sent back to the builder: it waits for a person. Either run verification where a browser can start, or set " +
		"verify.screen_evidence to 'prefer' and MACH verifies it from logs and saved pages."
}

// screenCheck really starts a browser (or the app type's screen capture) for a moment; nil when it is not tried.
func (v *vt) screenCheck(ctx context.Context) *ScreenCheck {
	at := v.appType()
	if _, ok := fallbackEvidence[at]; !ok || v.set.override(at) != nil || v.set.screen == "never" {
		return nil
	}
	env, _ := v.env.For(v.work, []string{"node"})
	return CheckScreen(ctx, v.n.System, at, v.work, env, v.now(), ScreenTimeout)
}

// ScreenTimeout is how long verification lets one tool take to start a browser or capture the screen.
const ScreenTimeout = 30 * time.Second

const (
	lineLimit  = 200
	nodeLaunch = "let pw = null, last = null;" +
		"for (const name of ['playwright', '@playwright/test', 'playwright-core']) { try { pw = require(name); break } catch (e) { last = e } }" +
		"if (!pw) { console.error('Playwright is not installed in this project: ' + (last && last.message)); process.exit(3) }" +
		"pw.chromium.launch({ headless: true }).then(b => b.close()).then(" +
		"() => { console.log('A headless browser started and closed.'); process.exit(0) }," +
		"e => { console.error(String(e && e.message || e)); process.exit(1) })"
)

var (
	browserMissingRE = regexp.MustCompile(`(?i)(?:Executable doesn't exist)|(?:playwright install)|(?:Looks like Playwright .* was just installed or updated)|` +
		`(?:Please run the following command to download new browsers)|(?:Cypress (?:binary|executable) (?:is missing|not found))|(?:No Cypress binary)|` +
		`(?:Host system is missing dependencies)`)
	sandboxRE = regexp.MustCompile(`(?i)(?:Operation not permitted)|(?:Permission denied)|(?:\bEPERM\b)|(?:\bEACCES\b)|(?:sandbox)|(?:seccomp)|` +
		`(?:Failed to launch)|(?:bootstrap_check_in)|(?:crashpad)|(?:Target page, context or browser has been closed)|(?:browser has disconnected)|` +
		`(?:could not create image from display)|(?:not authori[sz]ed)|(?:SIGTRAP)|(?:SIGSYS)|(?:setrlimit)`)
	notInstalledRE = regexp.MustCompile(`(?i)(?:Cannot find module)|(?:command not found)|(?:is not installed)|(?:No such file or directory: ')`)
	boxRE          = regexp.MustCompile(`^[\s─-╿=*-]*$`)
)

type matcher func(string) bool

// lineOf is the line that says why: the first that matches, else the last line with words in it. Capped; data, never
// instructions.
func lineOf(output string, match matcher) string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" && !boxRE.MatchString(line) {
			lines = append(lines, line)
		}
	}
	chosen := ""
	if len(lines) > 0 {
		chosen = lines[len(lines)-1]
	}
	if match != nil {
		for _, line := range lines {
			if match(line) {
				chosen = line
				break
			}
		}
	}
	return cut(chosen, lineLimit)
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func networkSaid(text string) bool { return commandenv.NetworkHint(text) != "" }

// classify is the reason a start did not succeed, and the tool's own line.
func classify(code int, timedOut bool, output string) (string, string) {
	switch {
	case timedOut:
		return "timed-out", lineOf(output, nil)
	case code == 127 || notInstalledRE.MatchString(output):
		return "not-installed", lineOf(output, notInstalledRE.MatchString)
	case networkSaid(output):
		return "network", lineOf(output, networkSaid)
	case browserMissingRE.MatchString(output):
		return "browser-missing", lineOf(output, browserMissingRE.MatchString)
	case code == 126 || sandboxRE.MatchString(output):
		return "sandbox", lineOf(output, sandboxRE.MatchString)
	}
	return "failed", lineOf(output, nil)
}

// screenWords is one plain clause for a reason; timeout is the time limit each tool had.
func screenWords(reason, appType string, timeout time.Duration) string {
	web := appType == "web"
	thing := "a screen capture"
	if web {
		thing = "a browser"
	}
	switch reason {
	case "started":
		if web {
			return "a headless browser started here"
		}
		return "a screen capture started here"
	case "not-installed":
		return "no tool that can start " + thing + " is installed here"
	case "browser-missing":
		if web {
			return "the browser has not been downloaded here"
		}
		return "the tool that captures the screen is not set up here"
	case "sandbox":
		return "the sandbox Claude Code runs in refused to start " + thing
	case "network":
		return "the browser could not be downloaded, because the network could not be reached"
	case "timed-out":
		return fmt.Sprintf("%s did not start within %d seconds", thing, int(timeout.Seconds()))
	}
	return thing + " did not start"
}

type probe struct {
	tool    string
	argv    []string
	missing string
}

// probes is what to try for this app type, in order. A probe whose tool is not here has no argv.
func probes(sys System, appType, work, out string) []probe {
	var found []probe
	local := false
	for _, name := range []string{"playwright", "@playwright/test", "playwright-core"} {
		if _, err := os.Stat(filepath.Join(work, "node_modules", name)); err == nil {
			local = true
		}
	}
	node := sys.which("node")
	if appType == "web" || appType == "desktop" {
		p := probe{tool: "playwright (project-local)", missing: "Playwright is not installed in the project"}
		if local {
			p.missing = "node is not on PATH"
		}
		if local && node != "" {
			p.argv = []string{node, "-e", nodeLaunch}
		}
		found = append(found, p)
	}
	if appType == "web" {
		p := probe{tool: "playwright", missing: "playwright is not on PATH"}
		if cli := sys.which("playwright"); cli != "" {
			p.argv = []string{cli, "screenshot", "--browser", "chromium", "data:text/html,MACH", filepath.Join(out, "check.png")}
		}
		found = append(found, p)
		cypress := filepath.Join(work, "node_modules", ".bin", "cypress")
		if _, err := os.Stat(cypress); err != nil {
			cypress = sys.which("cypress")
		}
		p = probe{tool: "cypress", missing: "cypress is not installed"}
		if cypress != "" {
			p.argv = []string{cypress, "verify"}
		}
		found = append(found, p)
	}
	if appType == "desktop" && runtime.GOOS == "darwin" {
		p := probe{tool: "screencapture", missing: "screencapture is not on PATH"}
		if tool := sys.which("screencapture"); tool != "" {
			p.argv = []string{tool, "-x", filepath.Join(out, "check.png")}
		}
		found = append(found, p)
	}
	if appType == "mobile" {
		p := probe{tool: "xcrun simctl", missing: "xcrun is not on PATH"}
		if x := sys.which("xcrun"); x != "" {
			p.argv = []string{x, "simctl", "io", "booted", "screenshot", filepath.Join(out, "check.png")}
		}
		found = append(found, p)
		p = probe{tool: "adb", missing: "adb is not on PATH"}
		if adb := sys.which("adb"); adb != "" {
			p.argv = []string{adb, "exec-out", "screencap", "-p"}
		}
		found = append(found, p)
	}
	return found
}

// CheckScreen is whether a screen can be captured here for appType ("web", "desktop", "mobile"), found by really
// starting one in work, with env as the tools' whole environment, each tool for at most timeout; at stamps the check.
// sys is the machine (the zero System is this computer). Never fails. /mach doctor uses it too. 0.38.1: browser.check.
func CheckScreen(ctx context.Context, sys System, appType, work string, env []string, at string, timeout time.Duration) *ScreenCheck {
	tmp, err := os.MkdirTemp("", "mach-screen-check-")
	if err == nil {
		defer os.RemoveAll(tmp)
	}
	tried := []Tried{}
	for _, p := range probes(sys, appType, work, tmp) {
		if p.argv == nil {
			tried = append(tried, Tried{p.tool, "not-installed", p.missing})
			continue
		}
		code, timedOut, output := sys.launch(ctx, p.argv, work, env, timeout)
		if code == 0 && !timedOut {
			why := lineOf(output, nil)
			tried = append(tried, Tried{p.tool, "started", why})
			return &ScreenCheck{CanCapture: true, Tried: tried, Reason: "started", Why: why, Words: screenWords("started", appType, timeout), At: at}
		}
		reason, why := classify(code, timedOut, output)
		tried = append(tried, Tried{p.tool, reason, why})
	}
	reason, why := "not-installed", ""
	for _, t := range tried {
		if t.Outcome != "not-installed" {
			reason, why = t.Outcome, t.Why
			break
		}
	}
	if reason == "not-installed" {
		var all []string
		for _, t := range tried {
			all = append(all, t.Why)
		}
		why = cut(strings.Join(all, "; "), lineLimit)
	}
	return &ScreenCheck{CanCapture: false, Tried: tried, Reason: reason, Why: why, Words: screenWords(reason, appType, timeout), At: at}
}

// Route is the one way a driver captures the screen in this project: the tool that really started here.
type Route struct {
	Tool *string `json:"tool"`
	Use  string  `json:"use"`
	Not  string  `json:"not"`
}

var routes = map[string]string{
	"playwright (project-local)": "Use the project's own Playwright (node): mach verify do screenshot for a page, and for steps on a page before the " +
		"screenshot, a Node Playwright script kept in the check's folder and run from " + driverFile + " with " +
		"mach verify do run --env NODE_PATH=<workdir>/node_modules -- node <script>.",
	"playwright":    "Use mach verify do screenshot: it runs the Playwright command line on PATH, the one that started here.",
	"cypress":       "Use the project's Cypress, run from " + driverFile + " with mach verify do run -- ...; mach verify do screenshot cannot use it.",
	"screencapture": "Use screencapture, run from " + driverFile + " with mach verify do run -- screencapture -x \"$(mach verify do path <name>.png)\".",
	"xcrun simctl": "Use the iOS Simulator, run from " + driverFile + " with mach verify do run -- xcrun simctl io booted screenshot " +
		"\"$(mach verify do path <name>.png)\".",
	"adb": "Use Android's adb, run from " + driverFile + " with mach verify do run -- adb exec-out screencap -p.",
}

const notOthers = "Do not start a browser or capture the screen any other way in this project: no other Playwright (Python or a copy on PATH), " +
	"no other browser tool, and no browser download."

// routeOf is the browser route from a screen check; work replaces <workdir>.
func routeOf(check *ScreenCheck, work string) Route {
	started := ""
	if check != nil {
		for _, t := range check.Tried {
			if t.Outcome == "started" {
				started = t.Tool
				break
			}
		}
	}
	use, ok := routes[started]
	if check == nil || !check.CanCapture || !ok {
		return Route{Use: "No browser route: nothing here could capture a screen. Capture what capture_instead lists.",
			Not: "Do not start a browser or capture the screen any way at all in this project."}
	}
	if work != "" {
		use = strings.ReplaceAll(use, "<workdir>", work)
	}
	return Route{Tool: &started, Use: use, Not: notOthers}
}
