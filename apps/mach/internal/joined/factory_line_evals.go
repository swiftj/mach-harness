package joined

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/factory/supervise"
	"mach/internal/issues"
	"mach/internal/station/observe/evals"
	"mach/internal/store"
)

// The observe station's evals run through the supervisor's executor and policy (supervise.Eval*), and seed each
// replay through the ticket and intent stations, as 0.38.1 evals.py did through their scripts.

// evalsNeeds is the evals' needs, joined to the supervisor and to the ticket station tickets and the intent station.
func evalsNeeds(tickets *issues.Station) evals.Needs {
	return evals.Needs{
		Line:          supervise.EvalLine,
		DefaultTools:  supervise.EvalDefaultTools,
		ExecutionRisk: supervise.EvalExecutionRisk,
		MissingFlags:  supervise.EvalMissingFlags,
		Execute:       supervise.EvalExecute,
		Seed: func(ctx context.Context, clone string, c *evals.Case, caseDir string) (string, string) {
			return evalSeed(tickets, ctx, clone, c, caseDir)
		},
	}
}

var (
	evalTicketRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	evalSliceNameRE = regexp.MustCompile(`^SLICE-[0-9]{3,}[A-Za-z0-9_.-]*\.md$`)
)

// evalTitleLimit is the longest title a replay's ticket is filed with (0.38.1 evals.py TITLE_LIMIT).
const evalTitleLimit = 200

// evalSeed is the replay's ticket in the clone: filed in the local queue labelled eval-replay, its holdout check copied
// to .factory/holdouts/<ticket>/escaped-defect.md, opened headless and finalized with the case's spec and intent by the
// intent station. problem says why it could not be made ready for planning; a gate that refuses the spec today is an
// outcome. 0.38.1: evals.py Evals.seed.
func evalSeed(tickets *issues.Station, ctx context.Context, clone string, c *evals.Case, caseDir string) (string, string) {
	call := callAt(ctx, clone)
	call.Dir = clone
	title := strings.Join(strings.Fields("Eval replay of "+c.CaseID+": "+c.Title), " ")
	if r := []rune(title); len(r) > evalTitleLimit {
		title = string(r[:evalTitleLimit])
	}
	tracker, err := tickets.Open(call, clone, call.Env, call.Now, "local")
	if err != nil {
		return "", "the ticket station could not file the replay's ticket: " + err.Error()
	}
	made, err := tracker.Create(title, "Replayed by MACH eval.", []string{"eval-replay"}, "")
	if err != nil {
		return "", "the ticket station could not file the replay's ticket: " + err.Error()
	}
	ticket := made.TicketID
	if !evalTicketRE.MatchString(ticket) {
		return "", "the ticket station returned an unusable ticket ID"
	}
	if c.Holdout != nil {
		if data, err := os.ReadFile(filepath.Join(caseDir, *c.Holdout)); err == nil {
			if err := store.WriteFile(filepath.Join(store.In(clone).Factory(), "holdouts", ticket, "escaped-defect.md"), data, 0o644); err != nil {
				return ticket, "the replay's holdout check could not be copied: " + err.Error()
			}
		}
	}
	out, err := runIntent(tickets, call, "open", ticket, "--title", title, "--headless")
	var described struct {
		Workdir    string `json:"workdir"`
		IntentPath string `json:"intent_path"`
	}
	if err == nil {
		data, merr := json.Marshal(out)
		if merr == nil {
			merr = json.Unmarshal(data, &described)
		}
		err = merr
	}
	if err != nil || described.Workdir == "" || described.IntentPath == "" {
		said := "it did not name the ticket's working folder"
		if err != nil {
			said = err.Error()
		}
		return ticket, "the intent station could not open the replay's cell: " + said
	}
	name := "SLICE-001-replay.md"
	if c.Spec.Name != nil && *c.Spec.Name != "" {
		name = *c.Spec.Name
	}
	if !evalSliceNameRE.MatchString(name) {
		return ticket, "the case's spec has no usable file name"
	}
	spec, err := os.ReadFile(filepath.Join(caseDir, "spec.md"))
	if err != nil {
		return ticket, "the case's spec could not be read: " + err.Error()
	}
	target := filepath.Join(described.Workdir, "specs", "slices", name)
	if err := store.WriteFile(target, spec, 0o644); err != nil {
		return ticket, "the case's spec could not be written into the replay: " + err.Error()
	}
	if c.Intent != nil {
		if data, err := os.ReadFile(filepath.Join(caseDir, *c.Intent)); err == nil {
			if err := os.WriteFile(described.IntentPath, data, 0o644); err != nil {
				return ticket, "the case's intent could not be written into the replay: " + err.Error()
			}
		}
	}
	rel, _ := filepath.Rel(described.Workdir, target)
	if _, err := runIntent(tickets, call, "finalize", ticket, "--spec", filepath.ToSlash(rel)); err != nil {
		said := err.Error()
		if r := []rune(said); len(r) > 600 {
			said = string(r[len(r)-600:])
		}
		return ticket, "the intent station's gate refused the case's spec today: " + said
	}
	return ticket, ""
}
