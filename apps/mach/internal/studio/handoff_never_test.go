package studio

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Never blocked: anyone on the project may take over what someone else is working on. MACH warns first and does what
// the product manager asked (0.38.1: tests/test_never_blocked_studio.py TakeOverTest, NotApprovedRecordTest,
// PublishOverTest, RequestTakenTest, NoSendingAwayTest).

// warnedFirst is Done.warned_first: the warning leads the note, and is among the warnings.
func warnedFirst(t *testing.T, result obj, words string) {
	t.Helper()
	note, _ := result["note"].(string)
	firstSentence, _, _ := strings.Cut(note, ". ")
	if !strings.HasPrefix(note, words) && !strings.Contains(firstSentence+".", words) {
		t.Fatalf("the note does not start with the warning %q: %q", words, note)
	}
	var warned []string
	for _, w := range list(result["warned"]) {
		warned = append(warned, w.(string))
	}
	if len(warned) == 0 {
		warned = []string{note}
	}
	contains(t, "warned", strings.Join(warned, " "), words)
}

// TestTakingOverAlwaysOpensTheSlice: P1. Changed after approval, without an approval, a draft or epic of the product
// manager's own holding the number, a dependency not here: slice take opens it, warning first.
func TestTakingOverAlwaysOpensTheSlice(t *testing.T) {
	t.Parallel()
	t.Run("changed after approval", func(t *testing.T) {
		t.Parallel()
		gh, _, b := adaReady(t)
		n := sliceIssues(gh, "SLICE-001")[0].Number
		gh.Issue(n).Body = strings.ReplaceAll(gh.Issue(n).Body, "Admins wait a day", "Anyone waits a day")
		taken := ok(t, b, "slice", "take", itoa(n))
		warnedFirst(t, taken, "#"+itoa(n)+"'s text was changed on GitHub after @ada-pm approved it.")
		if taken["taken"] != true || taken["approved_here"] != false {
			t.Fatalf("take: %v", taken)
		}
	})
	t.Run("no approval", func(t *testing.T) {
		t.Parallel()
		gh, _, b := adaReady(t)
		n := sliceIssues(gh, "SLICE-001")[0].Number
		gh.Issue(n).Comments = nil
		warnedFirst(t, ok(t, b, "slice", "take", itoa(n)), "#"+itoa(n)+" has no approval for the version it holds.")
	})
	t.Run("a draft holding the number", func(t *testing.T) {
		t.Parallel()
		gh := hub()
		a, b := pmOn(t, gh), pmOn(t, gh)
		ok(t, b, "project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together")
		ok(t, b, "epic", "add", "--title", "Team membership", "--criterion", "Only invited people can join")
		ok(t, b, "slice", "new", "--epic", "EPIC-001", "--title", "Ben's own idea")
		projectAndEpic(t, a)
		readyAs(t, a, drafted(t, a, "Invite a teammate"))
		gh.Login = "ben-pm"
		taken := ok(t, b, "slice", "take", "SLICE-001")
		if !regexp.MustCompile(`^Your draft SLICE-001 is now SLICE-\d{3}, so #\d+ could open as SLICE-001\.`).MatchString(taken["note"].(string)) {
			t.Fatalf("note: %q", taken["note"])
		}
	})
	t.Run("a dependency not here", func(t *testing.T) {
		t.Parallel()
		_, _, b := adaReady(t, true)
		taken := ok(t, b, "slice", "take", "SLICE-002")
		if first := list(taken["opened_first"]); len(first) != 1 || first[0] != "SLICE-001" {
			t.Fatalf("opened first: %v", taken["opened_first"])
		}
	})
	t.Run("an epic holding the number", func(t *testing.T) {
		t.Parallel()
		_, _, b := adaReady(t)
		ok(t, b, "epic", "add", "--title", "Billing", "--criterion", "Invoices are sent")
		contains(t, "note", ok(t, b, "slice", "take", "SLICE-001")["note"].(string), "Your epic EPIC-001 is now EPIC-002")
	})
}

