package verify

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"mach/internal/store"
)

// From tests/test_verify.py: start gates, evidence records, and the verdict.

func TestOnlyAnUnchangedBuiltTicketCanBeVerified(t *testing.T) {
	f := from(t, "building")
	has(t, f.refused("wrong-stage", "start", ticket), "Only a built ticket can be verified")

	f = fromSerial(t, "built")
	f.write(f.work()+"/stray.txt", "x")
	has(t, f.refused("uncommitted-changes", "start", ticket), "uncommitted changes")
	f.p.GitIn(f.work(), "add", "-A")
	f.p.GitIn(f.work(), "commit", "-q", "-m", "sneaky")
	has(t, f.refused("code-changed", "start", ticket), "changed after the build finished")
}

func TestStartRerunsTheSuiteAndListsWhatToProve(t *testing.T) {
	f := built(t)
	f.write(f.p.Path(".factory/holdouts/LOCAL-001/edge case.md"), "Invite with an upper-case address.")
	started := f.start()
	eq(t, started["status"], any("STARTED"))
	eq(t, started["app_type"], any("library"))
	eq(t, started["suite"].(map[string]any)["passed"], any(true))
	eq(t, started["contracts"].(map[string]any)["valid"], any(true))
	eq(t, join(ids(started["prove"])), join(append(append([]string{}, targets...), "H-edge-case")))
	prove := started["prove"].([]any)
	r1 := prove[3].(map[string]any)
	eq(t, fmt.Sprint(r1["conditions"].(map[string]any)["Admin active"]), "[No]")
	for _, item := range prove {
		eq(t, item.(map[string]any)["proof"], any("drive"))
	}
	eq(t, r1["proof_why"], any("driven: no test names this decision matrix rule"))
	has(t, r1["prove"].(string), "with data you choose yourself")
	eq(t, prove[0].(map[string]any)["driver"], any("evidence/checks/AC-01/driver.py"))
	has(t, strs(started["required_evidence"])[0], "transcript of calling the library")
	has(t, f.read(f.ev(suiteLog)), "exit code: 0")
	has(t, f.read(f.ev(contractLog)), "no contract files")
	eq(t, f.p.GitIn(f.work(), "status", "--porcelain"), "")
	// The station.entered and the passing gate are on the lifecycle log.
	log := f.read(f.cell("lifecycle.jsonl"))
	has(t, log, `"gate":"verify.start"`)
	has(t, log, `"station.entered"`)
}

func TestByproductsOfRunningTestsDoNotBlockVerification(t *testing.T) {
	f := built(t)
	f.write(f.work()+"/src/__pycache__/a.cpython-314.pyc", "x")
	f.write(f.work()+"/.pytest_cache/README.md", "x")
	eq(t, f.start()["status"], any("STARTED"))
}

func TestRestartArchivesEarlierEvidence(t *testing.T) {
	f := built(t)
	f.start()
	f.record("AC-01")
	f.start()
	if _, err := os.Stat(f.ev("previous-1", "consumer-run.log")); err != nil {
		t.Fatal("the earlier evidence was not kept")
	}
	eq(t, join(strs(f.status()["remaining"])), join(targets))
}

func TestRecordNeedsStartAndRealFreshEvidence(t *testing.T) {
	f := built(t)
	has(t, f.refused("not-started", "record", ticket, "AC-01", "--result", "pass", "--evidence", "x.log", "--note", note), "has not started")
	f.start()
	name := f.capture("consumer-run.log", "AC-01 ok\n")
	base := []string{"record", ticket, "AC-01", "--result", "pass"}
	with := func(extra ...string) []string { return append(append([]string{}, base...), extra...) }
	has(t, f.refused("unknown-item", "record", ticket, "AC-99", "--result", "pass", "--evidence", name, "--note", note), "is not something this verification must prove")
	has(t, f.refused("refused", with("--evidence", name, "--note", "works")...), "what you did and what you observed")
	has(t, f.refused("refused", with("--evidence", "missing.log", "--note", note)...), "does not exist or is empty")
	has(t, f.refused("refused", with("--evidence", f.capture("empty.log", ""), "--note", note)...), "does not exist or is empty")
	has(t, f.refused("outside-evidence", with("--evidence", "../plan.md", "--note", note)...), "outside the evidence folder")
	has(t, f.refused("builder-evidence", with("--evidence", "test-suite.log", "--note", note)...), "builder's own test run is not evidence")
	f.capture("old.log", "x")
	old(t, f.ev("old.log"))
	has(t, f.refused("stale-evidence", with("--evidence", "old.log", "--note", note)...), "older than this verification run")
	done := f.record("AC-01")
	eq(t, done["status"], any("RECORDED"))
	eq(t, join(strs(done["remaining"])), join(targets[1:]))
	has(t, f.read(f.cell("lifecycle.jsonl")), `"verify.check_recorded"`)
}

