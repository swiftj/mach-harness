package merge

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/station/merge/record"
	"mach/internal/store"
	"mach/internal/work"
)

// The fields of cell.json this station writes, kept in work.Cell's Rest and written only here.
type (
	// MainConflict is "main_conflict": a conflict with main the merge found, for the builder to resolve (the build
	// station's resolve-main reads it).
	MainConflict struct {
		During       string   `json:"during"` // "revalidate", "renumber" or "meeting"
		Main         string   `json:"main"`
		MainCommit   string   `json:"main_commit"`
		MergeWith    string   `json:"merge_with"`
		BranchCommit string   `json:"branch_commit"`
		Behind       *int     `json:"behind"`
		Files        []string `json:"files"`
		Folder       string   `json:"folder"`
		Findings     *string  `json:"findings"`
		At           string   `json:"at"`
	}

	// Retry is "merge_retry": the merge stopped for a person after tests outside the ticket failed twice.
	Retry struct {
		Head         string     `json:"head"`
		BranchCommit string     `json:"branch_commit"`
		Approved     string     `json:"approved"`
		Onto         string     `json:"onto"`
		Tests        []string   `json:"tests"`
		Command      string     `json:"command"`
		ExitCode     int        `json:"exit_code"`
		At           string     `json:"at"`
		OutputTail   string     `json:"output_tail"`
		Stops        int        `json:"stops"`
		Findings     string     `json:"findings"`
		Rest         store.Rest `json:"-"`
	}

	// Revalidated is "revalidated": the branch brought up to date with main and tested again.
	Revalidated struct {
		Head           string     `json:"head"`
		Onto           string     `json:"onto"`
		At             string     `json:"at"`
		Tests          string     `json:"tests"`
		SuspectedFlaky *Flaky     `json:"suspected_flaky,omitzero"`
		Rest           store.Rest `json:"-"`
	}

	// Flaky is tests that failed once with main merged in, outside the ticket's files, and passed on a second run.
	Flaky struct {
		Tests                []string `json:"tests"`
		FirstExitCode        int      `json:"first_exit_code"`
		At                   string   `json:"at"`
		Said                 string   `json:"said"`
		AlsoSuspectedByBuild []string `json:"also_suspected_by_build,omitzero"`
	}

	// Merged is "merged": how the ticket landed.
	Merged struct {
		Commit        *string    `json:"commit"`
		At            string     `json:"at"`
		Method        string     `json:"method"`
		LandedCommit  string     `json:"landed_commit"`
		AlreadyOnMain string     `json:"already_on_main,omitzero"`
		ByPerson      bool       `json:"by_person,omitzero"`
		Rest          store.Rest `json:"-"`
	}
)

// builderResolves is what happens to a conflict with main the merge finds, said the same way wherever it is found.
const builderResolves = "The approval no longer holds. The builder resolves the conflict next (mach build resolve-main), keeping both sides' changes " +
	"and running the tests, which uses no round; then the ticket is verified and reviewed again against main as it now is."

// Void is what voiding an approval records in review/decision.json and in the approving round's own decision.json.
type Void struct {
	Reason         string   `json:"reason"`
	VoidedAt       string   `json:"voided_at"`
	ApprovedCommit *string  `json:"approved_commit"`
	BranchCommit   string   `json:"branch_commit"`
	By             string   `json:"by"`
	FindingsPath   string   `json:"findings_path,omitzero"`
	LandedFiles    []string `json:"landed_files,omitzero"`
	LandedSlices   []string `json:"landed_slices,omitzero"`
	MainCommit     string   `json:"main_commit,omitzero"`
	ADRAcceptance  []string `json:"adr_acceptance,omitzero"`
}

// VoidApproval sends a reviewed ticket back to be verified and reviewed again because its branch changed after the
// approval (0.38.1 merge.py void_approval). It is the need work.Needs.VoidApproval: an ADR a person accepted on the
// ticket's branch after review is such a change, and accepted names them. No judging round is used: a verification
// that passes goes on to a repeat review round; only a failed one starts a revision.
func VoidApproval(ctx context.Context, project, ticket, reason string, accepted []string) error {
	env := work.Env{Now: time.Now, Getenv: os.Getenv}
	if c, ok := ctx.(*cli.Call); ok {
		env = work.EnvOf(c)
	}
	t, err := work.FindIn(project, ticket, env)
	if err != nil {
		return err
	}
	return voidApproval(ctx, t, Void{Reason: reason, ADRAcceptance: accepted}, nil)
}

