package verify

import (
	"encoding/json/v2"
	"fmt"
	"mach/internal/testkit"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/store"
)

// From tests/test_verify_faster.py: the driver's tools, a pass MACH's own output contradicts, the cap on tries, each
// check captured on its own, the kit, start's output, less driving, and the tests logs.

const failNote = "The spec expects the refusal message; the test asserts nothing about it, so it would pass if the feature did nothing."

// commitInWork commits in the build's checkout and moves the build report to the commit, as if the build finished there.
func (f *fx) commitInWork(files map[string]string) string {
	f.t.Helper()
	for name, text := range files {
		f.write(filepath.Join(f.work(), name), text)
	}
	f.p.GitIn(f.work(), "add", "-A")
	f.p.GitIn(f.work(), "commit", "-q", "-m", "more")
	head := f.p.GitIn(f.work(), "rev-parse", "HEAD")
	report := map[string]any{}
	if err := store.Read(f.cell("build-report.json"), &report); err != nil {
		f.t.Fatal(err)
	}
	report["head"] = head
	report["tests"].(map[string]any)["ran_on"] = head
	f.write(f.cell("build-report.json"), report)
	return head
}

func checkDriver(f *fx, check, text string) { f.write(f.ev(checksDir, check, driverFile), text) }

func TestTheHelperWritesEachCheckIntoItsOwnFolder(t *testing.T) {
	f := built(t)
	f.start()
	checkDriver(f, "AC-01", "set -e\nout=$(mach verify do run -- echo 42)\n"+
		"mach verify do expect 'the command printed 42' --text \"$out\" --equals 42\n"+
		"echo '{\"invite\": \"sent\"}' | mach verify do save result.json\n")
	files := strs(f.ok("capture", ticket, "AC-01")["checks"].([]any)[0].(map[string]any)["files"])
	eq(t, join(files), "checks/AC-01/01-echo.log,checks/AC-01/exit-codes.json,checks/AC-01/observed.txt,checks/AC-01/result.json,checks/AC-01/run.log")
	has(t, f.read(f.ev(checksDir, "AC-01", "01-echo.log")), "--- standard output ---\n42\n")
	has(t, f.read(f.ev(checksDir, "AC-01", observedFile)), "[AC-01] seen: the command printed 42")
	eq(t, f.read(f.ev(checksDir, "AC-01", "result.json")), "{\"invite\": \"sent\"}\n")
	f.ok("record", ticket, "AC-01", "--result", "pass", "--note", note)
	var evidence []string
	for _, e := range f.results().Records["AC-01"].Evidence {
		evidence = append(evidence, e.File)
	}
	want := append([]string{"checks/AC-01/driver.sh"}, files...)
	eq(t, join(evidence), join(sortedCopy(want)))
}

