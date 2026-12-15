package merge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/proc"
	"mach/internal/station/merge/record"
)

// ---- people's reviews on the pull request, and a ticket that lands a second time (0.51.0) ----

// reviewGh is a stand-in for gh that answers pull request reviews: it opens pull requests 12, 13 and so on, merges
// each unless blocked, answers a view asking for reviews with the file "reviews" (none when it is missing), and a
// read of line comments with the file "comments".
func (f *fx) reviewGh() string {
	dir := f.t.TempDir()
	f.Program("gh", `d=`+proc.Quote(dir)+`; printf '%s\n' "$*" >> "$d/calls"
case "$1 $2" in
"pr create") n=$(cat "$d/prs" 2>/dev/null || echo 11); n=$((n+1)); echo $n > "$d/prs"; echo "https://github.com/acme/app/pull/$n" ;;
"pr merge") if [ -f "$d/block" ]; then echo "Pull request is not mergeable" >&2; exit 1; fi; touch "$d/merged-$(basename "$3")" ;;
"pr view") case "$*" in
  *reviews*) if [ -f "$d/reviewfail" ]; then echo "HTTP 502: Bad Gateway" >&2; exit 1; fi
    if [ -f "$d/reviews" ]; then cat "$d/reviews"; else echo '{"reviews":[],"url":"'"$3"'","state":"OPEN"}'; fi ;;
  *) if [ -f "$d/merged-$(basename "$3")" ]; then echo '{"state":"MERGED","mergeCommit":{"oid":"ffffffffffffffffffffffffffffffffffffffff"}}'; else echo '{"state":"OPEN","mergeCommit":null}'; fi ;;
  esac ;;
"api --paginate") cat "$d/comments" ;;
*) cat > /dev/null; echo '{}' ;;
esac
`)
	return dir
}

type ghReviewIn struct {
	login, state, body, at string
}

