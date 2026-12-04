package joined

import (
	"context"
	"encoding/json/jsontext"
	"slices"

	"mach/internal/cli"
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

// What each station needs from the others, joined to the real packages. A need that belongs to the Factory
// (skills/run/scripts in 0.38.1), which this program does not have yet, stays nil: the station refuses under
// work.NotJoined naming the Factory, or goes on without it as 0.38.1 did when the helper could not be loaded. Each is
// named where it is left nil.

// Tickets is the ticket station the program runs, with the audit station's rule for which files are contracts (the
// audit station imports issues, so issues cannot call it itself).
func Tickets() *issues.Station {
	s := issues.New()
	s.Needs.IsContract = audit.IsContract
	return s
}

// Build is the build station's needs: none today.
func Build() build.Needs { return build.Needs{} }

// Verify is the verify station's needs. ShippedSpecs is the Factory's current-behaviour view (0.38.1 shipped.read with
// current.read_specs) and is not joined: no neighbouring scenarios are chosen without it, as 0.38.1 did without its
// helper. System is the real machine.
func Verify() verify.Needs { return verify.Needs{} }

// Review is the review station's needs. SkillDir and Mach keep their defaults (the project install's paths) until
// the setup area writes them.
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
	}
}

// Merge is the merge station's needs, the ticket station's tracker reading the slice numbers on GitHub. AlreadyLanded
// (0.38.1 intake.already_landed) and SpecSHA256 (intake.text_sha of intake.without_header) belong to the Factory's
// intake and are not joined: a ticket from Product Studio is refused under not-joined before anything is merged, and
// the change record's facts say null for the spec's digest.
func Merge(tickets *issues.Station) merge.Needs {
	return merge.Needs{
		ParsePlan: build.ParsePlan,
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

// Observe is the observe station's needs and its evals' needs. Every need of the evals is the Factory's (the
// supervisor's executor, its tool policy and provenance: 0.38.1 executor.project_files with provenance.line,
// policy.default_tools, policy.execution_risk, policy.missing_flags, evals.seed through the intent station, and one
// supervised execution) and is not joined: those commands refuse under not-joined.
func Observe(tickets *issues.Station) (observe.Needs, evals.Needs) {
	return observe.Needs{Tracker: tickets.OpenCall}, evals.Needs{}
}
