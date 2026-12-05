package verify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// From tests/test_verify.py (ClassifyTest, ScreenEvidenceTest), tests/test_after_release.py (BrowserRouteTest) and
// tests/test_design_mocks.py (VerifyTest).

func tryScreen(code int, timedOut bool, out string, tools ...string) (*ScreenCheck, *screen) {
	s := &screen{tools: tools, code: code, timedOut: timedOut, out: out}
	return CheckScreen(context.Background(), s.system(), "web", "/nonexistent", nil, "2026-12-04T09:00:00+00:00", ScreenTimeout), s
}

func TestEachFailureIsNamed(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		code     int
		timedOut bool
		out      string
	}{
		"browser-missing": {1, false, "browserType.launch: Executable doesn't exist at /home/u/.cache/ms-playwright/chromium-1/chrome\n" +
			"Looks like Playwright was just installed. Please run: npx playwright install"},
		"sandbox":   {1, false, sandboxSaid},
		"network":   {1, false, "Downloading Chromium\nError: getaddrinfo ENOTFOUND playwright.azureedge.net"},
		"timed-out": {0, true, ""},
		"failed":    {1, false, "something unexpected"},
	}
	for reason, c := range cases {
		found, _ := tryScreen(c.code, c.timedOut, c.out, "node", "playwright")
		if found.CanCapture || found.Reason != reason || found.Words == "" || found.At == "" {
			t.Fatalf("%s: %+v", reason, found)
		}
	}
	found, _ := tryScreen(1, false, cases["network"].out, "node", "playwright")
	has(t, found.Why, "ENOTFOUND")
	found, _ = tryScreen(1, false, sandboxSaid, "node", "playwright")
	has(t, found.Words, "refused to start a browser")
}

func TestNoToolInstalled(t *testing.T) {
	t.Parallel()
	found, _ := tryScreen(0, false, "")
	eq(t, found.CanCapture, false)
	eq(t, found.Reason, "not-installed")
	var tools []string
	for _, tr := range found.Tried {
		tools = append(tools, tr.Tool)
	}
	eq(t, join(tools), "playwright (project-local),playwright,cypress")
	eq(t, found.Words, "no tool that can start a browser is installed here")
}

func TestTheProjectPlaywrightIsTriedFirstAndTheLineIsCapped(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "@playwright", "test"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &screen{tools: []string{"node", "playwright"}, code: 1, out: strings.Repeat("x", 900) + "\nOperation not permitted " + strings.Repeat("y", 900)}
	found := CheckScreen(context.Background(), s.system(), "web", dir, nil, "now", ScreenTimeout)
	eq(t, len(s.calls), 2)
	eq(t, s.calls[0][0], "/fake/bin/node")
	eq(t, s.calls[1][0], "/fake/bin/playwright")
	eq(t, len(found.Tried), 3)
	if len([]rune(found.Why)) > lineLimit {
		t.Fatal("the tool's line is not capped")
	}
}

func (f *fx) web(appType string, verify map[string]any) {
	f.t.Helper()
	f.setCell(map[string]any{"app_type": appType})
	if verify != nil {
		f.configure(verify)
	}
}

func TestScreenshotsStayTheDefaultWhenABrowserStarts(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", nil)
	started := f.start()
	eq(t, started["evidence_mode"], any("screen"))
	eq(t, started["browser_check"].(map[string]any)["can_capture"], any(true))
	has(t, strs(started["required_evidence"])[0], "screenshot")
	if _, ok := started["capture_instead"]; ok {
		t.Fatal("capture_instead with a browser that starts")
	}
	f.proveAll()
	f.capture("page.html", "<p>Invited</p>")
	_, msg := f.finish()
	has(t, msg, "No screenshot was captured")
	hasNot(t, msg, "nothing goes back to the builder")
	f.capture("ac-01.png", "png")
	f.capture("flow.webm", "video")
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	if _, ok := done["evidence"]; ok {
		t.Fatal("a headless sentence for a run with screenshots")
	}
	eq(t, f.summary().EvidenceMode.Mode, "screen")
}

func TestNoBrowserHereFallsBackAndPasses(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", nil)
	f.screen.set(1, false, sandboxSaid)
	started := f.start()
	eq(t, started["evidence_mode"], any("headless"))
	eq(t, started["browser_check"].(map[string]any)["reason"], any("sandbox"))
	has(t, started["capture_instead"].(string), "Do not try to start a browser")
	has(t, strs(started["required_evidence"])[0], "without a browser")
	has(t, started["next"].(string), "without a screen")
	status := f.status()
	eq(t, status["evidence_mode"], any("headless"))
	if _, ok := status["capture_instead"]; !ok {
		t.Fatal("status says nothing of what to capture instead")
	}
	f.proveAll()
	f.capture("ac-01-page.html", "<p>Invited 3 of 5</p>")
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	eq(t, done["evidence_mode"], any("headless"))
	eq(t, done["evidence"], any(headlessSaid))
	s := f.summary()
	eq(t, s.EvidenceMode.Reason, "no-capture")
	eq(t, s.EvidenceMode.Said, headlessSaid)
	eq(t, s.BrowserCheck.Reason, "sandbox")
	eq(t, f.cellJSON()["stage"], any("verified"))
}

