package joined

import (
	"context"
	"encoding/json/jsontext"
	"slices"

	"mach/internal/cli"
	"mach/internal/factory/intake/baseline"
	"mach/internal/factory/intake/current"
	"mach/internal/factory/intake/specs"
	"mach/internal/issues"
	"mach/internal/station/audit"
	"mach/internal/station/build"
	"mach/internal/station/merge"
	"mach/internal/station/merge/record"
	"mach/internal/station/observe"
	"mach/internal/station/observe/evals"
	"mach/internal/station/review"
	"mach/internal/station/verify"
	"mach/internal/store"
	"mach/internal/work"
)

// What each station needs from the others, joined to the real packages, the Factory's among them (its intake's
// current-behaviour view and landed-slice check, its baseline's migration folders).

// Tickets is the ticket station the program runs, with the audit station's rule for which files are contracts (the
// audit station imports issues, so issues cannot call it itself) and the Factory baseline's migration folders.
func Tickets() *issues.Station {
	s := issues.New()
	s.Needs.IsContract = audit.IsContract
	s.Needs.MigrationDirs = baseline.MigrationDirs
	return s
}

// Build is the build station's needs: none today.
func Build() build.Needs { return build.Needs{} }

// Verify is the verify station's needs: the Factory's current-behaviour view at the integration branch (0.38.1
// shipped.read with current.read_specs), from which neighbouring scenarios are chosen. System is the real machine.
func Verify() verify.Needs { return verify.Needs{ShippedSpecs: current.ForVerify} }

// Review is the review station's needs: the observe station's eval packet, the merge station's change record, and
// its reading of people's reviews on a pull request.
func Review() review.Needs {
	return review.Needs{
		Evals: func(_ context.Context, project, ticket, head string) jsontext.Value {
			data, err := store.Marshal(evals.PacketEntry(project, ticket, head))
			if err != nil {
				return nil // the review station says "not evaluated"
			}
			return jsontext.Value(data)
		},
		ChangeRecordHolds: func(ctx context.Context, workDir string, raw jsontext.Value, head string, bases []string) bool {
			if len(raw) == 0 {
				return false
			}
			var e record.Entry
			if store.Unmarshal(raw, &e) != nil {
				return false
			}
			return record.Holds(ctx, workDir, &e, head, bases...)
		},
		PullRequestReviews: func(c *cli.Call, ticket, address string) (*review.OutsideReview, error) {
			read, err := merge.ReadReviews(c, ticket, address)
			if err != nil {
				return nil, err
			}
			out := &review.OutsideReview{PullRequest: read.PullRequest, Decision: read.Decision}
			for _, r := range read.Reviews {
				out.Reviews = append(out.Reviews, review.OutsideVerdict{By: r.By, State: r.State, Body: r.Body, At: r.At})
			}
			for _, k := range read.Comments {
				out.Comments = append(out.Comments, review.OutsideComment{By: k.By, Path: k.Path, Line: k.Line, Body: k.Body})
			}
			return out, nil
		},
	}
}

// Merge is the merge station's needs: the ticket station's tracker reading the slice numbers on GitHub, and the
// Factory intake's check that a slice revision already landed (0.38.1 intake.already_landed) and its digest of a spec
// (intake.text_sha of intake.without_header), which the change record's facts carry.
func Merge(tickets *issues.Station) merge.Needs {
	return merge.Needs{
		ParsePlan: build.ParsePlan,
		AlreadyLanded: func(ctx context.Context, project, sliceID, specSHA256 string, refs []string) (*merge.Landed, error) {
			landed, err := specs.AlreadyLanded(ctx, project, sliceID, specSHA256, refs)
			if landed == nil || err != nil {
				return nil, err
			}
			return (*merge.Landed)(landed), nil
		},
		SpecSHA256: specs.SpecSHA256,
		SharedSliceIDs: func(c *cli.Call) ([]int, error) {
			used, _ := work.SharedSliceIDs(c, tickets.OpenCall) // 0.38.1 renumber reads the numbers and leaves the notes
			out := make([]int, 0, len(used))
			for n := range used {
				out = append(out, n)
			}
			slices.Sort(out)
			return out, nil
		},
	}
}

// Observe is the observe station's needs and its evals' needs. The evals' needs are the Factory's: the supervisor's
// executor, its tool policy and provenance (0.38.1 executor.project_files with provenance.line, policy.default_tools,
// policy.execution_risk, policy.missing_flags, one supervised execution), and evals.seed through the ticket and intent
// stations (factory_line_evals.go).
func Observe(tickets *issues.Station) (observe.Needs, evals.Needs) {
	return observe.Needs{Tracker: tickets.OpenCall}, evalsNeeds(tickets)
}