func writeReviews(t *testing.T, dir, url string, reviews ...ghReviewIn) {
	t.Helper()
	var list []map[string]any
	for _, r := range reviews {
		list = append(list, map[string]any{"author": map[string]any{"login": r.login}, "state": r.state, "body": r.body, "submittedAt": r.at})
	}
	data, _ := json.Marshal(map[string]any{"url": url, "state": "OPEN", "reviews": list})
	if err := os.WriteFile(filepath.Join(dir, "reviews"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func reviewPRFixture(t *testing.T, settings string) (*fx, string) {
	f := fixture(t, "approved")
	f.origin()
	f.config(settings)
	return f, f.reviewGh()
}

const pr12 = "https://github.com/acme/app/pull/12"

// After a person asks for changes, merge.mode auto, the Factory's merge opens the pull request and merges nothing.
func TestAPersonsChangesRequestedStopsTheMerge(t *testing.T) {
	f, gh := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr"}}`)
	writeReviews(t, gh, pr12, ghReviewIn{"alice", "CHANGES_REQUESTED", "Please handle the empty address.", "2026-12-05T10:00:00Z"},
		ghReviewIn{"bob", "APPROVED", "", "2026-12-05T10:01:00Z"})
	done := f.result("run", id)
	if done.Status != "CHANGES_REQUESTED" || done.PullRequest != pr12 || !slices.Equal(done.RequestedBy, []string{"alice"}) {
		t.Fatalf("%+v", done)
	}
	want := "alice asked for changes on the pull request, so nothing was merged. A person sends it back with the review, or merges it anyway: /mach decide LOCAL-001."
	if done.Reason != want {
		t.Fatalf("%q", done.Reason)
	}
	cell := f.cell()
	review, _ := cell["pull_request_review"].(map[string]any)
	if cell["stage"] != "pr-open" || cell["merged"] != nil || review == nil || review["decision"] != "CHANGES_REQUESTED" || review["pull_request"] != pr12 ||
		review["head"] != f.head() || review["by"].([]any)[0] != "alice" {
		t.Fatalf("%v", cell)
	}
	if strings.Contains(strings.Join(ghCalls(gh), "\n"), "pr merge") {
		t.Fatal("merged over a person's changes requested")
	}
	// A person's merge without --despite-review stops too; --despite-review alone is refused.
	if again := f.result("run", id, "--by-person"); again.Status != "CHANGES_REQUESTED" {
		t.Fatalf("%+v", again)
	}
	if msg := f.refused("merge-refused", "run", id, "--despite-review"); !strings.Contains(msg, "--despite-review is a person's decision: run it with --by-person") {
		t.Fatal(msg)
	}
	anyway := f.result("run", id, "--by-person", "--despite-review")
	merged, _ := f.cell()["merged"].(map[string]any)
	if anyway.Status != "MERGED" || merged == nil || merged["despite_review"].([]any)[0] != "alice" || f.cell()["pull_request_review"] != nil {
		t.Fatalf("%+v %v", anyway, f.cell())
	}
}

// When the reviews no longer ask for changes, the next run merges and the review's record is cleared; a later
// approval by the same person counts, a comment does not, and bots and MACH's own findings review are not people.
func TestReviewsThatNoLongerAskForChangesLetTheMergeThrough(t *testing.T) {
	f, gh := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr"}}`)
	writeReviews(t, gh, pr12, ghReviewIn{"alice", "CHANGES_REQUESTED", "No.", "2026-12-05T10:00:00Z"})
	if f.result("run", id).Status != "CHANGES_REQUESTED" {
		t.Fatal("not stopped")
	}
	writeReviews(t, gh, pr12, ghReviewIn{"alice", "CHANGES_REQUESTED", "No.", "2026-12-05T10:00:00Z"},
		ghReviewIn{"mach-account", "COMMENTED", findingsMark + " `abc` in round 2.", "2026-12-05T10:00:30Z"},
		ghReviewIn{"mach-account", "CHANGES_REQUESTED", "", "2026-12-05T10:00:40Z"},
		ghReviewIn{"dependabot[bot]", "CHANGES_REQUESTED", "", "2026-12-05T10:00:50Z"},
		ghReviewIn{"alice", "APPROVED", "Good now.", "2026-12-05T11:00:00Z"},
		ghReviewIn{"alice", "COMMENTED", "One more thought.", "2026-12-05T12:00:00Z"})
	done := f.result("run", id)
	if done.Status != "MERGED" || f.cell()["pull_request_review"] != nil {
		t.Fatalf("%+v %v", done, f.cell()["pull_request_review"])
	}
}

// A failure to read the reviews never stops a merge: the note says so.
func TestReviewsThatCannotBeReadDoNotStopTheMerge(t *testing.T) {
	f, gh := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr"}}`)
	os.WriteFile(filepath.Join(gh, "reviewfail"), nil, 0o644)
	done := f.result("run", id)
	if done.Status != "MERGED" || !strings.Contains(done.Note, "MACH could not read the reviews on the pull request (HTTP 502: Bad Gateway), so it merged without them.") {
		t.Fatalf("%+v", done)
	}
}

// merge.pr.wait_for_review: the Factory merges only once a person approved on GitHub; a person's merge does not wait.
func TestWaitForReviewWaitsForAPersonsApproval(t *testing.T) {
	f, gh := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr", "pr": {"wait_for_review": true}}}`)
	if !strings.Contains(strings.Join(f.plan().Would, " "), "once a person approved it on GitHub") {
		t.Fatal(f.plan().Would)
	}
	waiting := f.result("run", id)
	if waiting.Status != "PR_OPEN" || !strings.Contains(waiting.Note, "waits for a person's approving review on it before the Factory merges it") {
		t.Fatalf("%+v", waiting)
	}
	writeReviews(t, gh, pr12, ghReviewIn{"carol", "APPROVED", "", "2026-12-05T10:00:00Z"})
	if done := f.result("run", id); done.Status != "MERGED" {
		t.Fatalf("%+v", done)
	}

	g, _ := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr", "pr": {"wait_for_review": true}}}`)
	if done := g.result("run", id, "--by-person"); done.Status != "MERGED" {
		t.Fatalf("%+v", done)
	}
}

// mach merge reviews answers people's reviews and line comments as data, outsiders' text made safe, and changes nothing.
func TestTheReviewsCommandReadsAPullRequestsReviews(t *testing.T) {
	f, gh := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr"}}`)
	f.Mach("merge", "reviews", id).Refused("no-pull-request")
	writeReviews(t, gh, pr12, ghReviewIn{"alice", "CHANGES_REQUESTED", "Hi @octocat, see #3; token ghp_" + strings.Repeat("a", 36), "2026-12-05T10:00:00Z"},
		ghReviewIn{"renovate[bot]", "APPROVED", "", "2026-12-05T10:00:10Z"})
	comments := `[{"user":{"login":"alice","type":"User"},"path":"app/invite.py","line":3,"body":"Empty address?"}]` +
		`[{"user":{"login":"ci","type":"Bot"},"path":"app/invite.py","line":4,"body":"lint"},{"user":{"login":"bob","type":"User"},"path":"../x","original_line":7,"body":"Old line"}]`
	os.WriteFile(filepath.Join(gh, "comments"), []byte(comments), 0o644)
	before, _ := os.ReadFile(f.cellDir("cell.json"))
	var r Reviews
	f.Mach("merge", "reviews", id, "--pr", pr12).OK().Into(&r)
	if r.PullRequest != pr12 || r.Decision != "CHANGES_REQUESTED" || len(r.Reviews) != 1 || r.Reviews[0].By != "alice" || len(r.Comments) != 2 {
		t.Fatalf("%+v", r)
	}
	body := r.Reviews[0].Body
	if strings.Contains(body, "@octocat") || strings.Contains(body, "#3") || strings.Contains(body, strings.Repeat("a", 36)) {
		t.Fatalf("outsiders' text not made safe: %q", body)
	}
	if c := r.Comments[1]; c.By != "bob" || c.Path != "" || c.Line != 7 {
		t.Fatalf("%+v", c)
	}
	if after, _ := os.ReadFile(f.cellDir("cell.json")); string(after) != string(before) {
		t.Fatal("reading the reviews changed the ticket")
	}
	if !strings.Contains(strings.Join(ghCalls(gh), "\n"), "api --paginate repos/acme/app/pulls/12/comments") {
		t.Fatal(ghCalls(gh))
	}
	if ran := f.Mach("merge", "reviews", id, "--pr", "--repo=evil/x"); ran.Code != 2 {
		t.Fatalf("an address that is not one was taken: %d %s", ran.Code, ran.Stdout)
	}
	// A merged ticket a person sent back: its earlier landing's pull request is the default.
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["stage"] = "built"
		m["landed_before"] = []any{map[string]any{"pull_request": pr12, "head": f.head(), "sent_back_by": "alice", "sent_back_at": "2026-12-05T12:00:00+00:00"}}
	})
	var again Reviews
	f.Mach("merge", "reviews", id).OK().Into(&again)
	if again.PullRequest != pr12 || again.Decision != "CHANGES_REQUESTED" {
		t.Fatalf("%+v", again)
	}
}

// sendBack does what the review station does when a person sends a merged ticket back, then the builder's fix and its
// approval: the earlier landing moves into landed_before, and the fix is approved at its own commit.
func (f *fx) sendBack(by, reviewFrom string) {
	f.t.Helper()
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		merged := m["merged"].(map[string]any)
		m["landed_before"] = []any{map[string]any{"merged": merged, "pull_request": m["pull_request"], "change_record": m["change_record"],
			"head": merged["landed_commit"], "sent_back_by": by, "sent_back_at": "2026-12-04T13:27:27.5+00:00", "review_from": reviewFrom}}
		for _, k := range []string{"merged", "pull_request", "pull_request_findings", "change_record"} {
			delete(m, k)
		}
		m["stage"] = "approved"
	})
	f.commitWork("app/fix.py", "FIXED = True\n")
	head := f.head()
	f.edit(f.cellDir("review", "decision.json"), func(m map[string]any) { m["head"] = head })
}