const driverText = `import os, sys
from app.invite import invite
print("argv", sys.argv[1:])
print("cwd is workdir", os.getcwd() == os.environ["MACH_VERIFY_WORKDIR"])
for check in ("AC-01", "AC-02", "AC-03", "R1", "R2", "R3", "R4", "R5"):
    print(check, "invite('sam@example.com') returned", repr(invite("sam@example.com")))
if not sys.stdin.isatty():
    print("stdin", sys.stdin.read().strip() or "(empty)")
print("to stderr", file=sys.stderr)
sys.exit(int(os.environ.get("DRIVER_EXIT", "0")))
`

func TestCaptureRunsTheDriverAsAConsumerAndSavesItsTranscript(t *testing.T) {
	f := built(t)
	has(t, f.refused("not-started", "capture", ticket, "driver.py", "--out", "consumer-run.log"), "has not started")
	f.start()
	f.capture("driver.py", driverText)
	f.capture("answers.txt", "yes\n")
	done := f.exact("verify", "capture", ticket, "driver.py", "--out", "consumer-run.log", "--input", "answers.txt", "--json", "--", "--seats", "5")
	eq(t, done["status"], any("CAPTURED"))
	eq(t, done["file"], any("consumer-run.log"))
	eq(t, done["exit_code"], any(float64(0)))
	log := f.read(f.ev("consumer-run.log"))
	if !strings.HasPrefix(log, "$ python3 -B evidence/driver.py --seats 5 < evidence/answers.txt\n(in ") {
		t.Fatal(log)
	}
	for _, line := range []string{"argv ['--seats', '5']", "cwd is workdir True", "stdin yes", "--- standard error ---\nto stderr", "exit code: 0"} {
		has(t, log, line)
	}
	// The verifier never changes the ticket: nothing is left in the checkout, not even byte code.
	eq(t, f.p.GitIn(f.work(), "status", "--porcelain", "--ignored"), "")
	for _, target := range targets {
		f.ok("record", ticket, target, "--result", "pass", "--evidence", "consumer-run.log", "--note", note)
	}
	got, _ := f.finish()
	eq(t, got["status"], any(Pass))
}

func TestAFailingDriverIsCapturedNotHidden(t *testing.T) {
	f := built(t)
	f.start()
	f.capture("driver.py", strings.Replace(driverText, `int(os.environ.get("DRIVER_EXIT", "0"))`, "3", 1))
	done := f.ok("capture", ticket, "driver.py", "--out", "run.log")
	eq(t, done["exit_code"], any(float64(3)))
	has(t, f.read(f.ev("run.log")), "exit code: 3")
	f.capture("slow.py", "import time\ntime.sleep(30)\n")
	done = f.ok("capture", ticket, "slow.py", "--out", "slow.log", "--timeout", "1")
	eq(t, done["exit_code"], any(float64(124)))
	has(t, f.read(f.ev("slow.log")), "Still running after 1 seconds; stopped.")
}

func TestCaptureRunsOnlyAScriptInTheEvidenceFolderAndWritesOnlyThere(t *testing.T) {
	f := built(t)
	f.start()
	f.capture("driver.py", driverText)
	c := func(extra ...string) []string { return append([]string{"capture", ticket}, extra...) }
	has(t, f.refused("no-driver", c("missing.py", "--out", "a.log")...), "not a Python script in the evidence folder")
	has(t, f.refused("no-driver", c(f.capture("notes.txt", "x"), "--out", "a.log")...), "not a Python script in the evidence folder")
	has(t, f.refused("outside-evidence", c("../repo/app/invite.py", "--out", "a.log")...), "outside the evidence folder")
	has(t, f.refused("outside-evidence", c(f.work()+"/app/invite.py", "--out", "a.log")...), "relative to the evidence folder")
	has(t, f.refused("outside-evidence", c("driver.py", "--out", "../plan.md")...), "outside the evidence folder")
	has(t, f.refused("outside-evidence", c("driver.py", "--out", "../repo/app/invite.py")...), "outside the evidence folder")
	for _, reserved := range []string{"test-suite.log", "results.json", "summary.json", "contract-check.log", "driver.py", "other.py", "previous-1/x.log"} {
		has(t, f.refused("reserved-file", c("driver.py", "--out", reserved)...), "cannot be written by capture")
	}
	has(t, f.refused("no-input", c("driver.py", "--out", "a.log", "--input", "nothing.txt")...), "does not exist in the evidence folder")
	has(t, f.refused("refused", c("driver.py", "--out", "a.log", "--timeout", "0")...), "from 1 to 3600")
	has(t, f.read(f.ev(suiteLog)), "exit code: 0")
	if _, err := os.Stat(f.ev("a.log")); err == nil {
		t.Fatal("a refused capture wrote its output")
	}
}