func TestTheFallbackStillNeedsAFileAndSaysWhatToCapture(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", nil)
	f.screen.set(1, false, sandboxSaid)
	f.start()
	f.proveAll()
	os.Remove(f.ev("consumer-run.log"))
	f.capture("notes.md", "not evidence of the right kind")
	_, msg := f.finish()
	has(t, msg, "INCOMPLETE_EVIDENCE")
	has(t, msg, "No record of driving the app without a browser")
	has(t, msg, "*.html")
	has(t, msg, "This is the verifier's own next step; nothing goes back to the builder.")
	hasNot(t, msg, "screenshot was captured")
	eq(t, f.cellJSON()["stage"], any("built"))
}

func TestABrowserThatStopsStartingDuringTheRun(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", nil)
	eq(t, f.start()["evidence_mode"], any("screen"))
	f.screen.set(1, false, sandboxSaid)
	f.proveAll()
	done, _ := f.finish() // finish sees no screenshot, checks again, and applies the fallback
	eq(t, done["status"], any(Pass))
	eq(t, done["evidence"], any(headlessSaid))
	eq(t, f.summary().BrowserCheck.CanCapture, false)
}

func TestBrowserCheckDuringTheRunRecordsTheAnswer(t *testing.T) {
	f := built(t)
	f.web("web", nil)
	f.start()
	f.screen.set(0, true, "")
	checked := f.ok("browser-check", ticket)
	eq(t, checked["status"], any("NO_SCREEN"))
	eq(t, checked["evidence_mode"], any("headless"))
	eq(t, checked["browser_check"].(map[string]any)["reason"], any("timed-out"))
	has(t, checked["capture_instead"].(string), "Capture instead")
	eq(t, f.results().BrowserCheck.Reason, "timed-out")
}

func TestRequireWaitsForAPersonAndNeverGoesToTheBuilder(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", map[string]any{"screen_evidence": "require"})
	f.screen.set(1, false, sandboxSaid)
	msg := f.refused("no-screen-capture", "start", ticket)
	has(t, msg, "verify.screen_evidence is 'require'")
	has(t, msg, "not sent back to the builder: it waits for a person")
	has(t, msg, "set verify.screen_evidence to 'prefer'")
	if _, err := os.Stat(f.ev(ResultsFile)); err == nil {
		t.Fatal("a refused start wrote results")
	}
	f.screen.set(0, false, "started")
	f.start()
	f.screen.set(1, false, sandboxSaid)
	f.proveAll()
	_, msg = f.finish()
	has(t, msg, "No screenshot was captured")
	has(t, msg, "it waits for a person")
	eq(t, f.cellJSON()["stage"], any("built"))
}

func TestNeverTriesNoBrowser(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", map[string]any{"screen_evidence": "never"})
	started := f.start()
	eq(t, len(f.screen.calls), 0)
	eq(t, started["evidence_mode"], any("headless"))
	if _, ok := started["browser_check"]; ok {
		t.Fatal("a browser check with screen_evidence never")
	}
	f.proveAll()
	done, _ := f.finish()
	eq(t, len(f.screen.calls), 0)
	eq(t, done["status"], any(Pass))
	has(t, done["evidence"].(string), "settings say not to capture the screen")
}

func TestRequiredEvidenceInTheSettingsStillWins(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.web("web", map[string]any{"required_evidence": map[string]any{"web": []string{"*.log"}}, "screen_evidence": "require"})
	f.screen.set(1, false, sandboxSaid)
	started := f.start()
	eq(t, len(f.screen.calls), 0)
	eq(t, join(strs(started["required_evidence"])), "*.log (*.log)")
	f.proveAll()
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	eq(t, f.summary().EvidenceMode.Reason, "setting")
}

func TestDesktopAndMobileAreTreatedTheSame(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	for _, c := range []struct{ appType, tool string }{{"desktop", "screencapture"}, {"mobile", "xcrun"}} {
		f.web(c.appType, nil) // a verified ticket may be verified again
		f.screen.set(1, false, "could not create image from display", c.tool)
		started := f.start()
		eq(t, started["evidence_mode"], any("headless"))
		if c.appType == "mobile" || runtime.GOOS == "darwin" {
			eq(t, f.screen.calls[0][0], "/fake/bin/"+c.tool)
		}
		f.proveAll()
		done, _ := f.finish()
		eq(t, done["status"], any(Pass))
		has(t, done["evidence"].(string), "Nothing here could capture the app's screen")
	}
}

