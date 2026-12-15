package merge

import (
	"fmt"
	"strings"
	"testing"

	"mach/internal/changesize"
)

// prCreateBody is the --body gh was given when the pull request was opened.
func prCreateBody(t *testing.T, gh string) string {
	t.Helper()
	calls := strings.Join(ghCalls(gh), "\n")
	start := strings.Index(calls, "pr create")
	if start < 0 {
		t.Fatal("no pull request was opened")
	}
	body := calls[start:]
	body = body[strings.Index(body, "--body ")+len("--body "):]
	return body[:strings.Index(body, "Opened by the MACH merge station.")]
}

// The pull request opens with a reviewer's guide: the size of the product code, its files in the order of the plan's
// tasks, where the tests are, and what needs no reading, before the verification and review summary.
func TestThePullRequestSaysHowToReviewIt(t *testing.T) {
	f, _, gh := prFixture(t)
	done := f.result("run", id)
	if done.Status != "MERGED" || done.Size == nil {
		t.Fatalf("%+v", done)
	}
	body := prCreateBody(t, gh)
	guide, verification := strings.Index(body, "## How to review this"), strings.Index(body, "## Verification")
	if guide < 0 || verification < guide {
		t.Fatalf("the guide is not before the verification summary:\n%s", body)
	}
	for _, want := range []string{
		"6 lines of product code in 1 file. The other ",
		"### Read in this order",
		"**T02: Invitation service, `app/invite.py` (FR-01, FR-02)**\n- `app/invite.py` (6 added)",
		"### Tests\n14 lines in 2 files, in `tests/` (14 lines). MACH's verifier ran them, and the review panel checked each requirement's test, so a person may sample them.",
		"### No need to read\n- This slice's spec and MACH's records (",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the pull request's body lacks %q:\n%s", want, body)
		}
	}
	for _, bad := range []string{"—", "–", "<"} {
		if strings.Contains(body[guide:verification], bad) {
			t.Errorf("the guide holds %q", bad)
		}
	}
	// The change record is in what the pull request shows, so the answer counts it with MACH's records.
	if done.Size.Records.Files != 2 {
		t.Errorf("records = %+v, want the spec and the change record", done.Size.Records)
	}
}

// The guide lists at most 60 files in all, then says how many more there are.
func TestTheGuideListsAtMostSixtyFiles(t *testing.T) {
	t.Parallel()
	var files []changesize.File
	for i := range 75 {
		files = append(files, changesize.File{Path: fmt.Sprintf("src/f%02d.go", i), Added: 1000 + i})
	}
	b := &budget{left: guideFileLines}
	first := b.list(files[:50], 0)
	second := b.list(files[50:], 3)
	if len(first) != 50 || len(second) != 11 || b.left != 0 {
		t.Fatalf("listed %d and %d lines", len(first), len(second))
	}
	if got := second[len(second)-1]; got != "- and 18 more files" {
		t.Errorf("last line %q", got)
	}
	if first[0] != "- `src/f00.go` (1,000 added)" {
		t.Errorf("a file line is %q", first[0])
	}
}
