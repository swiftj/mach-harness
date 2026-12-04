package shape

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"mach/internal/work"
	"slices"
	"strings"

	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/brief"
)

// Sizing and routing an idea with a Go, and looking back once its work has shipped (M16 part B). A script counts and
// names the route; nothing here chooses or recommends a route, a verdict or a look-back result.
//
// 0.38.1: skills/studio/scripts/shape_route.py (size, the route's view, look back and the next steps after a Go).

// RouteWords are the routes in words.
var RouteWords = map[string]string{"small-change": "a small change", "one-slice": "one slice", "epic": "an epic", "several-epics": "several epics"}

const (
	oneSliceRules  = 3 // one outcome and at most this many shipped rules is one slice
	lookbackChars  = 500
	maxRuleCommits = 50
	shownFiles     = 20
	emptyTree      = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
)

// RouteFor is the route and its one fixed sentence. One outcome in one capability, at most smallRules shipped rules
// and no high-risk area is a small change; a high-risk count that could not be determined (nil) is never read as
// none. Otherwise one outcome and at most three shipped rules is one slice; otherwise outcomes inside one capability
// is an epic, and outcomes in different capabilities is several epics. Nothing else decides it.
func RouteFor(outcomes, ruleCount, capabilities int, highRisk *int, smallRules int) (string, string) {
	plural := func(n int) string {
		if n == 1 {
			return ""
		}
		return "s"
	}
	if outcomes == 1 && capabilities == 1 && ruleCount <= smallRules && highRisk != nil && *highRisk == 0 {
		counted := fmt.Sprintf("%d shipped rule%s, at most %d", ruleCount, plural(ruleCount), smallRules)
		if ruleCount == 0 && smallRules == 0 {
			counted = "no shipped rule"
		}
		return "small-change", fmt.Sprintf("The brief has one outcome in one capability, %s, and nothing in a high-risk area, so the route is a small change.", counted)
	}
	if outcomes == 1 && ruleCount <= oneSliceRules {
		return "one-slice", fmt.Sprintf("The brief has one outcome and %d shipped rule%s, at most three, so the route is one slice.", ruleCount, plural(ruleCount))
	}
	if capabilities <= 1 {
		if outcomes == 1 {
			return "epic", fmt.Sprintf("The brief has one outcome but %d shipped rules, more than three, inside one capability, so the route is an epic.", ruleCount)
		}
		return "epic", fmt.Sprintf("The brief has %d outcomes inside one capability, so the route is an epic.", outcomes)
	}
	return "several-epics", fmt.Sprintf("The brief's outcomes are in %d different capabilities, so the route is several epics.", capabilities)
}

// RouteRule is the whole rule in one paragraph, with the small-change limit as the settings have it.
func RouteRule(smallRules int) string {
	limit := "no shipped rule"
	if smallRules == 1 {
		limit = "at most 1 shipped rule"
	} else if smallRules > 1 {
		limit = fmt.Sprintf("at most %d shipped rules", smallRules)
	}
	return "One outcome in one capability, " + limit + " and nothing in a high-risk area is a small change; otherwise one outcome and " +
		"at most three shipped rules is one slice; otherwise outcomes inside one capability is an epic, and outcomes in different " +
		"capabilities is several epics. Concerns are counted, never part of the rule; high-risk areas are part of it only for a small change."
}

func capabilityCount(m *brief.BriefModel) int {
	seen := map[string]bool{}
	for _, c := range m.Touches.Capabilities {
		key := deref(c.EpicID)
		if key == "" {
			key = strings.ToLower(strings.Join(strings.Fields(c.Name), " "))
		}
		seen[key] = true
	}
	return len(seen)
}

// HighRisk is the high-risk areas the brief's shipped rules reach.
type HighRisk struct {
	Basis             string     `json:"basis"`
	Areas             []RiskArea `json:"areas"`
	NotDetermined     []string   `json:"not_determined"`
	Count             *int       `json:"count"`
	NotDeterminedNote string     `json:"not_determined_note,omitempty"`
}

// RiskArea is one high-risk area and the rules and files that reach it.
type RiskArea struct {
	Area      string   `json:"area"`
	Rules     []string `json:"rules"`
	Files     []string `json:"files"`
	FileCount int      `json:"file_count"`
}

