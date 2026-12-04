package shape

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
)

// The map of an idea with a Go (M16 part B): the epics and slices its route becomes, each slice carrying outcomes of
// the brief and citing the brief's lines. The map is the PRD on-ramp's (brief.CheckMap, brief.ApplyMap, called, never
// copied); here what must be covered is the brief's outcomes. It is kept beside the idea's record,
// product/ideas/IDEA-NNN.map.json, written only here.
//
// 0.38.1: skills/studio/scripts/shape_route.py (load_map, save_map, outcome_check, shape_problems, carried, coverage,
// map_report, later_step).

// Refusal codes of the map and what is made from it.
const (
	CodeMapRefused  = brief.CodeMap // a map, a settlement or an apply that cannot be done as asked
	CodeNoRoute     = "no-route"    // the idea has not been sized, or its route no longer holds
	CodeNoMap       = "no-map"
	CodeMapApplied  = "map-applied"    // the map was applied: it is not replaced or settled again
	CodeNotSettled  = "not-settled"    // an outcome no slice carries and the product manager has not settled
	CodeMapStale    = "map-stale"      // the map was recorded for another brief or another route
	CodeNeedsReason = "needs-reason"   // out of scope or later, without the product manager's reason
	CodeNotOutcome  = "not-an-outcome" // not an outcome of the brief as it is now
)

// IdeaMap is product/ideas/IDEA-NNN.map.json.
type IdeaMap struct {
	Applied       brief.Applied            `json:"applied"`
	BriefSHA256   string                   `json:"brief_sha256"`
	Epics         []brief.MapEpic          `json:"epics"`
	IdeaID        string                   `json:"idea_id"`
	MappedAt      string                   `json:"mapped_at"`
	Revision      int                      `json:"revision"`
	Route         string                   `json:"route"`
	SchemaVersion int                      `json:"schema_version"`
	Settled       map[string]brief.Settled `json:"settled"`
	Slices        []IdeaMapSlice           `json:"slices"`
	Rest          store.Rest               `json:"-"`
}

// IdeaMapSlice is one slice of an idea's map: the PRD map's slice, with the brief's outcomes it carries.
type IdeaMapSlice struct {
	Cites     [][2]int   `json:"cites"`
	DependsOn []string   `json:"depends_on"`
	Epic      string     `json:"epic"`
	Key       string     `json:"key"`
	Outcomes  []string   `json:"outcomes"`
	Scope     string     `json:"scope"`
	Title     string     `json:"title"`
	Rest      store.Rest `json:"-"`
}

func (m *IdeaMap) anyApplied() bool { return len(m.Applied.Epics) > 0 || len(m.Applied.Slices) > 0 }

func (m *IdeaMap) prdSlices() []brief.MapSlice {
	out := make([]brief.MapSlice, 0, len(m.Slices))
	for _, s := range m.Slices {
		out = append(out, brief.MapSlice{Cites: s.Cites, DependsOn: s.DependsOn, Epic: s.Epic, Key: s.Key, Scope: s.Scope, Title: s.Title})
	}
	return out
}

// loadMap is the idea's map; nil when there is none or it is another idea's. One that cannot be read is refused.
func (i *Ideas) loadMap(id string) (*IdeaMap, error) {
	path := i.mapPath(id)
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return nil, nil
	}
	var m IdeaMap
	if err := store.Read(path, &m); err != nil {
		return nil, refusal.Newf("unreadable", "%s's map in the workspace cannot be read.", id).Then("Record the map again.")
	}
	if m.IdeaID != id {
		return nil, nil
	}
	if m.Settled == nil {
		m.Settled = map[string]brief.Settled{}
	}
	return &m, nil
}

func (i *Ideas) saveMap(m *IdeaMap) error { return store.Write(i.mapPath(m.IdeaID), m) }

// mapHeld holds the idea's map for one writer while do runs.
func (i *Ideas) mapHeld(id string, do func() error) error {
	return held(i.mapPath(id)+".lock", fmt.Sprintf("Another Product Studio command is changing %s; try again.", id), do)
}

func outcomeNumber(id string) int {
	n, _ := strconv.Atoi(id[strings.Index(id, "-")+1:])
	return n
}