func TestOtherAppTypesAreUnchanged(t *testing.T) {
	f := built(t)
	started := f.start()
	eq(t, len(f.screen.calls), 0)
	if _, ok := started["evidence_mode"]; ok {
		t.Fatal("an evidence mode for a library")
	}
	f.proveAll()
	f.finish()
	if f.summary().EvidenceMode != nil {
		t.Fatal("an evidence mode in a library's summary")
	}
}

func TestStartNamesTheRouteThatStartedAndSaysNoOther(t *testing.T) {
	f := built(t)
	f.web("web", nil)
	route := f.start()["browser_route"].(map[string]any)
	eq(t, route["tool"], any("playwright"))
	has(t, route["use"].(string), "mach verify do screenshot")
	has(t, route["not"].(string), "no other Playwright (Python or a copy on PATH)")
	has(t, f.words("start", ticket), "Browser route: ")
}

func TestTheProjectsOwnPlaywrightThroughNode(t *testing.T) {
	t.Parallel()
	route := routeOf(&ScreenCheck{CanCapture: true, Tried: []Tried{{Tool: "playwright (project-local)", Outcome: "started"}}}, "/work/repo")
	has(t, route.Use, "--env NODE_PATH=/work/repo/node_modules")
	has(t, route.Use, "-- node <script>")
}

func TestWithNothingThatStartsThereIsNoRoute(t *testing.T) {
	f := built(t)
	f.web("web", nil)
	f.screen.set(1, false, "Error: spawn EPERM: Operation not permitted\n")
	route := f.start()["browser_route"].(map[string]any)
	if route["tool"] != nil {
		t.Fatal(route)
	}
	has(t, route["use"].(string), "capture_instead")
}

// ---- design mocks (M14 part C) ----

var pngBytes = []byte("\x89PNG\r\n\x1a\nmock-picture-one")
var jpegBytes = []byte("\xff\xd8\xffmock-picture-two")