// changedFiles are the files the integration commits that added or changed a spec changed, each compared with the
// commit before it, without the slice specs themselves. nil when Git cannot say.
func changedFiles(ctx context.Context, project, commit, specPath string) []string {
	repo := gitx.At(project)
	commits, err := repo.Lines(ctx, "rev-list", "--first-parent", fmt.Sprintf("--max-count=%d", maxRuleCommits), commit, "--", specPath)
	if err != nil || len(commits) == 0 {
		return nil
	}
	files := map[string]bool{}
	for _, each := range commits {
		base, err := repo.Out(ctx, "rev-parse", "--verify", "-q", each+"^1")
		if err != nil || base == "" {
			base = emptyTree
		}
		out, err := repo.Raw(ctx, "diff", "--name-only", "-z", "--no-renames", base, each)
		if err != nil {
			return nil
		}
		for _, name := range strings.Split(out, "\x00") {
			if name != "" && !strings.HasPrefix(name, "specs/slices/") {
				files[name] = true
			}
		}
	}
	return sortedKeys(files)
}

func (s *Studio) highRisk(ctx context.Context, ruleIDs []string) HighRisk {
	out := HighRisk{Basis: s.say("Applied to the files each shipped rule's slice changed, as recorded on this computer's copy of the integration branch: every "+
		"integration commit that added or changed the slice's spec, compared with the commit before it, the spec files themselves left out. "+
		"The rule is the security scan's (sign-in or permissions, billing, a database schema or migration, an existing contract).",
		"Applied to the files each shipped rule's slice changed when it was merged, as this computer has them. The rule is the "+
			"security scan's (sign-in or permissions, billing, a database schema or migration, an existing contract)."),
		Areas: []RiskArea{}, NotDetermined: []string{}, Count: ptr(0)}
	if len(ruleIDs) == 0 {
		return out
	}
	commit, shipped := s.shipped(ctx)
	paths := map[string]string{}
	for _, r := range shipped {
		if r.Path != "" {
			paths[strings.SplitN(r.Rule, "/", 2)[0]] = r.Path
		}
	}
	type area struct{ files, rules map[string]bool }
	areas := map[string]*area{}
	filesOf := map[string][]string{}
	read := map[string]bool{}
	for _, rule := range ruleIDs {
		sliceID := strings.SplitN(rule, "/", 2)[0]
		if !read[sliceID] {
			read[sliceID] = true
			if commit != "" && paths[sliceID] != "" {
				filesOf[sliceID] = changedFiles(ctx, s.Project, commit, paths[sliceID])
			}
		}
		files := filesOf[sliceID]
		if files == nil || s.Needs.RiskFor == nil {
			out.NotDetermined = append(out.NotDetermined, rule)
			continue
		}
		for _, name := range files {
			if tier, why := s.Needs.RiskFor(ctx, s.Project, name); tier == "High" {
				if areas[why] == nil {
					areas[why] = &area{map[string]bool{}, map[string]bool{}}
				}
				areas[why].files[name], areas[why].rules[rule] = true, true
			}
		}
	}
	for _, why := range sortedKeys(areas) {
		files := sortedKeys(areas[why].files)
		out.Areas = append(out.Areas, RiskArea{Area: why, Rules: sortedKeys(areas[why].rules), Files: first(files, shownFiles), FileCount: len(files)})
	}
	if len(areas) > 0 || len(out.NotDetermined) == 0 {
		out.Count = ptr(len(areas))
	} else {
		out.Count = nil
	}
	if len(out.NotDetermined) > 0 {
		whose := "their"
		if len(out.NotDetermined) == 1 {
			whose = "that"
		}
		out.NotDeterminedNote = fmt.Sprintf("Not determined for %s: nothing on this computer says which files %s slice changed.", strings.Join(out.NotDetermined, ", "), whose)
	}
	return out
}

// RouteView is the recorded route and whether it holds: sized on exactly this brief, with a Go that holds for it.
func (s *Studio) RouteView(ideas *Ideas, r *Idea) map[string]any {
	if r.Route == nil {
		return nil
	}
	current := ideas.CurrentBriefSHA(r.IdeaID)
	v := ViewVerdict(r, current)
	holds := deref(r.Route.BriefSHA256) == deref(current) && v != nil && v.Decision == "go" && v.Holds
	data, _ := store.Marshal(r.Route)
	var view map[string]any
	_ = json.Unmarshal(data, &view)
	view["words"], view["holds"], view["stale"] = RouteWords[r.Route.Route], holds, !holds
	if !holds {
		view["stale_note"] = "The brief or the verdict changed after this route was found, so it no longer holds. Record the verdict on the brief as it is now, then size it again."
	}
	return view
}