func sortedCopy(l []string) []string {
	out := append([]string{}, l...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestLocalhostOnlyAndDiscover(t *testing.T) {
	f := built(t)
	f.start()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<a href="/team">Team</a> <a href="/invite">Invite</a> <a href="https://example.com/x">x</a>`)
		case "/team":
			fmt.Fprint(w, "team")
		case "/away":
			http.Redirect(w, r, "https://example.com/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	checkDriver(f, "AC-01", fmt.Sprintf(`export MACH_BASE_URL=%s
if mach verify do http GET https://example.com/ > /dev/null; then echo "left this machine"; else echo "refused off this machine"; fi
echo "away $(mach verify do http GET /away --print status)"
mach verify do discover
`, site.URL))
	f.ok("capture", ticket, "AC-01")
	log := f.read(f.ev(checksDir, "AC-01", runLog))
	has(t, log, "refused off this machine")
	has(t, log, "example.com/ is not on this machine. MACH drives the app on localhost only.")
	has(t, log, "away 302") // not followed off this machine
	for _, line := range []string{"200  /\n", "200  /team\n", "404  /invite\n"} {
		has(t, log, line)
	}
	hasNot(t, log, "example.com/x")
	var found []map[string]any
	if err := json.Unmarshal([]byte(f.read(f.ev(checksDir, "AC-01", "discovered.json"))), &found); err != nil || len(found) != 3 {
		t.Fatal("discover saved", found, err)
	}
	has(t, f.read(f.ev(checksDir, "AC-01", "discover-start.http")), "HTTP 200")
}

func TestANotSeenOrAFailedDriverIsNeverAPass(t *testing.T) {
	f := built(t)
	f.start()
	// A driver that goes on past an expectation that did not hold (|| true) finishes; what it noted still stands.
	checkDriver(f, "AC-01", "mach verify do expect 'the Members page shows 4 of 5 seats' --held no || true\n")
	eq(t, f.ok("capture", ticket, "AC-01")["status"], any("CAPTURED"))
	has(t, f.refused("pass-contradicted", "record", ticket, "AC-01", "--result", "pass", "--note", note),
		"noted that the spec was not met: [AC-01] NOT seen: the Members page shows 4 of 5 seats")
	f.ok("record", ticket, "AC-01", "--result", "fail", "--note", failNote)
	// One that stops there (set -e) is a check that did not hold, not a broken driver.
	checkDriver(f, "AC-03", "set -e\nmach verify do expect 'the seat count is 4' --text 5 --equals 4\necho never\n")
	stopped := f.ok("capture", ticket, "AC-03")["checks"].([]any)[0].(map[string]any)
	eq(t, stopped["status"], any("NOT_SEEN"))
	has(t, stopped["said"].(string), `NOT seen: the seat count is 4 (it is "5")`)
	has(t, f.refused("pass-contradicted", "record", ticket, "AC-03", "--result", "pass", "--note", note), "ended with exit code 1")
	hasNot(t, f.read(f.ev(checksDir, "AC-03", runLog)), "never")
	checkDriver(f, "AC-02", "exit 3\n")
	f.ok("capture", ticket, "AC-02")
	has(t, f.refused("pass-contradicted", "record", ticket, "AC-02", "--result", "pass", "--note", note), "ended with exit code 3")
}

func TestFinishNeverPassesOverAContradictedPass(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	f.proveAll()
	r := f.results()
	last := "checks/AC-02/run.log"
	r.Unproven = map[string]Unproven{"AC-02": {Tries: 3, FailedTries: 3, LastOutput: &last}}
	if err := store.Write(f.ev(ResultsFile), r); err != nil {
		t.Fatal(err)
	}
	_, msg := f.finish()
	has(t, msg, "AC-02 is recorded as a pass, but MACH's own output says otherwise. AC-02 is marked unproven")
	if _, err := os.Stat(f.ev(SummaryFile)); err == nil {
		t.Fatal("a contradicted pass was finished")
	}
}

func (f *fx) crash(check string, times int) map[string]any {
	checkDriver(f, check, "echo 'the form was not found' >&2\nexit 2\n")
	var done map[string]any
	for i := 1; i <= times; i++ {
		done = f.ok("capture", ticket, check, "--note", fmt.Sprintf("try %d: the form was not found", i))
	}
	return done["checks"].([]any)[0].(map[string]any)
}

func TestADriverThatCrashesFallsBackToTheTestsThatNameIt(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	eq(t, f.crash("AC-01", 3)["status"], any("PROVEN_BY_TESTS"))
	has(t, f.read(f.ev(checksDir, "AC-01", testsLog)), "Tests that name AC-01, with their result in the run:")
	eq(t, f.ok("capture", ticket, "AC-01")["status"], any("PROVEN_BY_TESTS")) // not run again
	eq(t, len(f.results().Tries["AC-01"]), 3)
	f.ok("record", ticket, "AC-01", "--result", "pass", "--note", note) // its folder, now with tests.log, is its evidence
	for _, c := range targets[1:] {
		f.record(c)
	}
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	eq(t, len(done["not_driven"].(map[string]any)), 1)
	s := f.summary()
	has(t, s.Proof.NotDriven["AC-01"], "its driver failed 3 times without a verdict")
	eq(t, s.Tries["AC-01"], TryCount{3, 3})
	eq(t, len(s.UnprovenChecks), 0)
}

func TestAContradictionSeenAtTheCapIsAFailureForTheBuilder(t *testing.T) {
	f := built(t)
	f.start()
	checkDriver(f, "AC-02", "set -e\nmach verify do expect 'Invitation sent' --held no\n")
	var done map[string]any
	for i := 0; i < 3; i++ {
		done = f.ok("capture", ticket, "AC-02")
		if i < 2 {
			eq(t, done["checks"].([]any)[0].(map[string]any)["status"], any("NOT_SEEN"))
		}
	}
	eq(t, done["status"], any("FAILED"))
	r := f.results().Records["AC-02"]
	eq(t, r.Result, "fail")
	eq(t, r.By, "MACH")
}

func TestNothingToProveItWithStopsForAPersonNeverASendBack(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	eq(t, f.crash("R1", 3)["status"], any("UNPROVEN")) // no test names R1
	has(t, f.refused("pass-contradicted", "record", ticket, "R1", "--result", "pass", "--evidence", f.capture("consumer-run.log", "x\n"), "--note", note), "marked unproven")
	for _, c := range targets {
		if c != "R1" {
			f.record(c)
		}
	}
	done, _ := f.finish()
	eq(t, done["status"], any(NeedsPerson))
	eq(t, join(strs(done["unproven"])), "R1")
	has(t, done["next"].(string), "carry-on")
	eq(t, f.cellJSON()["stage"], any("blocked"))
	eq(t, join(sortedKeys(f.summary().UnprovenChecks)), "R1")
	has(t, f.read(f.ev(FindingsFile)), "## Not proven")
}

func TestTheCapIsASetting(t *testing.T) {
	f := built(t)
	f.configure(map[string]any{"max_tries": 1})
	eq(t, f.start()["max_tries"], any(float64(1)))
	eq(t, f.crash("R2", 1)["status"], any("UNPROVEN"))
}

func TestACheckCapturedAgainLeavesTheOthersRecorded(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	for _, c := range []string{"AC-01", "AC-02", "AC-03"} {
		checkDriver(f, c, fmt.Sprintf("mach verify do note '%s observed'\n", c))
	}
	f.ok("capture", ticket, "all")
	for _, c := range []string{"AC-01", "AC-02", "AC-03"} {
		f.ok("record", ticket, c, "--result", "pass", "--note", note)
	}
	for _, c := range targets[3:] {
		f.record(c)
	}
	checkDriver(f, "AC-02", "mach verify do note 'AC-02 observed again'\n")
	has(t, f.ok("capture", ticket, "AC-02")["checks"].([]any)[0].(map[string]any)["record_dropped"].(string), "was dropped")
	eq(t, join(strs(f.status()["remaining"])), "AC-02")
	f.write(f.ev(checksDir, "AC-03", observedFile), "edited afterwards\n")
	_, msg := f.finish()
	has(t, msg, "Not proven yet: AC-02.")
	has(t, msg, "Evidence for AC-03 changed or disappeared")
	hasNot(t, msg, "Evidence for AC-01")
}

func TestAKitFileIsSourcedAndHashedForReview(t *testing.T) {
	f := built(t)
	f.start()
	f.capture("kit/seed.sh", "admin_email() { echo admin@example.com; }\n")
	added := f.ok("kit", ticket, "--add", "kit/seed.sh", "--as", "seed.sh")
	eq(t, added["status"], any("ADDED"))
	eq(t, join(strs(added["files"])), "README.md,seed.sh")
	eq(t, len(added["added"].(map[string]any)["sha256"].(string)), 64)
	has(t, f.read(f.p.Path(".factory", "verify-kit", "README.md")), "$MACH_VERIFY_KIT")
	f.capture("kit/secret.sh", "TOKEN='ghp_"+"a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8'\n")
	has(t, f.refused("secret-in-kit", "kit", ticket, "--add", "kit/secret.sh"), "looks like it holds a secret")
	f.capture("kit/new.py", "X = 1\n")
	has(t, f.refused("kit-name", "kit", ticket, "--add", "kit/new.py"), "is not a usable name in the kit")
	checkDriver(f, "AC-01", ". \"$MACH_VERIFY_KIT/seed.sh\"\necho seeded \"$(admin_email)\"\n")
	f.ok("capture", ticket, "AC-01")
	has(t, f.read(f.ev(checksDir, "AC-01", runLog)), "seeded admin@example.com")
	f.ok("kit", ticket, "--rename", "seed.sh", "--as", "accounts/seed.sh")
	eq(t, len(f.results().KitAdded), 2) // seed.sh, and the rename
}

// A kit file MACH 0.38.1's drivers imported is Python: no driver uses it, and MACH says so where it lists the kit.
func TestA0381KitFileIsSaidToBeForAnEarlierVersion(t *testing.T) {
	f := built(t)
	f.write(f.p.Path(".factory", "verify-kit", "seed.py"), "def admin():\n    return 'admin@example.com'\n")
	tools := f.start()["driver_tools"].(map[string]any)
	has(t, tools["kit_earlier_version"].(string), "seed.py in the kit were written for an earlier version of MACH")
	listed := f.ok("kit", ticket)
	has(t, listed["earlier_version"].(string), "Write what they did again as a shell file")
	eq(t, join(strs(listed["files"])), "seed.py")
}

// A check's driver that MACH 0.38.1 wrote (driver.py) is never run. The check is one with no driver yet, MACH says
// why, and verification goes on.
func TestA0381DriverIsNotRunAndTheCheckHasNoDriverYet(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	ran := filepath.Join(t.TempDir(), "ran")
	old := fmt.Sprintf("open(%q, 'w').write('ran')\n", ran)
	f.write(f.ev(checksDir, "AC-01", oldDriverFile), old)
	has(t, f.refused("no-driver", "capture", ticket, "AC-01"), "evidence/checks/AC-01/driver.py was written for an earlier version of MACH")
	has(t, f.refused("no-driver", "capture", ticket, "all"), "The drivers of AC-01 were written for an earlier version of MACH")
	checkDriver(f, "AC-02", "mach verify do note 'AC-02 observed'\n")
	done := f.ok("capture", ticket, "AC-01", "AC-02")
	byID := map[string]map[string]any{}
	for _, c := range done["checks"].([]any) {
		byID[c.(map[string]any)["id"].(string)] = c.(map[string]any)
	}
	eq(t, byID["AC-01"]["status"], any("NO_DRIVER"))
	has(t, byID["AC-01"]["said"].(string), "Write the check's driver again as a shell script, evidence/checks/AC-01/driver.sh")
	eq(t, byID["AC-02"]["status"], any("CAPTURED"))
	// Named by its file, it is refused with what to write instead.
	f.capture("old-driver.py", old)
	has(t, f.refused("old-driver", "capture", ticket, "old-driver.py", "--out", "old.log"), "Write it again as old-driver.sh")
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("a 0.38.1 driver was run")
	}
	// Written again as a shell script, the check is driven, and the verification ends as any other.
	checkDriver(f, "AC-01", "mach verify do note 'AC-01 observed'\n")
	eq(t, f.ok("capture", ticket, "AC-01")["status"], any("CAPTURED"))
	f.proveAll()
	done, _ = f.finish()
	eq(t, done["status"], any(Pass))
}

func TestStartIsShortAndNamesTheDetailFile(t *testing.T) {
	f := built(t)
	text := f.words("start", ticket)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) >= 40 {
		t.Fatal(text)
	}
	has(t, text, f.cell(StartFile))
	has(t, text, "AC-01        drive  driven: the default for a scenario.")
	has(t, text, "Entry points: none from the builder.")
	has(t, text, "mach verify do discover")
	has(t, text, "No verify.run is set")
	if !strings.HasPrefix(lines[len(lines)-1], "Next: ") {
		t.Fatal(text)
	}
}

func TestTheBuildersEntryPointsReachTheVerifier(t *testing.T) {
	f := built(t)
	f.write(f.cell(EntryPoints), "POST /invites with {email}; the Members page is /team. Sign in as admin@example.com (test only).\n")
	has(t, f.words("start", ticket), "Entry points: "+f.cell(EntryPoints))
	has(t, f.readJSON(f.cell(StartFile))["entry_points"].(map[string]any)["text"].(string), "POST /invites")
}

func TestARecordingOnlyWhenTheProjectAsks(t *testing.T) {
	f := built(t)
	f.setCell(map[string]any{"app_type": "web"})
	eq(t, join(strs(f.start()["required_evidence"])), "screenshot (*.png, *.jpg, *.jpeg)")
	f.configure(map[string]any{"required_evidence": map[string]any{"web": []string{"*.png", "*.webm"}}})
	eq(t, join(strs(f.start()["required_evidence"])), "*.png (*.png),*.webm (*.webm)")
}

func TestTagsInTheSpecChooseHowEachCheckIsProven(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	spec := f.readJSON(f.cell("spec.json"))
	scenario := spec["scenarios"].([]any)[1].(map[string]any)
	scenario["title"] = scenario["title"].(string) + " [proof: tests]"
	f.write(f.cell("spec.json"), spec)
	f.write(f.cell("spec.md"), f.read(f.cell("spec.md"))+"\n[proof: tests] R4\n")
	started := f.start()
	var proofs []string
	for _, item := range started["prove"].([]any) {
		m := item.(map[string]any)
		proofs = append(proofs, m["id"].(string)+"="+m["proof"].(string))
	}
	eq(t, join(proofs), "AC-01=drive,AC-02=tests,AC-03=drive,R1=drive,R2=drive,R3=drive,R4=tests,R5=drive")
	named := f.read(f.ev(checksDir, "AC-02", testsLog))
	has(t, named, "not driven: the spec tags it [proof: tests]")
	has(t, named, "ok       tests/test_scenarios.py :: test_release")
	has(t, f.read(f.ev(checksDir, "R4", testsLog)), "No test names R4.")
	has(t, f.refused("pass-contradicted", "record", ticket, "R4", "--result", "pass", "--note", note), "No test names R4")
	f.ok("record", ticket, "AC-02", "--result", "pass", "--note", note)
}

func TestTheOldTemplateValueNoLongerDrivesNeighboursAtEveryRisk(t *testing.T) {
	for _, c := range []struct {
		verify map[string]any
		said   bool
	}{{map[string]any{"neighbours": 2}, true}, {map[string]any{"neighbours": 2, "neighbours_every_risk": true}, false}, {map[string]any{"neighbours": 3}, false}} {
		t.Run(fmt.Sprint(c.verify), func(t *testing.T) {
			f := built(t)
			f.configure(c.verify)
			note, _ := f.start()["neighbours_note"].(string)
			if strings.Contains(note, "this change is Medium risk") != c.said {
				t.Fatal(note)
			}
		})
	}
}

func TestAReusedRunNeedsRealOutput(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	started := f.start()
	if _, ok := started["suite"].(map[string]any)["reused"]; ok {
		t.Fatal("a finish that kept no output was reused") // the 0.38.1 build reused an earlier run and kept no output
	}
	has(t, f.read(f.ev(suiteLog)), "Ran ")
	f.write(f.cell("build-suite.log"), "$ tests\n\nRan 3 tests in 0.01s\n\nOK\n")
	report := map[string]any{}
	if err := store.Read(f.cell("build-report.json"), &report); err != nil {
		t.Fatal(err)
	}
	report["tests"].(map[string]any)["log"] = "build-suite.log"
	f.write(f.cell("build-report.json"), report)
	started = f.start()
	eq(t, started["suite"].(map[string]any)["reused"].(map[string]any)["from"], any("build finish"))
	has(t, f.read(f.ev(suiteLog)), "--- the build's output ---")
}

const rulesTest = "import unittest\n\n\nclass Rules(unittest.TestCase):\n"

func rulesFile(failR2 bool) string {
	var b strings.Builder
	b.WriteString(rulesTest)
	for n := 1; n <= 5; n++ {
		body := "self.assertTrue(True)"
		if n == 2 && failR2 {
			body = "self.assertEqual(1, 2)"
		}
		fmt.Fprintf(&b, "    def test_r%d(self):\n        \"\"\"R%d\"\"\"\n        %s\n\n", n, n, body)
	}
	return b.String()
}

func TestEachNamedTestWithItsResult(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.commitInWork(map[string]string{"tests/test_rules.py": rulesFile(true)})
	f.configure(map[string]any{"proof": "tests"})
	f.start()
	text := f.read(f.ev(checksDir, "R2", testsLog))
	has(t, text, "FAIL     tests/test_rules.py :: test_r2")
	has(t, text, "Output of test_r2:")
	has(t, text, "AssertionError: 1 != 2")
	has(t, f.read(f.ev(checksDir, "R1", testsLog)), "ok       tests/test_rules.py :: test_r1")
	has(t, f.refused("pass-contradicted", "record", ticket, "R2", "--result", "pass", "--note", note), "did not pass")
	f.ok("record", ticket, "R1", "--result", "pass", "--note", note)
}

// The tests are the proof from start to verdict (tests/test_verify_faster.py ThroughReviewTest, its verify half).
func TestTestsAreTheProofThroughTheVerdict(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.commitInWork(map[string]string{"tests/test_rules.py": rulesFile(false), "specs/notes.md": "[proof: tests] AC-03\n"})
	f.setCell(map[string]any{"app_type": "web"})
	f.configure(map[string]any{"proof": map[string]any{"web": "tests"}})
	started := f.start()
	eq(t, started["proof"].(map[string]any)["proof"], any("tests"))
	eq(t, len(strs(started["required_evidence"])), 0)
	eq(t, len(f.screen.calls), 0)
	eq(t, f.ok("capture", ticket, "AC-01")["status"], any("NOT_DRIVEN"))
	for _, c := range targets {
		f.ok("record", ticket, c, "--result", "pass", "--note", note)
	}
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	eq(t, done["proof"], any("tests"))
	s := f.summary()
	eq(t, join(s.Checks["AC-01"].Evidence), "checks/AC-01/tests.log")
	eq(t, s.Proof.NotDriven["AC-01"], "not driven: verify.proof for web is 'tests', the project's choice")
	eq(t, join(s.Proof.TagsAddedByBuild), "specs/notes.md: [proof: tests] AC-03")
	has(t, s.RunRecipe.Said, "No verify.run is set")
}