func (f *fx) entries(failing ...string) []map[string]any {
	name := f.capture("consumer-run.log", "AC-01 ok\n")
	var out []map[string]any
	for _, t := range targets {
		e := map[string]any{"id": t, "result": "pass", "evidence": []string{name}, "note": note}
		if t == "R5" {
			e["evidence"] = name
		}
		if contains(failing, t) {
			e["result"], e["note"] = "fail", "The spec expects a refusal; "+t+" was accepted and a seat was taken."
		}
		out = append(out, e)
	}
	return out
}

func TestRecordsEveryCheckFromOneFile(t *testing.T) {
	f := built(t)
	started := f.start()
	eq(t, started["records_file"], any(f.cell(RecordsFile)))
	f.write(f.cell(RecordsFile), f.entries("R4"))
	done := f.ok("record", ticket, "--from", f.cell(RecordsFile))
	eq(t, done["status"], any("RECORDED"))
	eq(t, join(strs(done["ids"])), join(targets))
	eq(t, done["results"].(map[string]any)["R4"], any("fail"))
	eq(t, done["remaining"], any("none; run finish"))
	got, _ := f.finish()
	eq(t, got["status"], any(FailWithEvidence))
	has(t, f.read(f.ev(FindingsFile)), "1. R4 (matrix rule): The spec expects a refusal")
}

func TestAFileWithOneBadCheckRecordsNothing(t *testing.T) {
	f := built(t)
	f.start()
	entries := f.entries()
	f.capture("old.log", "x")
	old(t, f.ev("old.log"))
	for _, c := range []struct {
		key  string
		val  any
		code string
		want string
	}{
		{"evidence", []string{"old.log"}, "stale-evidence", "older than this verification run"},
		{"evidence", []string{"test-suite.log"}, "builder-evidence", "builder's own test run"},
		{"evidence", []string{"../plan.md"}, "outside-evidence", "outside the evidence folder"},
		{"evidence", []string{}, "refused", "name at least one evidence file"},
		{"note", "works", "refused", "what you did and what you observed"},
		{"id", "AC-99", "unknown-item", "is not something this verification must prove"},
		{"result", "maybe", "refused", "must be 'pass' or 'fail'"},
		{"evidence", []string{"summary.json"}, "refused", "does not exist or is empty"},
	} {
		changed := make([]map[string]any, len(entries))
		for i, e := range entries {
			changed[i] = map[string]any{}
			for k, v := range e {
				changed[i][k] = v
			}
		}
		changed[len(changed)-1][c.key] = c.val
		f.write(f.cell(RecordsFile), changed)
		has(t, f.refused(c.code, "record", ticket, "--from", f.cell(RecordsFile)), c.want)
		eq(t, join(strs(f.status()["remaining"])), join(targets)) // nothing was recorded
	}
	f.write(f.cell(RecordsFile), append(entries, entries[0]))
	has(t, f.refused("records-invalid", "record", ticket, "--from", f.cell(RecordsFile)), "more than once")
	f.write(f.cell(RecordsFile), map[string]any{"AC-01": "pass"})
	has(t, f.refused("records-invalid", "record", ticket, "--from", f.cell(RecordsFile)), "must be a JSON list")
	has(t, f.refused("records-unreadable", "record", ticket, "--from", f.cell("nothing.json")), "is missing or is not valid JSON")
}