// TestASliceOpenedWithoutAnApprovalIsRecordedAsNotApproved: why and since when, in the ledger, status and next actions,
// until it is marked ready; and taking theirs works for a version changed after approval.
func TestASliceOpenedWithoutAnApprovalIsRecordedAsNotApproved(t *testing.T) {
	t.Parallel()
	t.Run("edited", func(t *testing.T) {
		t.Parallel()
		gh, _, b := adaReady(t)
		n := sliceIssues(gh, "SLICE-001")[0].Number
		gh.Issue(n).Body = strings.ReplaceAll(gh.Issue(n).Body, "Admins wait a day", "Anyone waits a day")
		ok(t, b, "slice", "take", itoa(n))
		entry := at(ledgerObj(t, b), "slices", "SLICE-001").(obj)
		if at(entry, "not_approved", "why") != "edited" || entry["spec_sha256"] != nil || entry["approved_by"] != nil || at(entry, "not_approved", "since") == nil {
			t.Fatalf("ledger entry: %v", entry)
		}
		if seen := list(at(ledgerObj(t, b), "seen", "slices", "SLICE-001")); len(seen) != 1 || at(seen[0], "matches_approval") != false {
			t.Fatalf("seen: %v", seen)
		}
		status := ok(t, b, "status")
		row := list(status["slices"])[0]
		if at(row, "github", "not_approved", "why") != "edited" || at(row, "github", "changed_on_github") != true {
			t.Fatalf("status row: %v", row)
		}
		var first obj
		for _, a := range list(status["next_actions"]) {
			if at(a, "target") == "SLICE-001" && first == nil {
				first = a.(obj)
			}
		}
		// Never a bare "mark it ready": read it, knowing whose approval was for which text.
		if first["kind"] != "read_slice" {
			t.Fatalf("first action: %v", first)
		}
		contains(t, "reason", first["reason"].(string), "@ada-pm approved Invite a teammate (version 1), and its text on GitHub was changed after that")
		if ns := list(at(status, "saved", "not_saved")); len(ns) != 0 {
			t.Fatalf("nothing calls it changed since you marked it ready: %v", ns)
		}
		readyAs(t, b, "SLICE-001")
		if _, still := at(ledgerObj(t, b), "slices", "SLICE-001").(obj)["not_approved"]; still {
			t.Fatal("still recorded as not approved")
		}
	})
	t.Run("no approval", func(t *testing.T) {
		t.Parallel()
		gh, _, b := adaReady(t)
		n := sliceIssues(gh, "SLICE-001")[0].Number
		gh.Issue(n).Comments = nil
		ok(t, b, "slice", "take", itoa(n))
		if at(ledgerObj(t, b), "slices", "SLICE-001", "not_approved", "why") != "no_approval" {
			t.Fatalf("ledger: %v", at(ledgerObj(t, b), "slices", "SLICE-001"))
		}
		if seen := list(at(ledgerObj(t, b), "seen", "slices", "SLICE-001")); len(seen) != 1 || at(seen[0], "matches_approval") != false {
			t.Fatalf("seen: %v", seen)
		}
	})
	t.Run("taking theirs", func(t *testing.T) {
		t.Parallel()
		gh, a, b := adaReady(t)
		n := sliceIssues(gh, "SLICE-001")[0].Number
		ok(t, b, "slice", "take", itoa(n))
		ok(t, b, "slice", "reopen", "SLICE-001")
		rewrite(t, b, "SLICE-001", "\nBen's own change.\n") // changed here: a refresh keeps it, and taking theirs is his choice
		// Ada saves version 2, then someone edits its text on GitHub after her approval.
		gh.Login = "ada-pm"
		ok(t, a, "slice", "reopen", "SLICE-001")
		rewrite(t, a, "SLICE-001", "\nAda's v2.\n")
		readyAs(t, a, "SLICE-001")
		gh.Issue(n).Body = strings.ReplaceAll(gh.Issue(n).Body, "Ada's v2.", "Edited by hand.")
		gh.Login = "ben-pm"
		ok(t, b, "refresh")
		taken := ok(t, b, "reconcile", "SLICE-001", "--take", "theirs")
		contains(t, "note", taken["note"].(string), "it is taken as it is")
		contains(t, "spec", b.Read(specPath(t, b, "SLICE-001")), "Edited by hand.")
		contains(t, "kept yours", taken["kept_yours"].(string), ".factory/studio/replaced/")
	})
}

const (
	principleOne = "A published version MUST NOT be edited in place."
	principleTwo = "An invitation MUST name the person who sent it."
)