func (s *Studio) sizeRefusal(ctx context.Context, ideas *Ideas, id string) error {
	r, err := ideas.RequireGo(ctx, id)
	if err != nil {
		return err
	}
	if r.Stage == "shaped" {
		return refusal.Newf("shaped", "%s is already shaped into work, so its route stays as it was.", id).Then("Leave it as it is.")
	}
	return nil
}

// IdeaSize counts what the brief and the lookups touch and names the route by the fixed rule. It needs a Go that
// holds for the brief.
func (s *Studio) IdeaSize(ctx context.Context, id string) (Answer, error) {
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	smallRules := 1
	var settingsNotes []string
	if w, err := s.brief(); err == nil {
		limits, notes := w.SmallLimits()
		smallRules, settingsNotes = limits.ChangedShippedRules, notes
	}
	var out Answer
	err = ideas.Held(id, func() error {
		if err := s.sizeRefusal(ctx, ideas, id); err != nil {
			return err
		}
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		c, err := ideas.BriefCheck(ctx, r)
		if err != nil {
			return err
		}
		m := c.Model
		var l Lookups
		_ = store.Read(ideas.lookupsPath(id), &l)
		outcomes := []string{}
		for _, o := range m.Outcomes {
			outcomes = append(outcomes, o.ID)
		}
		ruleIDs := nonNil(m.Touches.ShippedRules)
		capabilities := capabilityCount(m)
		risk := s.highRisk(ctx, ruleIDs)
		principles, policies := []string{}, []string{}
		for _, p := range l.Principles {
			if p.Status != "retired" {
				principles = append(principles, p.ID)
			}
		}
		for _, p := range l.Policies {
			policies = append(policies, p.ID)
		}
		route, why := RouteFor(len(outcomes), len(ruleIDs), capabilities, risk.Count, smallRules)
		counted := map[string]any{"outcomes": len(outcomes), "capabilities": capabilities, "shipped_rules": len(ruleIDs),
			"shipped_rules_looked_up": len(l.ShippedRules), "high_risk_areas": risk.Count, "high_risk_not_determined": risk.NotDetermined,
			"principle_concerns": len(principles), "policy_concerns": len(policies)}
		names := []string{}
		for _, cap := range m.Touches.Capabilities {
			names = append(names, cap.Name)
		}
		touches := map[string]any{"outcomes": outcomes, "capabilities": names, "shipped_rules": ruleIDs}
		concerns := map[string]any{"principles": principles, "policies": policies}
		details := map[string]any{"touches": touches, "concerns": concerns,
			"high_risk": map[string]any{"areas": risk.Areas, "not_determined": risk.NotDetermined, "count": risk.Count}}
		countedJSON, _ := json.Marshal(counted)
		detailsJSON, _ := json.Marshal(details)
		r.Route = &Route{Route: route, Counted: jsontext.Value(countedJSON), Why: why, At: s.utcNow(), Revision: r.Revision, BriefSHA256: c.SHA256,
			Details: jsontext.Value(detailsJSON)}
		if err := ideas.Save(r); err != nil {
			return err
		}
		out = Answer{"idea_id": id, "route": route, "route_words": RouteWords[route], "why": why, "counted": counted, "touches": touches,
			"high_risk": risk, "concerns": concerns, "rule": RouteRule(smallRules), "factory_authorized": false,
			"note": s.say(fmt.Sprintf("MACH counted and named the route; nothing was created. Propose a map next (idea map %s --from <file>).", id),
				"MACH counted and named the route; nothing was created. A map of slices is proposed next.")}
		if len(settingsNotes) > 0 { // a setting out of range, read as its default
			out["settings_notes"] = settingsNotes
		}
		return nil
	})
	return out, err
}

// ---- looking back ----

func (s *Studio) madeSlicesShipped(r *Idea) []string {
	if r.Made == nil || len(r.Made.Slices) == 0 {
		return nil
	}
	h, err := s.Handoff()
	if err != nil {
		return nil
	}
	l := h.Load()
	local, _, _ := s.local()
	var found []string
	for _, id := range r.Made.Slices {
		var work = local[id]
		v := l.SliceView(id, &work)
		if _, here := local[id]; !here {
			v = l.SliceView(id, nil)
		}
		if deref(v.Progress) == "shipped" || len(v.ShippedIssues) > 0 {
			found = append(found, id)
		}
	}
	return found
}