func sortOutcomes(ids []string) []string {
	sort.SliceStable(ids, func(a, b int) bool { return outcomeNumber(ids[a]) < outcomeNumber(ids[b]) })
	return ids
}

// outcomeCheck is brief.CheckMap's further check for a slice of an idea's map: the brief's outcomes it carries.
func outcomeCheck(present []string) func(item map[string]any, key string, problems *[]string) store.Rest {
	return func(item map[string]any, key string, problems *[]string) store.Rest {
		keep := func(list []string) store.Rest {
			data, _ := json.Marshal(nonNil(list))
			return store.Rest{"outcomes": jsontext.Value(data)}
		}
		given, ok := item["outcomes"].([]any)
		var names []string
		seen := map[string]bool{}
		good := ok && len(given) > 0 && len(given) <= 50
		for _, v := range given {
			s, isText := v.(string)
			good = good && isText && !seen[s]
			seen[s] = true
			names = append(names, s)
		}
		if !good {
			*problems = append(*problems, fmt.Sprintf(`slice %s: 'outcomes' lists the brief's outcomes it carries, such as ["O-1"], each once.`, key))
			return keep(nil)
		}
		var unknown, known []string
		for _, o := range names {
			if slices.Contains(present, o) {
				known = append(known, o)
			} else {
				unknown = append(unknown, cut(o, 12))
			}
		}
		if len(unknown) > 0 {
			is, what := "is", "an outcome"
			if len(unknown) > 1 {
				is, what = "are", "outcomes"
			}
			*problems = append(*problems, fmt.Sprintf("slice %s: %s %s not %s of the brief as it is now (%s).", key, strings.Join(unknown, ", "), is, what,
				strings.Join(present, ", ")))
		}
		return keep(sortOutcomes(known))
	}
}

// shapeProblems is the shape the route allows: one slice; one epic; or more than one epic.
func shapeProblems(route string, slicesIn []IdeaMapSlice) []string {
	used := map[string]bool{}
	for _, s := range slicesIn {
		used[s.Epic] = true
	}
	switch {
	case (route == "small-change" || route == "one-slice") && len(slicesIn) != 1:
		return []string{fmt.Sprintf("The route is %s, so the map holds exactly one slice, under an existing epic or one new one; it holds %d.",
			RouteWords[route], len(slicesIn))}
	case route == "epic" && len(used) != 1:
		return []string{fmt.Sprintf("The route is an epic, so every slice in the map is in one epic; they are in %d.", len(used))}
	case route == "several-epics" && len(used) < 2:
		return []string{"The route is several epics, so the map's slices are in more than one epic."}
	}
	return nil
}

// carriedBy is a map slice's outcomes, with every outcome the product manager settled as carried by it.
func carriedBy(m *IdeaMap, key string) []string {
	found := map[string]bool{}
	for _, s := range m.Slices {
		if s.Key == key {
			for _, o := range s.Outcomes {
				found[o] = true
			}
		}
	}
	for id, settled := range m.Settled {
		if settled.As == "slice" && settled.Slice == key {
			found[id] = true
		}
	}
	return sortOutcomes(sortedKeys(found))
}

// CoverageRow is one outcome of the brief as it is now: carried by which map slices, settled how, or not covered.
type CoverageRow struct {
	Outcome   string         `json:"outcome"`
	CarriedBy []string       `json:"carried_by"`
	State     string         `json:"state"` // covered, settled, not_covered
	Settled   *brief.Settled `json:"settled,omitempty"`
}

func coverage(m *IdeaMap, present []string) []CoverageRow {
	rows := []CoverageRow{}
	for _, id := range present {
		row := CoverageRow{Outcome: id, CarriedBy: []string{}}
		for _, s := range m.Slices {
			if slices.Contains(s.Outcomes, id) {
				row.CarriedBy = append(row.CarriedBy, s.Key)
			}
		}
		settled, isSettled := m.Settled[id]
		switch {
		case len(row.CarriedBy) > 0:
			row.State = "covered"
		case isSettled:
			row.State, row.Settled = "settled", &settled
		default:
			row.State = "not_covered"
		}
		rows = append(rows, row)
	}
	return rows
}

func notCovered(rows []CoverageRow) []string {
	out := []string{}
	for _, r := range rows {
		if r.State == "not_covered" {
			out = append(out, r.Outcome)
		}
	}
	return out
}