// TestPublishingOverANewerSetCarriesOn: P3 for the principles and the technical needs: the product manager's set is
// published over the newer one someone else published, saying so first.
func TestPublishingOverANewerSetCarriesOn(t *testing.T) {
	t.Parallel()
	t.Run("principles", func(t *testing.T) {
		t.Parallel()
		gh := hub()
		a, b := pmOn(t, gh), pmOn(t, gh)
		projectAndEpic(t, as(gh, "ada-pm", a))
		ok(t, a, "principle", "add", "--title", "Versions", "--statement", principleOne, "--reason", "Readers rely on it.")
		ok(t, a, "principle", "publish")
		projectAndEpic(t, as(gh, "ben-pm", b))
		ok(t, b, "refresh")
		ok(t, b, "principle", "add", "--title", "Senders", "--statement", principleTwo, "--reason", "Trust.")
		ok(t, b, "principle", "publish")
		ok(t, as(gh, "ada-pm", a), "principle", "set", "PP-01", "--reason", "Ada's reason.")
		result := ok(t, a, "principle", "publish")
		warnedFirst(t, result, "@ben-pm published version 2 of the principles on GitHub")
		if result["revision"] != 3.0 {
			t.Fatalf("revision: %v", result["revision"])
		}
	})
	t.Run("needs", func(t *testing.T) {
		t.Parallel()
		gh := hub()
		a, b := pmOn(t, gh), pmOn(t, gh)
		projectAndEpic(t, as(gh, "ada-pm", a))
		ok(t, a, "need", "add", "--kind", "people", "--statement", "Admins and members use it.", "--why", "Two kinds of people.")
		ok(t, a, "need", "publish")
		projectAndEpic(t, as(gh, "ben-pm", b))
		ok(t, b, "refresh")
		ok(t, b, "need", "set", "TN-01", "--why", "Ben's reason.")
		ok(t, b, "need", "publish")
		ok(t, as(gh, "ada-pm", a), "need", "set", "TN-01", "--why", "Ada's reason.")
		warnedFirst(t, ok(t, a, "need", "publish"), "@ben-pm published version 2 of the technical needs on GitHub")
	})
}

// TestARequestSomeoneElsePickedUpIsPickedUpAsWell: P6, with no second question.
func TestARequestSomeoneElsePickedUpIsPickedUpAsWell(t *testing.T) {
	t.Parallel()
	gh := hub()
	n := request(gh, "Let admins invite", "Admins wait a day.")
	a := pmOn(t, gh)
	projectAndEpic(t, a)
	ok(t, a, "refresh")
	ok(t, a, "request", "pick", itoa(n), "--epic", "EPIC-001", "--title", "Invite a teammate")
	warnedFirst(t, ok(t, a, "request", "pick", itoa(n), "--epic", "EPIC-001", "--title", "Second"), "@ada-pm has also picked this up.")
}

// sendsAway are the words that send the product manager to another person, stop an act for someone else's sake, or defer
// it to them (0.38.1: test_never_blocked_studio.BANNED).
var sendsAway = regexp.MustCompile(`(?i)\bask (?:the person|the product manager|someone|another|whoever|the other|them to|an engineer|the engineer)\b` +
	`|\btell the engineer\b|\bon their computer\b|\bis left to\b|\bthat conversation\b|\bcannot be opened\b|\bwould be refused\b` +
	`|\bwait for it\b|\bchoose (?:a version |yours or theirs |which )?(?:first|before)\b|\bbefore (?:you )?(?:mark(?:ing)? it ready|publishing|saving)\b` +
	`|\bgive (?:it|yours|your draft|your epic|that \w+) (?:a new|the next free) number(?:,| first| then| before)`)

// sendsAwayAllowed are the uses that are not one person's work held for another's, by file and a fragment of the text
// (0.38.1: test_never_blocked_studio.ALLOWED, for the files that became these).
var sendsAwayAllowed = []struct{ file, text, why string }{
	{"", "Ask the product manager about each: a slice, out of scope, or later", "the interviewer's own wording: the product manager is the person it serves"},
	{"", "Ask the product manager (prd confirm)", "the interviewer's own wording"},
	{"", "Ask the product manager which kind it is", "the interviewer's own wording"},
	{"", "ask the product manager open questions, one at a time", "the interviewer's own instruction"},
	{"", "Give your epic a new number", "export reads only and names the product manager's own renumber"},
	{"", "cannot wait for it; answer that row again here", "a dependency on a slice that came with the import waits for it to ship, not for a person"},
	{"", "would be refused as unsafe where it is brought in", "a safety check on the archive's own size"},
}

// TestNoSentenceSendsTheProductManagerToAnotherPerson reads every string literal of Product Studio's Go (tests left out)
// for words that send the product manager to another person; and the scan catches each kind of sentence it is for.
func TestNoSentenceSendsTheProductManagerToAnotherPerson(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"Ask the person who looks after the repository to check it.", "Wait for it to finish, or interrupt it.",
		"Publishing now would be refused.", "Give yours the next free number, then save it.", "tell the engineer before anything else",
		"Choose a version first.", "reopen it on their computer"} {
		if !sendsAway.MatchString(text) {
			t.Errorf("not caught: %q", text)
		}
	}
	var offending []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "testdata") ||
			strings.Contains(path, "studiotest") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, isLit := n.(*ast.BasicLit)
			if !isLit || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			s = strings.Join(strings.Fields(s), " ")
			if !sendsAway.MatchString(s) {
				return true
			}
			for _, a := range sendsAwayAllowed {
				if strings.Contains(s, a.text) {
					return true
				}
			}
			offending = append(offending, path+": "+s)
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offending) > 0 {
		t.Fatalf("sentences that send the product manager to someone else:\n%s", strings.Join(offending, "\n"))
	}
}
