package shape

import (
	"os"
	"path/filepath"
	"slices"
	"sort"

	"mach/internal/cli"
	"mach/internal/slice"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// IdeaChain is, for each outcome of the brief, the slices that serve it, their requirements and scenarios by ID from
// their specs, where each stands as the last refresh saw it, the epic's acceptance, and the look-back. It reads only;
// a value not known here is said to be missing, never filled in. 0.38.1: shape_route.py cmd_idea_chain.
func (s *Studio) IdeaChain(c *cli.Call, id string) (Answer, error) {
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	r, err := ideas.Load(id)
	if err != nil {
		return nil, err
	}
	check, err := ideas.BriefCheck(c, r)
	if err != nil {
		return nil, err
	}
	model := check.Model
	data, err := ideas.loadMap(id)
	if err != nil {
		return nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	l := h.Load()
	m, err := s.memory()
	if err != nil {
		return nil, err
	}
	local := m.SliceMap()
	ids := map[string]bool{}
	for sid, work := range local {
		if work.Serves != nil && work.Serves.Idea == id {
			ids[sid] = true
		}
	}
	if r.Made != nil {
		for _, sid := range r.Made.Slices {
			ids[sid] = true
		}
	}
	type sliceRow struct {
		id       string
		outcomes []string
		epicID   string
		answer   Answer
	}
	var rows []sliceRow
	for _, sid := range sortedKeys(ids) {
		work := local[sid]
		if work == nil {
			rows = append(rows, sliceRow{id: sid, answer: Answer{"slice_id": sid, "missing": []string{"this slice is not in this workspace"}, "title": nil,
				"epic_id": nil, "outcomes": []string{}, "spec": nil, "progress": nil}})
			continue
		}
		outcomes := []string{}
		if work.Serves != nil {
			outcomes = append(outcomes, work.Serves.Outcomes...)
		}
		missing := []string{}
		row := Answer{"slice_id": sid, "title": work.Title, "epic_id": work.EpicID, "outcomes": outcomes, "spec": nil}
		spec, _ := m.SpecOf(sid)
		text, readErr := os.ReadFile(spec)
		if spec == "" || readErr != nil {
			missing = append(missing, "no spec has been written yet")
		} else {
			_, found := slice.Analyze(string(text), filepath.Base(spec), slice.Options{})
			view := Answer{"invariants": []string{}, "functional_requirements": []string{}, "matrix_rules": []string{}, "scenarios": []string{}}
			if found != nil {
				var inv, frs, rules, scenarios []string
				for _, i := range found.Invariants {
					inv = append(inv, i.ID)
				}
				for _, f := range found.FunctionalRequirement {
					frs = append(frs, f.ID)
				}
				if found.DecisionMatrix != nil {
					for _, rule := range found.DecisionMatrix.Rules {
						rules = append(rules, rule.ID)
					}
				}
				for _, sc := range found.Scenarios {
					if sc.ID != nil {
						scenarios = append(scenarios, *sc.ID)
					}
				}
				view = Answer{"invariants": nonNil(inv), "functional_requirements": nonNil(frs), "matrix_rules": nonNil(rules), "scenarios": nonNil(scenarios)}
			}
			row["spec"] = view
		}
		v := l.SliceView(sid, &handoff.LocalSlice{EpicID: work.EpicID, Title: work.Title, Status: work.Status})
		row["progress"], row["issue"], row["times"] = v.Progress, v.Issue, v.Times
		if v.Issue == nil && work.Status == product.Approved && deref(v.Saved) != "folder" {
			missing = append(missing, "where it stands with the builders is not known: it is not saved to GitHub")
		}
		row["missing"] = missing
		rows = append(rows, sliceRow{id: sid, outcomes: outcomes, epicID: work.EpicID, answer: row})
	}
	epicSet := map[string]bool{}
	for _, row := range rows {
		if row.epicID != "" {
			epicSet[row.epicID] = true
		}
	}
	acceptance := []Answer{}
	for _, epicID := range sortedKeys(epicSet) {
		acceptance = append(acceptance, Answer{"epic_id": epicID, "acceptance": nil,
			"missing": "Product acceptance is recorded as a comment on the epic's GitHub issue; this computer keeps no copy of it, so it is not shown."})
	}
	settled := map[string]any{}
	if data != nil {
		for k, v := range data.Settled {
			settled[k] = v
		}
	}
	lookback := r.Lookback
	if lookback == nil {
		lookback = &Lookback{}
	}
	shown := func(e *LookbackEntry) any {
		if e == nil {
			return nil
		}
		return Answer{"result": e.Result, "note": e.Note, "by": e.By, "at": e.At}
	}
	var briefIDs []string
	if model != nil {
		for _, o := range model.Outcomes {
			briefIDs = append(briefIDs, o.ID)
		}
	}
	servedOnly := map[string]bool{}
	for _, row := range rows {
		for _, o := range row.outcomes {
			if !slices.Contains(briefIDs, o) {
				servedOnly[o] = true
			}
		}
	}
	extra := sortedKeys(servedOnly)
	sort.SliceStable(extra, func(a, b int) bool { return outcomeNumber(extra[a]) < outcomeNumber(extra[b]) })
	outcomes := []Answer{}
	for _, ident := range append(append([]string{}, briefIDs...), extra...) {
		var item *brief.BriefOutcome
		if model != nil {
			if i := slices.IndexFunc(model.Outcomes, func(o brief.BriefOutcome) bool { return o.ID == ident }); i >= 0 {
				item = &model.Outcomes[i]
			}
		}
		serving := []string{}
		for _, row := range rows {
			if slices.Contains(row.outcomes, ident) {
				serving = append(serving, row.id)
			}
		}
		result := lookback.Outcomes[ident]
		row := Answer{"outcome": ident, "text": nil, "how_we_would_know": nil, "in_brief": item != nil, "slices": serving, "settled": settled[ident],
			"lookback": shown(result)}
		missing := []string{}
		if item != nil {
			row["text"], row["how_we_would_know"] = item.Text, item.HowWeWouldKnow
		} else {
			missing = append(missing, "this outcome is no longer in the brief")
		}
		if len(serving) == 0 && settled[ident] == nil {
			missing = append(missing, "no slice serves it")
		}
		if result == nil {
			missing = append(missing, "no look-back is recorded")
		}
		row["missing"] = missing
		outcomes = append(outcomes, row)
	}
	assumptions := []Answer{}
	if model != nil {
		for _, a := range model.Assumptions {
			result := lookback.Assumptions[a.ID]
			missing := []string{}
			if result == nil {
				missing = append(missing, "no look-back is recorded")
			}
			assumptions = append(assumptions, Answer{"assumption": a.ID, "text": a.Text, "state": a.State, "lookback": shown(result), "missing": missing})
		}
	}
	sliceRows := []Answer{}
	for _, row := range rows {
		sliceRows = append(sliceRows, row.answer)
	}
	var briefView any
	missing := []string{"the brief is not in this workspace"}
	if model != nil {
		briefView, missing = Answer{"revision": r.Revision, "sha256": check.SHA256}, []string{}
	}
	var made any
	if r.Made != nil {
		made = r.Made
	}
	var lastRead any
	if l.Seen.RefreshedAt != "" {
		lastRead = l.Seen.RefreshedAt
	}
	return Answer{"idea_id": id, "title": r.Title, "stage": r.Stage, "route": routeOf(s.RouteView(ideas, r)), "made": made, "outcomes": outcomes,
		"assumptions": assumptions, "slices": sliceRows, "epics": acceptance, "brief": briefView, "last_read": lastRead, "missing": missing,
		"note":               "Read from this workspace and the last check of GitHub. Nothing was changed, and nothing missing was filled in.",
		"factory_authorized": false}, nil
}