// presentOutcomes are the outcomes of the brief as it is now, and its model; none without a brief.
func (s *Studio) presentOutcomes(ctx context.Context, ideas *Ideas, r *Idea) ([]string, *brief.BriefModel, error) {
	c, err := ideas.BriefCheck(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	present := []string{}
	if c.Model != nil {
		for _, o := range c.Model.Outcomes {
			present = append(present, o.ID)
		}
	}
	return present, c.Model, nil
}

// requireRoute is the route's view, refusing unless the idea has a Go that holds and a route sized on this brief.
func (s *Studio) requireRoute(ctx context.Context, ideas *Ideas, r *Idea) (map[string]any, error) {
	if _, err := ideas.RequireGo(ctx, r.IdeaID); err != nil {
		return nil, err
	}
	view := s.RouteView(ideas, r)
	if view == nil {
		return nil, refusal.Newf(CodeNoRoute, "%s has not been sized yet, so there is no route to map.", r.IdeaID).
			Then(s.say(fmt.Sprintf("Size it first (idea size %s).", r.IdeaID), "Size it first."))
	}
	if view["holds"] != true {
		return nil, refusal.New(CodeNoRoute, "The brief or the verdict changed after this route was found, so it no longer holds.").
			Then(s.say(fmt.Sprintf("Record the verdict on the brief as it is now, then size it again (idea size %s).", r.IdeaID),
				"Record the verdict on the brief as it is now, then size it again."))
	}
	return view, nil
}

// routeOf is the route's view as an answer holds it: null when the idea has not been sized.
func routeOf(view map[string]any) any {
	if view == nil {
		return nil
	}
	return view
}

func rangesText(ranges [][2]int) string {
	parts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		parts = append(parts, fmt.Sprintf("%d-%d", r[0], r[1]))
	}
	return strings.Join(parts, ", ")
}

// mapReport is the map, what carries each outcome, what is still unsettled, and whether it can be applied.
func (s *Studio) mapReport(ctx context.Context, ideas *Ideas, r *Idea) (Answer, error) {
	id := r.IdeaID
	data, err := ideas.loadMap(id)
	if err != nil {
		return nil, err
	}
	view := s.RouteView(ideas, r)
	report := Answer{"idea_id": id, "stage": r.Stage, "route": routeOf(view), "factory_authorized": false}
	if data == nil {
		report["map"], report["can_apply"] = nil, false
		report["note"] = s.say(fmt.Sprintf("%s has no map yet. Propose one and record it (idea map %s --from <file>).", id, id),
			fmt.Sprintf("%s has no map yet. Ask Claude Code to propose one.", id))
		return report, nil
	}
	present, _, err := s.presentOutcomes(ctx, ideas, r)
	if err != nil {
		return nil, err
	}
	rows := coverage(data, present)
	waiting := notCovered(rows)
	local := map[string]*product.Slice{}
	if m, err := s.memory(); err == nil {
		local = m.SliceMap()
	}
	mapSlices := []Answer{}
	for _, item := range data.Slices {
		row := Answer{"key": item.Key, "title": item.Title, "scope": item.Scope, "epic": item.Epic, "depends_on": nonNil(item.DependsOn),
			"outcomes": carriedBy(data, item.Key), "cites": rangesText(item.Cites), "slice_id": nil, "status": nil}
		if made, ok := data.Applied.Epics[item.Epic]; ok {
			row["epic"] = made
		}
		if sliceID, ok := data.Applied.Slices[item.Key]; ok && sliceID != "" {
			row["slice_id"] = sliceID
			if work := local[sliceID]; work != nil {
				row["status"] = work.Status
			}
		}
		mapSlices = append(mapSlices, row)
	}
	blockers := []string{}
	if data.BriefSHA256 != deref(ideas.CurrentBriefSHA(id)) {
		blockers = append(blockers, s.say(fmt.Sprintf("The brief changed after this map was recorded. Record the map again (idea map %s --from <file>).", id),
			"The brief changed after this map was recorded. Record the map again."))
	}
	switch {
	case view == nil:
		blockers = append(blockers, "The idea has no route that holds.")
	case view["holds"] != true:
		blockers = append(blockers, view["stale_note"].(string))
	case data.Route != r.Route.Route:
		was := RouteWords[data.Route]
		if was == "" {
			was = data.Route
		}
		blockers = append(blockers, fmt.Sprintf("The map was recorded for the route %s, and the route is now %s. Record a map for this route%s.", was,
			RouteWords[r.Route.Route], s.say(fmt.Sprintf(" (idea map %s --from <file>)", id), "")))
	}
	note := fmt.Sprintf("Every outcome of %s is carried or settled.", id)
	if len(waiting) > 0 {
		plural := "s"
		if len(waiting) == 1 {
			plural = ""
		}
		note = fmt.Sprintf("%d outcome%s of %s no slice carries: %s. ", len(waiting), plural, id, strings.Join(waiting, ", ")) +
			s.say("Ask the product manager about each: a slice, out of scope, or later (idea settle).", "Settle each: a slice, out of scope, or later.")
	}
	epics := data.Epics
	if epics == nil {
		epics = []brief.MapEpic{}
	}
	report["map"] = Answer{"revision": data.Revision, "route": data.Route, "epics": epics, "slices": mapSlices,
		"applied": len(data.Applied.Slices) > 0, "mapped_at": data.MappedAt}
	report["coverage"], report["not_covered"], report["blockers"] = rows, waiting, blockers
	report["can_apply"], report["note"] = len(waiting) == 0 && len(blockers) == 0, note
	return report, nil
}