// A second landing through a pull request opens a new one that says it follows the earlier one, and the fix has a
// change record of its own that names the earlier record, with the rounds since the send-back.
func TestASentBackTicketLandsAgainThroughANewPullRequest(t *testing.T) {
	f, gh := reviewPRFixture(t, `{"merge": {"mode": "auto", "method": "pr"}}`)
	if first := f.result("run", id); first.Status != "MERGED" || first.PullRequest != pr12 {
		t.Fatalf("%+v", first)
	}
	f.sendBack("alice", pr12)
	if p := f.plan(); !p.Allowed || len(p.LandedBefore) != 1 || !strings.Contains(strings.Join(p.Would, " "), "follows the earlier one") {
		t.Fatalf("%+v", p)
	}
	second := f.result("run", id)
	if second.Status != "MERGED" || second.PullRequest != "https://github.com/acme/app/pull/13" || second.ChangeRecord.Path != "docs/changes/LOCAL-001-2.md" {
		t.Fatalf("%+v", second)
	}
	calls := strings.Join(ghCalls(gh), "\n")
	for _, want := range []string{"(follows pull request 12 after alice's review)", "## Follows an earlier landing",
		"This ticket landed before, through " + pr12 + ". alice sent it back", "pr merge https://github.com/acme/app/pull/13"} {
		if !strings.Contains(calls, want) {
			t.Errorf("gh was not given %q", want)
		}
	}
	if merged := f.cell()["merged"].(map[string]any); merged["landed_commit"] != f.head() {
		t.Fatal(merged)
	}
	first, _ := os.ReadFile(f.work("docs", "changes", "LOCAL-001.md"))
	text, _ := os.ReadFile(f.work("docs", "changes", "LOCAL-001-2.md"))
	if strings.Contains(string(first), "Follows an earlier landing") {
		t.Fatal("the landed record was edited")
	}
	for _, want := range []string{"## Follows an earlier landing", "alice sent it back to its builder at 2026-12-04T13:27:27.5+00:00",
		"the review on the pull request https://github.com/acme/app/pull/", "Review round 1, before a person sent this ticket back, is in the earlier change record, docs/changes/LOCAL-001.md.",
		"### Round 2", "1 earlier verification run, before a person sent this ticket back, is in the earlier change record"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the record lacks %q", want)
		}
	}
	if strings.Contains(string(text), "### Round 1:") {
		t.Error("a round before the send-back is in the fix's record")
	}
	facts := record.ReadFacts(string(text))
	if facts == nil || facts["follows"] != "docs/changes/LOCAL-001.md" {
		t.Fatalf("%v", facts)
	}
	if record.ReadFacts(string(first))["follows"] != nil {
		t.Fatal("a first record follows nothing")
	}
}