func hexOf(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

type mockItem struct {
	data     []byte
	scenario any
	binding  bool
}

func (f *fx) withMocks(appType string, items ...mockItem) map[string]any {
	f.t.Helper()
	f.setCell(map[string]any{"app_type": appType})
	var listed []map[string]any
	for _, it := range items {
		sum := hexOf(it.data)
		ext := ".png"
		if it.data[0] == 0xff {
			ext = ".jpg"
		}
		f.write(f.cell("mocks", sum+ext), string(it.data))
		listed = append(listed, map[string]any{"sha256": sum, "file": sum + ext, "for": it.scenario, "binding": it.binding})
	}
	if len(listed) == 2 && listed[0]["sha256"].(string) > listed[1]["sha256"].(string) {
		listed[0], listed[1] = listed[1], listed[0]
	}
	f.write(f.cell("mocks", "manifest.json"), map[string]any{"schema_version": 1, "mocks": listed})
	return f.start()
}

func (f *fx) proveAllWithVideo() {
	f.proveAll()
	f.write(f.ev("flow.webm"), "video")
}

func (f *fx) screenshot(name string) string {
	f.write(f.ev(name), string(append([]byte("\x89PNG\r\n\x1a\n"), []byte(name+time.Now().String())...)))
	return name
}

func TestEachMockNeedsASideBySideRecord(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	started := f.withMocks("web", mockItem{pngBytes, "AC-01", true})
	mock := started["compare_with_mocks"].([]any)[0].(map[string]any)
	eq(t, mock["id"], any("MOCK-1"))
	eq(t, mock["for"], any("AC-01"))
	eq(t, mock["binding"], any(true))
	eq(t, f.read(f.cell(mock["file"].(string))), string(pngBytes))
	f.proveAllWithVideo()
	f.screenshot("screen.png")
	_, msg := f.finish()
	has(t, msg, "No side-by-side record for MOCK-1 (the design mock for AC-01, binding)")
	if _, ok := f.status()["mocks_remaining"]; !ok {
		t.Fatal("status does not say which mocks remain")
	}
	text := "Opened the invite form after AC-01 and set it beside the mock."
	base := func(extra ...string) []string {
		return append([]string{"compare", ticket, "MOCK-1", "--note", text}, extra...)
	}
	mockFile := strings.TrimPrefix(mock["file"].(string), "evidence/")
	has(t, f.refused("capture-not-a-picture", base("--result", "matches", "--capture", f.capture("form.log", "text"))...), "must include a picture")
	has(t, f.refused("mock-as-evidence", base("--result", "matches", "--capture", mockFile)...), "approved design mock, not evidence")
	has(t, f.refused("refused", base("--result", "differs", "--capture", f.screenshot("screen.png"))...), "each difference in plain words")
	has(t, f.refused("mock-as-evidence", "record", ticket, "AC-01", "--result", "pass", "--evidence", mockFile, "--note", text), "approved design mock, not evidence")
	f.ok(base("--result", "matches", "--capture", f.screenshot("screen.png"))...)
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	s := f.summary()
	eq(t, s.Mocks["MOCK-1"].Result, "matches")
	eq(t, join(s.Mocks["MOCK-1"].Capture), "screen.png")
	eq(t, len(s.MockFindings), 0)
	eq(t, join(s.Checks["MOCK-1"].Evidence), mockFile+",screen.png")
	if contains(s.EvidenceKinds["screenshot"], mockFile) {
		t.Fatal("the mock counts as a screenshot")
	}
}

func TestABindingMockThatDiffersFailsTheCheck(t *testing.T) {
	f := built(t)
	f.withMocks("web", mockItem{pngBytes, "AC-01", true})
	f.proveAllWithVideo()
	f.ok("compare", ticket, "MOCK-1", "--result", "differs", "--capture", f.screenshot("screen.png"), "--difference", "The Send button is missing below the email field.",
		"--note", "Opened the invite form after AC-01 and set it beside the mock.")
	done, _ := f.finish()
	eq(t, done["status"], any(FailWithEvidence))
	has(t, f.read(f.ev(FindingsFile)), "MOCK-1 (design mock): differs:")
	has(t, f.read(f.ev(FindingsFile)), "The Send button is missing")
}

func TestANonBindingDifferenceOrNoComparisonGoesToTheProductSeat(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.withMocks("web", mockItem{pngBytes, "AC-01", false}, mockItem{jpegBytes, nil, false})
	f.proveAllWithVideo()
	first, other := "MOCK-1", "MOCK-2"
	if hexOf(pngBytes) > hexOf(jpegBytes) {
		first, other = other, first
	}
	f.ok("compare", ticket, first, "--result", "differs", "--capture", f.screenshot("screen.png"), "--difference", "The heading is larger than in the mock.",
		"--note", "Compared the invite form with the mock.")
	f.ok("compare", ticket, other, "--result", "cannot-compare", "--note", "The mock shows a mobile layout this web slice has no screen for.")
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	findings := strings.Join(f.summary().MockFindings, "\n")
	eq(t, len(f.summary().MockFindings), 2)
	has(t, findings, "differs: The heading is larger")
	has(t, findings, "could not be compared")
}

func TestABindingMockThatCouldNotBeComparedIsNotProven(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.withMocks("web", mockItem{pngBytes, "AC-01", true})
	f.proveAllWithVideo()
	f.ok("compare", ticket, "MOCK-1", "--result", "cannot-compare", "--note", "The screen needs a login the test project has no account for.")
	_, msg := f.finish()
	has(t, msg, "INCOMPLETE_EVIDENCE")
	has(t, msg, "it is binding, so it is not proven")
}

func TestWithoutAScreenABindingMockGoesToTheProductSeat(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.screen.set(1, false, sandboxSaid)
	eq(t, f.withMocks("web", mockItem{pngBytes, "AC-01", true})["evidence_mode"], any("headless"))
	f.proveAll()
	f.ok("compare", ticket, "MOCK-1", "--result", "cannot-compare", "--note", "No browser could start here, so the screen cannot be captured.")
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	has(t, f.summary().MockFindings[0], "could not be compared, because this change was verified without a screen")
}

func TestAChangedMockInTheTicketStopsVerification(t *testing.T) {
	f := built(t)
	f.setCell(map[string]any{"app_type": "web"})
	sum := hexOf(pngBytes)
	f.write(f.cell("mocks", sum+".png"), "\x89PNG\r\n\x1a\nanother picture")
	f.write(f.cell("mocks", "manifest.json"), map[string]any{"mocks": []map[string]any{{"sha256": sum, "file": sum + ".png", "for": "AC-01", "binding": true}}})
	has(t, f.refused("mock-changed", "start", ticket), "is not the approved picture")
}

func TestOtherAppTypesAndSlicesWithoutMocksAreUnchanged(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	started := f.withMocks("library", mockItem{pngBytes, "AC-01", true})
	if _, ok := started["compare_with_mocks"]; ok {
		t.Fatal("mocks for a library")
	}
	f.proveAll()
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	if f.summary().Mocks != nil {
		t.Fatal("mocks in a library's summary")
	}
}