// afterRoute is the next step once the route holds: map, settle, then apply.
func (s *Studio) afterRoute(ctx context.Context, ideas *Ideas, r *Idea) *Step {
	id := r.IdeaID
	words := RouteWords[r.Route.Route]
	data, _ := ideas.loadMap(id)
	if data == nil || data.BriefSHA256 != deref(ideas.CurrentBriefSHA(id)) || data.Route != r.Route.Route {
		return &Step{"map", s.say(fmt.Sprintf("%s's route is %s: propose a map of slices and record it (idea map %s --from <file>).", id, words, id),
			fmt.Sprintf("%s's route is %s: propose a map of slices.", id, words))}
	}
	present, _, _ := s.presentOutcomes(ctx, ideas, r)
	if waiting := notCovered(coverage(data, present)); len(waiting) > 0 {
		list := strings.Join(waiting, ", ")
		return &Step{"settle", s.say(fmt.Sprintf("No slice in %s's map carries %s: settle each with the product manager (idea settle %s).", id, list, id),
			fmt.Sprintf("No slice in %s's map carries %s: settle each with the product manager.", id, list))}
	}
	if r.Route.Route == "small-change" {
		return &Step{"apply", s.say(fmt.Sprintf("%s's map carries its outcome: make its draft small change when the product manager says so, "+
			"as a fix or an adjustment in their word (idea apply %s --change fix|adjustment).", id, id),
			fmt.Sprintf("%s's map carries its outcome: make its draft small change, as a fix or an adjustment, when you say so.", id))}
	}
	return &Step{"apply", s.say(fmt.Sprintf("%s's map carries or settles every outcome: make its drafts when the product manager says so (idea apply %s).", id, id),
		fmt.Sprintf("%s's map carries or settles every outcome: make its drafts when you say so.", id))}
}

// memory is the product memory, with the numbers GitHub's issues held at the last read and an unfinished import's
// numbers counted as taken, so nothing made here is given a number in use.
func (s *Studio) memory() (*product.Memory, error) {
	m, err := product.Open(s.Project)
	if err != nil {
		return nil, err
	}
	m.Taken = func(prefix string) []int {
		var taken []int
		if h, err := s.Handoff(); err == nil {
			l := h.Load()
			switch prefix {
			case "SLICE":
				taken = append(taken, l.TakenIDs()...)
			case "EPIC":
				taken = append(taken, l.EpicNumbers()...)
			}
		}
		if s.Needs.ReservedNumbers != nil {
			taken = append(taken, s.Needs.ReservedNumbers(s.Project, prefix)...)
		}
		return taken
	}
	return m, nil
}

// pyLineCount is the number of lines of a text as 0.38.1 counted them (str.splitlines).
func pyLineCount(text string) int {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	if text == "" {
		return 0
	}
	return len(strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
}