// voidApproval voids the approval: cell.json goes back to built with review VOID, the build report's head moves to
// the branch's commit (what is verified next), review/decision.json says VOID and why, and the approving round's own
// decision.json keeps who approved, marked voided. more changes cell.json in the same write.
func voidApproval(ctx context.Context, t *work.Ticket, void Void, more func(*work.Cell) error) error {
	head := work.HeadOf(ctx, t.Path("repo"))
	if err := patch(t.Path("build-report.json"), func(r *rest) error { return r.set("head", head) }); err != nil {
		return fmt.Errorf("recording the commit to verify next: %w", err)
	}
	void.VoidedAt, void.BranchCommit, void.By = store.Stamp(t.Env.Now()), head, "merge station"
	if void.Reason == "" {
		void.Reason = "The branch changed after it was approved."
	}
	latest := t.Path("review", "decision.json")
	if exists(latest) {
		decision := record.Load(latest)
		if s, ok := decision.Get("head").Str(); ok {
			void.ApprovedCommit = &s
		}
		if err := patch(latest, func(r *rest) error {
			_ = r.set("outcome", "VOID")
			_ = r.set("void_reason", void.Reason)
			return r.set("void", void)
		}); err != nil {
			return fmt.Errorf("voiding the approval: %w", err)
		}
		folder := t.Path("review", "round-"+decision.Get("round").Text())
		if findings := decision.Get("findings").S(); filepath.Base(findings) == "findings.md" &&
			strings.HasPrefix(filepath.Dir(findings), t.Path("review")+string(filepath.Separator)) {
			folder = filepath.Dir(findings)
		}
		kept := filepath.Join(folder, "decision.json")
		if round := record.Load(kept); round.Obj() && void.ApprovedCommit != nil && round.Get("head").S() == *void.ApprovedCommit {
			if err := patch(kept, func(r *rest) error {
				_ = r.set("void", void)
				_ = r.set("outcome_before_void", round.Get("outcome").Any())
				return r.set("outcome", "VOID")
			}); err != nil {
				return fmt.Errorf("marking the approving round voided: %w", err)
			}
		}
	}
	_, err := t.Update(func(c *work.Cell) error {
		c.Stage = work.Built
		_ = c.SetExtra("review", "VOID")
		_ = c.SetExtra("verification", jsontext.Value("null"))
		_ = c.SetExtra("merge_retry", nil)
		if more != nil {
			return more(c)
		}
		return nil
	})
	return err
}

// conflictWith records a conflict with main for the builder to resolve, voiding the approval.
func (j *job) conflictWith(during, main, mainCommit, with, before, reason string, files []string) error {
	err := voidApproval(j.c, j.t, Void{Reason: reason}, func(c *work.Cell) error {
		return c.SetExtra("main_conflict", MainConflict{During: during, Main: main, MainCommit: mainCommit, MergeWith: with, BranchCommit: before,
			Files: nonNil(first(files, 50)), Folder: j.work, At: j.now()})
	})
	if err != nil {
		return err
	}
	return j.refresh()
}

// sendBack hands the branch to the build station as findings for a revision: the review decision says REJECTED by
// the merge station, and the ticket is back at built.
func (j *job) sendBack(title, detail string) (string, error) {
	path := j.t.Path("review", "merge-findings.md")
	if err := writeText(path, fmt.Sprintf("# Merge findings for %s\n\n1. **%s** %s\n", j.t.ID, title, detail)); err != nil {
		return "", err
	}
	head := j.head()
	if err := patch(j.t.Path("build-report.json"), func(r *rest) error { return r.set("head", head) }); err != nil {
		return "", err
	}
	if err := patch(j.t.Path("review", "decision.json"), func(r *rest) error {
		_ = r.set("outcome", "REJECTED")
		_ = r.set("head", head)
		_ = r.set("findings", path)
		return r.set("rejected_by", "merge station")
	}); err != nil {
		return "", err
	}
	return path, j.update(func(c *work.Cell) error {
		c.Stage = work.Built
		_ = c.SetExtra("review", "REJECTED")
		return c.SetExtra("merge_retry", nil)
	})
}

// retryPending is the merge's stop for a person after a second failure outside the ticket, while it still stands:
// the branch is where the merge left it, and the approval is the same.
func (j *job) retryPending() *Retry {
	var r Retry
	if !j.extra("merge_retry", &r) || r.Head != j.head() || r.Approved != j.approved() {
		return nil
	}
	return &r
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func first[T any](items []T, n int) []T {
	if len(items) > n {
		return items[:n]
	}
	return items
}