func TestTheRecordsFileIsNeverEvidence(t *testing.T) {
	f := built(t)
	f.start()
	f.write(f.ev("records.json"), f.entries())
	has(t, f.refused("records-in-evidence", "record", ticket, "--from", f.ev("records.json")), "must not be in the evidence folder")
	f.write(f.cell(RecordsFile), f.entries())
	has(t, f.refused("refused", "record", ticket, "AC-01", "--from", f.cell(RecordsFile)), "either --from with a records file, or one check")
	has(t, f.refused("refused", "record", ticket, "AC-01"), "record needs --result, --evidence, --note")
	// A relative name is found in the ticket's folder, so no change of directory is needed.
	eq(t, f.ok("record", ticket, "--from", RecordsFile)["status"], any("RECORDED"))
	// A new run starts from nothing: the applied records file is removed with the earlier evidence kept aside.
	f.start()
	if _, err := os.Stat(f.cell(RecordsFile)); err == nil {
		t.Fatal("the records file of the earlier run is still there")
	}
}

func TestIncompleteUntilEverythingIsProven(t *testing.T) {
	f := built(t)
	f.start()
	f.record("AC-01")
	_, msg := f.finish()
	has(t, msg, "INCOMPLETE_EVIDENCE")
	has(t, msg, "Not proven yet: AC-02, AC-03, R1, R2, R3, R4, R5")
	if _, err := os.Stat(f.ev(SummaryFile)); err == nil {
		t.Fatal("an incomplete verification wrote a summary")
	}
	eq(t, f.cellJSON()["stage"], any("built"))
}

func TestPass(t *testing.T) {
	f := built(t)
	f.start()
	f.proveAll()
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	eq(t, done["checks_passed"], any(float64(8)))
	eq(t, done["checks_failed"], any(float64(0)))
	s := f.summary()
	eq(t, s.Status, Pass)
	eq(t, s.ContractValid, true)
	eq(t, s.HoldoutTestsPassed, true)
	eq(t, s.AppType, "library")
	var files []string
	for _, e := range s.EvidenceFiles {
		files = append(files, e.File)
	}
	eq(t, join(files), "consumer-run.log,contract-check.log,test-suite.log")
	eq(t, s.Proof.Proof, "drive")
	eq(t, len(s.Proof.ByTests), 0)
	eq(t, s.Checks["R2"].Kind, "matrix rule")
	cell := f.cellJSON()
	eq(t, cell["stage"], any("verified"))
	eq(t, cell["verification"], any(Pass))
	has(t, f.read(f.cell("lifecycle.jsonl")), `"station.exited"`)
}

func TestFailureWritesFindingsAndReturnsToBuild(t *testing.T) {
	f := built(t)
	f.start()
	f.proveAll("R4")
	done, _ := f.finish()
	eq(t, done["status"], any(FailWithEvidence))
	eq(t, done["checks_failed"], any(float64(1)))
	has(t, f.read(f.ev(FindingsFile)), "1. R4 (matrix rule): The spec expects the invitation to be refused")
	s := f.summary()
	eq(t, s.Status, FailWithEvidence)
	eq(t, s.HoldoutTestsPassed, false)
	eq(t, f.cellJSON()["stage"], any("built"))
	eq(t, f.cellJSON()["verification"], any(FailWithEvidence))
}

func TestTamperedEvidenceAndEditedCodeAreCaught(t *testing.T) {
	f := built(t)
	f.start()
	f.proveAll()
	f.write(f.ev("consumer-run.log"), "rewritten afterwards\n")
	f.write(f.work()+"/app/invite.py", "def invite(email):\n    return 'patched'\n")
	_, msg := f.finish()
	has(t, msg, "changed or disappeared after it was recorded")
	has(t, msg, "A verifier never edits the ticket's code")
}

func TestRequiredEvidenceDependsOnAppType(t *testing.T) {
	f := built(t)
	f.start()
	f.setCell(map[string]any{"app_type": "web"})
	f.proveAll()
	_, msg := f.finish()
	has(t, msg, "No screenshot was captured")
	hasNot(t, msg, "recording") // a web slice needs screenshots only, unless verify.required_evidence asks
	f.capture("ac-01.png", "png")
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
}

func TestCLIExitCodesMustBeRealAndCoverEveryCheck(t *testing.T) {
	f := built(t)
	f.setCell(map[string]any{"app_type": "cli"})
	f.start() // the app type is fixed when verification starts
	f.proveAll()
	f.capture("exit-codes.json", "[]")
	_, msg := f.finish()
	has(t, msg, "exit-codes.json must be a list of")
	f.write(f.ev("exit-codes.json"), []map[string]any{{"command": "tool count a.txt", "exit_code": 0, "check": "AC-01"},
		{"command": "tool count b.txt", "exit_code": 2, "check": []string{"AC-02", "R1"}}})
	_, msg = f.finish()
	has(t, msg, "exit-codes.json has no command for: AC-03, R2, R3, R4, R5")
	var all []map[string]any
	for _, t := range targets {
		all = append(all, map[string]any{"command": "tool check " + t, "exit_code": 0, "check": t})
	}
	f.write(f.ev("exit-codes.json"), all)
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	s := f.summary()
	eq(t, join(s.EvidenceKinds["terminal session"]), "consumer-run.log")
	eq(t, join(s.EvidenceKinds["exit codes"]), "exit-codes.json")
}