func lookbackWaiting(r *Idea, m *brief.BriefModel) []string {
	waiting := []string{}
	if m == nil {
		return waiting
	}
	done := r.Lookback
	if done == nil {
		done = &Lookback{}
	}
	for _, o := range m.Outcomes {
		if _, ok := done.Outcomes[o.ID]; !ok {
			waiting = append(waiting, o.ID)
		}
	}
	for _, a := range m.Assumptions {
		if _, ok := done.Assumptions[a.ID]; !ok {
			waiting = append(waiting, a.ID)
		}
	}
	return waiting
}

func (s *Studio) lookbackRefusal(ideas *Ideas, r *Idea) error {
	id := r.IdeaID
	if r.Stage != "shaped" {
		return refusal.Newf("not-shaped", "%s is not shaped into work yet, so there is nothing to look back on.", id).Then("Look back once its work has shipped.")
	}
	if len(s.madeSlicesShipped(r)) == 0 {
		made := "none"
		if r.Made != nil && len(r.Made.Slices) > 0 {
			made = strings.Join(r.Made.Slices, ", ")
		}
		return refusal.Newf("nothing-shipped", "Look back on %s once a slice made from it has shipped. None has, as the last check of GitHub saw it.%s", id,
			s.say(" Its slices: "+made+".", "")).Then(s.say("Refresh to check again.", "Check GitHub again later."))
	}
	return nil
}