// A second landing with the local method is a second merge commit, and main holding this ticket's slice (because this
// ticket landed it) is not taken for another copy.
func TestASentBackTicketLandsAgainAsASecondMergeCommit(t *testing.T) {
	f := fixture(t, "approved")
	sha := strings.Repeat("a", 64)
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "spec_sha256": sha, "digest": nil}
	})
	if first := f.result("run", id); first.Status != "MERGED" {
		t.Fatalf("%+v", first)
	}
	landedAt := strings.TrimSpace(f.Git("rev-parse", "main"))
	f.sendBack("dana", "")
	f.stand.landed = &Landed{Ref: "refs/heads/main", Path: "specs/slices/SLICE-001-invite-teammate.md", Commit: landedAt}
	if p := f.plan(); !p.Allowed {
		t.Fatalf("%+v", p.Refusals)
	}
	second := f.result("run", id)
	if second.Status != "MERGED" || second.ChangeRecord.Path != "docs/changes/LOCAL-001-2.md" {
		t.Fatalf("%+v", second)
	}
	if log := f.mainLog(); !strings.HasPrefix(log[0], "Merge LOCAL-001 again: Invite a teammate by email, a fix after dana's review") {
		t.Fatal(log)
	}
	// The fix is measured from the earlier landing: its one file, not the whole ticket again.
	if second.Size == nil || second.Size.Files != 1 || second.Size.Product.Files != 1 || second.Size.Product.Added != 1 {
		t.Fatalf("the second landing's size is %+v, want the fix alone", second.Size)
	}
	if text, _ := os.ReadFile(f.work("docs", "changes", "LOCAL-001-2.md")); !strings.Contains(string(text), "from the earlier landing, so only the fix") ||
		!strings.Contains(string(text), "- Product code: 1 line in 1 file (1 added, 0 deleted)") {
		t.Errorf("the second record's Size section does not count the fix alone:\n%s", text)
	}
	if _, err := os.Stat(f.Path("docs", "changes", "LOCAL-001.md")); err != nil {
		t.Fatal("the first record is gone from main")
	}
}

// An earlier landing a person squashed on the platform is this ticket's own work on main, not work that landed on top
// of the fix's ground since approval.
func TestASquashedEarlierLandingIsNotTakenForWorkThatLandedSince(t *testing.T) {
	f := fixture(t, "approved")
	fork := strings.TrimSpace(f.Git("rev-parse", "main"))
	if first := f.result("run", id); first.Status != "MERGED" {
		t.Fatalf("%+v", first)
	}
	f.Git("reset", "-q", "--hard", fork)
	f.Git("merge", "-q", "--squash", "feature/LOCAL-001")
	f.Git("commit", "-q", "-m", "LOCAL-001, squashed")
	squash := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["merged"].(map[string]any)["commit"] = squash })
	f.sendBack("erin", "")
	if second := f.result("run", id); second.Status != "MERGED" {
		t.Fatalf("%+v", second)
	}
	for _, g := range f.gates("merge.landed_overlap") {
		if g["outcome"] != "pass" {
			t.Fatal(g)
		}
	}
}