func TestRequiredEvidenceCanBeSetInConfig(t *testing.T) {
	f := built(t)
	f.start()
	f.configure(map[string]any{"required_evidence": map[string]any{"library": []string{"api-surface.txt"}}})
	f.proveAll()
	_, msg := f.finish()
	has(t, msg, "No api-surface.txt was captured")
}

func TestFailingSuiteOrBadContractFailsVerification(t *testing.T) {
	f := built(t)
	report := map[string]any{}
	if err := store.Read(f.cell("build-report.json"), &report); err != nil {
		t.Fatal(err)
	}
	tests := report["tests"].(map[string]any)
	tests["command"] = "python3 -c 'raise SystemExit(4)'"
	delete(tests, "ran_on") // no record of a run on this commit, so the suite is run again
	f.write(f.cell("build-report.json"), report)
	f.setCell(map[string]any{"contracts": []string{"app/__init__.py", "proto/missing.schema.json"}})
	started := f.start()
	eq(t, started["suite"].(map[string]any)["passed"], any(false))
	eq(t, started["contracts"].(map[string]any)["valid"], any(false))
	has(t, f.read(f.ev(contractLog)), "FAIL proto/missing.schema.json: missing")
	f.proveAll()
	done, _ := f.finish()
	eq(t, done["status"], any(FailWithEvidence))
	eq(t, len(done["failures"].([]any)), 2)
}

// The 0.38.1 records of a verified ticket are read and written back with nothing lost, and the station carries a
// verified ticket on: verifying it again keeps the earlier run in previous-1/.
func TestThe0381VerifiedRecordsSurviveAndAreVerifiedAgain(t *testing.T) {
	f := from(t, "verified")
	for _, name := range []string{ResultsFile, SummaryFile} {
		before := f.read(f.ev(name))
		var v any = &Results{}
		if name == SummaryFile {
			v = &Summary{}
		}
		if err := store.Read(f.ev(name), v); err != nil {
			t.Fatal(err)
		}
		if err := store.Write(f.ev(name+".again"), v); err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := store.Unmarshal([]byte(before), &a); err != nil {
			t.Fatal(err)
		}
		if err := store.Unmarshal([]byte(f.read(f.ev(name+".again"))), &b); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(a) != fmt.Sprint(b) {
			t.Fatalf("%s lost something on a read and a write:\n%v\n%v", name, a, b)
		}
		os.Remove(f.ev(name + ".again"))
	}
	eq(t, f.status()["started"], any(true))
	eq(t, join(strs(f.status()["proven"])), join(targets))
	f.start()
	if _, err := os.Stat(f.ev("previous-1", SummaryFile)); err != nil {
		t.Fatal("the 0.38.1 run was not kept in previous-1")
	}
	f.proveAll()
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	eq(t, f.cellJSON()["stage"], any("verified"))
}

// The records 0.38.1 left in a ticket under review and in an approved one are read as they are: a verdict that passed
// is nothing a person can set aside, a ticket past verification cannot be started again, and an earlier run kept in
// previous-1/ is never counted as this run's evidence.
func TestTheRecordsOfATicketUnderReviewAndOfAnApprovedOneAreRead(t *testing.T) {
	f := from(t, "review-round-1")
	eq(t, f.summary().Status, Pass)
	eq(t, f.status()["started"], any(true))
	has(t, f.refused("no-verdict", "again", ticket, "--by", "Dana Smith"), "has no verdict to set aside")
	has(t, f.refused("not-unproven", "after-release", ticket, "--check", "R1", "--by", "Dana Smith", "--reason", reason), "is not stopped")

	g := fromSerial(t, "approved")
	eq(t, g.summary().Status, Pass)
	has(t, g.refused("wrong-stage", "start", ticket), "Only a built ticket can be verified")
	files := newVT(t, g).evidenceFiles()
	if len(files) == 0 {
		t.Fatal("no evidence read")
	}
	for _, name := range files {
		if strings.HasPrefix(name, "previous-") {
			t.Fatalf("%s from an earlier run counted as this run's evidence", name)
		}
	}
}