// LookbackRecord records the product manager's look-back on one outcome or one assumption, in their words. Allowed
// once a slice made from the idea has shipped, as the last refresh saw it.
func (s *Studio) LookbackRecord(ctx context.Context, id, outcome, assumption, result, note string) (Answer, error) {
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	kind, ident, pattern, results, what, example := "outcomes", outcome, outcomeRE, OutcomeResults, "an outcome", "O-1"
	if outcome == "" {
		kind, ident, pattern, results, what, example = "assumptions", assumption, assumptionRE, AssumptionResults, "an assumption", "A-1"
	}
	if (outcome == "") == (assumption == "") {
		return nil, refusal.New("usage", "Name one outcome (--outcome O-N) or one assumption (--assumption A-N).").Then("Name one.")
	}
	if !pattern.MatchString(ident) {
		return nil, refusal.Newf("not-an-id", "'%s' is not %s's ID, such as %s.", work.Cut(ident, 12), what, example).Then("Name it by its ID.")
	}
	if !slices.Contains(results, result) {
		return nil, refusal.Newf("not-a-result", "%s is looked back on as %s or %s.", capitalize(what), strings.Join(results[:len(results)-1], ", "), results[len(results)-1]).
			Then("Give one of them.")
	}
	if note, err = cleanWords(note, lookbackChars, "A look-back"); err != nil {
		return nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	channel, err := h.Channel(ctx) // the signed-in GitHub account is who looked back
	if err != nil {
		return nil, err
	}
	var by *string
	if channel.Kind == "github" {
		by = &channel.Login
	}
	var shipped []string
	var model *brief.BriefModel
	err = ideas.Held(id, func() error {
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		if err := s.lookbackRefusal(ideas, r); err != nil {
			return err
		}
		shipped = s.madeSlicesShipped(r)
		c, err := ideas.BriefCheck(ctx, r)
		if err != nil {
			return err
		}
		model = c.Model
		var held []string
		if model != nil && kind == "assumptions" {
			for _, it := range model.Assumptions {
				held = append(held, it.ID)
			}
		} else if model != nil {
			for _, it := range model.Outcomes {
				held = append(held, it.ID)
			}
		}
		if !slices.Contains(held, ident) {
			list := strings.Join(held, ", ")
			if list == "" {
				list = "none"
			}
			return refusal.Newf("not-in-brief", "%s is not %s of %s's brief as it is now (%s).", ident, what, id, list).Then("Name one of them.")
		}
		if r.Lookback == nil {
			r.Lookback = &Lookback{}
		}
		if r.Lookback.Outcomes == nil {
			r.Lookback.Outcomes = map[string]*LookbackEntry{}
		}
		if r.Lookback.Assumptions == nil {
			r.Lookback.Assumptions = map[string]*LookbackEntry{}
		}
		entries := r.Lookback.Outcomes
		if kind == "assumptions" {
			entries = r.Lookback.Assumptions
		}
		entries[ident] = &LookbackEntry{Result: result, Note: note, By: by, At: s.utcNow()}
		return ideas.Save(r)
	})
	if err != nil {
		return nil, err
	}
	comment := LookbackComment{Why: "not_signed_in"}
	problem, poster := "", ""
	if by != nil {
		text, err := rules.ShapeLookbackComment(id, ident, result, *by, note)
		if err != nil {
			return nil, err
		}
		marker := text[strings.LastIndex(text, "\n")+1:]
		posted, why, issue, login, err := s.CommentOnce(ctx, ideas, id, text, func(bodies []string) bool {
			return slices.ContainsFunc(bodies, func(b string) bool { return strings.Contains(b, marker) })
		})
		if !posted && why != "already_there" {
			issue = 0 // 0.38.1 named the issue only where the comment is (posted, or already there)
		}
		comment = LookbackComment{Posted: posted, Why: why, Issue: issue}
		if posted {
			poster = login
		}
		if err != nil {
			comment, problem = LookbackComment{Why: "github_failed"}, err.Error()
		}
	}
	var record *Idea
	err = ideas.Held(id, func() error {
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		entries := r.Lookback.Outcomes
		if kind == "assumptions" {
			entries = r.Lookback.Assumptions
		}
		c := comment
		entries[ident].Comment = &c
		record = r
		return ideas.Save(r)
	})
	if err != nil {
		return nil, err
	}
	words := map[string]string{
		"not_on_github":   "The idea is not saved on GitHub, so the look-back is kept here only.",
		"github_not_here": "GitHub cannot be used from here for this idea's issue, so the look-back is kept here only.",
		"already_there":   "The same look-back is already on the idea's issue.",
		"not_signed_in":   "This computer is not signed in to GitHub, so the look-back is kept here only.",
		"github_failed": s.say(fmt.Sprintf("Posting it to the idea's issue failed; record it again to post it (lookback record %s ...).", id),
			"Posting it to the idea's issue failed; record it again to post it."),
	}
	tail := words[comment.Why]
	if comment.Posted {
		tail = fmt.Sprintf("Posted on the idea's issue #%d.", comment.Issue)
	}
	// The answer's comment says who posted it and why posting failed; the record keeps only posted, why and issue.
	// 0.38.1: shape_route.py cmd_lookback_record with shape.py comment_once.
	shownComment := Answer{"posted": comment.Posted}
	if comment.Why != "" {
		shownComment["why"] = comment.Why
	}
	if comment.Issue != 0 {
		shownComment["issue"] = comment.Issue
	}
	if poster != "" {
		shownComment["by"] = poster
	}
	if problem != "" {
		shownComment["problem"] = problem
	}
	out := Answer{"idea_id": id, "item": ident, "result": result, "by": by, "shipped_slices": nonNil(shipped), "comment": shownComment,
		"waiting": lookbackWaiting(record, model), "factory_authorized": false,
		"note": "Recorded in the product manager's words. MACH never proposes a result. " + tail}
	if problem != "" {
		out["problem"] = problem
	}
	return out, nil
}

// laterStep is the next step after a Go: size, then map and apply; once shaped, look back.
func (s *Studio) laterStep(ctx context.Context, ideas *Ideas, r *Idea) *Step {
	id := r.IdeaID
	if r.Stage == "shaped" {
		made := 0
		if r.Made != nil {
			made = len(r.Made.Slices)
		}
		if len(s.madeSlicesShipped(r)) > 0 {
			c, _ := ideas.BriefCheck(ctx, r)
			if waiting := lookbackWaiting(r, c.Model); len(waiting) > 0 {
				list := strings.Join(waiting, ", ")
				return &Step{"look_back", s.say(fmt.Sprintf("Work made from %s has shipped: look back on %s with the product manager "+
					"(lookback record %s --outcome O-N|--assumption A-N --result ... --note \"...\").", id, list, id),
					fmt.Sprintf("Work made from %s has shipped: look back on %s with the product manager.", id, list))}
			}
			return &Step{"none", id + " is shaped into work and looked back on. Nothing waits here."}
		}
		plural := "s"
		if made == 1 {
			plural = ""
		}
		return &Step{"none", fmt.Sprintf("%s is shaped into %d draft slice%s. Look back on it once one has shipped.", id, made, plural)}
	}
	view := s.RouteView(ideas, r)
	if view == nil || view["holds"] != true {
		return &Step{"size", s.say(fmt.Sprintf("%s has a Go verdict: size it to find its route (idea size %s).", id, id), id+" has a Go verdict: size it to find its route.")}
	}
	return s.afterRoute(ctx, ideas, r)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
