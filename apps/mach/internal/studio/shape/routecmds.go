package shape

import (
	"encoding/json/v2"
	"flag"
	"fmt"
	"mach/internal/work"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// The verbs of Shape after sizing (M16 part B): the map, the product manager's word on what it leaves out, making
// the work it names, a change to one shipped rule, and the chain from outcome to what shipped.
//
// 0.38.1: skills/studio/scripts/shape_route.py cmd_idea_map, cmd_idea_settle, cmd_idea_map_status, cmd_idea_apply,
// small_fields, cmd_idea_change and cmd_idea_chain.

// verbKit is what Commands gives each verb: its builder (with --app), the studio of the call, and the verb's own flags.
type verbKit struct {
	cmd   func(name, args, summary string, flags func(fs *flag.FlagSet) any, run func(c *cli.Call) (any, error)) *cli.Command
	open  func(c *cli.Call) *Studio
	extra func(c *cli.Call) any
}

// routeCommands are the idea group's verbs after sizing: map, settle, map-status, apply, change, chain.
func routeCommands(k verbKit) []*cli.Command {
	type mapFlags struct{ from *string }
	type settleFlags struct{ outcome, as, reason *string }
	type applyFlags struct{ change *string }
	type changeFlags struct{ title *string }
	one := func(c *cli.Call, usage string) error {
		if len(c.Args) != 1 {
			return cli.Usagef("%s", usage)
		}
		return nil
	}
	return []*cli.Command{
		k.cmd("map", "<IDEA-NNN>", "record the proposed epics and slices, each carrying brief outcomes and citing brief lines; makes nothing",
			func(fs *flag.FlagSet) any { return mapFlags{fs.String("from", "", "a JSON file holding the map")} },
			func(c *cli.Call) (any, error) {
				f := k.extra(c).(mapFlags)
				if err := one(c, "idea map <IDEA-NNN> --from <file>"); err != nil || *f.from == "" {
					return nil, cli.Usagef("idea map <IDEA-NNN> --from <file>")
				}
				from := *f.from
				if !filepath.IsAbs(from) {
					from = filepath.Join(c.Dir, from)
				}
				return k.open(c).IdeaMap(c, c.Arg(0), from)
			}),
		k.cmd("settle", "<IDEA-NNN>", "the product manager's word on an outcome no slice carries",
			func(fs *flag.FlagSet) any {
				return settleFlags{fs.String("outcome", "", "the outcome, such as O-2"), fs.String("as", "", "slice:<map slice>, out-of-scope or later"),
					fs.String("reason", "\x00", "the product manager's reason, in their words (required for out-of-scope and later)")}
			},
			func(c *cli.Call) (any, error) {
				f := k.extra(c).(settleFlags)
				if err := one(c, ""); err != nil || *f.outcome == "" || *f.as == "" {
					return nil, cli.Usagef("idea settle <IDEA-NNN> --outcome O-N --as slice:<key>|out-of-scope|later [--reason \"...\"]")
				}
				return k.open(c).IdeaSettle(c, c.Arg(0), *f.outcome, *f.as, *f.reason)
			}),
		k.cmd("map-status", "<IDEA-NNN>", "the map, what carries each outcome, and what is unsettled; changes nothing", nil,
			func(c *cli.Call) (any, error) {
				if err := one(c, "idea map-status <IDEA-NNN>"); err != nil {
					return nil, err
				}
				return k.open(c).IdeaMapStatus(c, c.Arg(0))
			}),
		k.cmd("apply", "<IDEA-NNN>", "make the map's epics and draft slices (only on the product manager's word); the idea is shaped",
			func(fs *flag.FlagSet) any {
				return applyFlags{fs.String("change", "", "for the small-change route, the product manager's word: fix (a shipped rule is not holding) or adjustment")}
			},
			func(c *cli.Call) (any, error) {
				f := k.extra(c).(applyFlags)
				if err := one(c, ""); err != nil || (*f.change != "" && *f.change != "fix" && *f.change != "adjustment") {
					return nil, cli.Usagef("idea apply <IDEA-NNN> [--change fix|adjustment]")
				}
				return k.open(c).IdeaApply(c, c.Arg(0), *f.change)
			}),
		k.cmd("change", "<SLICE-NNN/RULE>", "a new idea that starts from one shipped rule, with its lookups and a starter brief",
			func(fs *flag.FlagSet) any {
				return changeFlags{fs.String("title", "", "the idea's title, one line (default: Change <rule>)")}
			},
			func(c *cli.Call) (any, error) {
				if err := one(c, "idea change <SLICE-NNN/RULE> [--title \"...\"]"); err != nil {
					return nil, err
				}
				return k.open(c).IdeaChange(c, c.Arg(0), *k.extra(c).(changeFlags).title)
			}),
		k.cmd("chain", "<IDEA-NNN>", "per outcome: the slices that serve it, their requirements and scenarios, where each stands, the look-back; reads only", nil,
			func(c *cli.Call) (any, error) {
				if err := one(c, "idea chain <IDEA-NNN>"); err != nil {
					return nil, err
				}
				return k.open(c).IdeaChain(c, c.Arg(0))
			}),
	}
}

// IdeaMap records the proposed map: checked whole against the brief as it is now and the route; nothing is reserved
// or made. Settlements of the map it replaces are kept where they still apply.
func (s *Studio) IdeaMap(c *cli.Call, id, from string) (Answer, error) {
	m, err := s.memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(c); err != nil {
		return nil, err
	}
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	raw, err := readInput(from, "map")
	if err != nil {
		return nil, err
	}
	var proposed any
	if err := json.Unmarshal(raw, &proposed); err != nil {
		return nil, refusal.Newf("not-json", "%s is not JSON, so the map was not read.", from).Then("Write it as JSON.")
	}
	dropped := []string{}
	err = ideas.Held(id, func() error {
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		if r.Stage == "shaped" {
			return refusal.Newf("shaped", "%s is already shaped into work, so its map cannot be replaced.", id).Then("Leave it as it is.")
		}
		view, err := s.requireRoute(c, ideas, r)
		if err != nil {
			return err
		}
		text, err := ideas.BriefText(id)
		if err != nil {
			return err
		}
		present, _, err := s.presentOutcomes(c, ideas, r)
		if err != nil {
			return err
		}
		return ideas.mapHeld(id, func() error {
			previous, err := ideas.loadMap(id)
			if err != nil {
				return err
			}
			if previous != nil && previous.anyApplied() {
				return refusal.Newf(CodeMapApplied, "The map of %s has already been applied, so it cannot be replaced.", id).Then("Leave it as it is.")
			}
			var epicIDs, sliceIDs []string
			for _, e := range m.Epics() {
				epicIDs = append(epicIDs, e.EpicID)
			}
			for _, sl := range m.Slices() {
				sliceIDs = append(sliceIDs, sl.SliceID)
			}
			checked, problems := brief.CheckMap(proposed, pyLineCount(deref(text)), epicIDs, sliceIDs, "the brief", []string{"outcomes"}, outcomeCheck(present))
			var mapped []IdeaMapSlice
			if checked != nil {
				for _, item := range checked.Slices {
					var outcomes []string
					_ = json.Unmarshal(item.Rest["outcomes"], &outcomes)
					mapped = append(mapped, IdeaMapSlice{Cites: item.Cites, DependsOn: nonNil(item.DependsOn), Epic: item.Epic, Key: item.Key,
						Outcomes: nonNil(outcomes), Scope: item.Scope, Title: item.Title})
				}
			}
			if len(problems) == 0 {
				problems = shapeProblems(view["route"].(string), mapped)
			}
			if len(problems) > 0 {
				return refusal.Newf(CodeMapRefused, "The map of %s was not recorded:\n  %s", id, strings.Join(problems, "\n  ")).Then("Fix the map and record it again.")
			}
			revision := 1
			if previous != nil {
				revision = previous.Revision + 1
			}
			data := &IdeaMap{SchemaVersion: 1, IdeaID: id, BriefSHA256: sha(deref(text)), Route: view["route"].(string), Revision: revision,
				Epics: checked.Epics, Slices: mapped, Settled: map[string]brief.Settled{},
				Applied: brief.Applied{Epics: map[string]string{}, Slices: map[string]string{}}, MappedAt: s.utcNow()}
			keys := map[string]bool{}
			for _, item := range data.Slices {
				keys[item.Key] = true
			}
			if previous != nil {
				rows := coverage(data, present)
				for _, outcome := range sortedKeys(previous.Settled) {
					settled := previous.Settled[outcome]
					i := slices.IndexFunc(rows, func(r CoverageRow) bool { return r.Outcome == outcome })
					if i >= 0 && rows[i].State == "not_covered" && (settled.As != "slice" || keys[settled.Slice]) {
						data.Settled[outcome] = settled
					} else {
						dropped = append(dropped, outcome)
					}
				}
			}
			return ideas.saveMap(data)
		})
	})
	if err != nil {
		return nil, err
	}
	r, err := ideas.Load(id)
	if err != nil {
		return nil, err
	}
	report, err := s.mapReport(c, ideas, r)
	if err != nil {
		return nil, err
	}
	report["recorded"], report["settlements_dropped"] = true, dropped
	report["note"] = "The map is recorded; nothing is reserved or made yet. " + report["note"].(string)
	return report, nil
}

// IdeaSettle records the product manager's word on an outcome no slice carries: a map slice carries it, it is out of
// scope, or it is for later. Leaving an outcome out needs their reason, in their words.
func (s *Studio) IdeaSettle(c *cli.Call, id, outcome, how, reasonGiven string) (Answer, error) {
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	if !outcomeRE.MatchString(outcome) {
		return nil, refusal.Newf(CodeNotOutcome, "'%s' is not an outcome's ID, such as O-2.", work.Cut(outcome, 12)).Then("Name the outcome by its ID.")
	}
	var record *Idea
	var settled brief.Settled
	err = ideas.Held(id, func() error {
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		record = r
		present, _, err := s.presentOutcomes(c, ideas, r)
		if err != nil {
			return err
		}
		return ideas.mapHeld(id, func() error {
			data, err := ideas.loadMap(id)
			if err != nil {
				return err
			}
			if data == nil {
				return refusal.Newf(CodeNoMap, "%s has no map yet, so there is nothing to settle.", id).
					Then(s.say(fmt.Sprintf("Record a map first (idea map %s --from <file>).", id), "Ask Claude Code to propose a map first."))
			}
			if data.anyApplied() {
				return refusal.Newf(CodeMapApplied, "The map of %s has already been applied, so its outcomes are settled.", id).Then("Leave it as it is.")
			}
			rows := coverage(data, present)
			i := slices.IndexFunc(rows, func(r CoverageRow) bool { return r.Outcome == outcome })
			if i < 0 {
				list := strings.Join(present, ", ")
				if list == "" {
					list = "none"
				}
				return refusal.Newf(CodeNotOutcome, "%s is not an outcome of %s's brief as it is now (%s).", outcome, id, list).Then("Name one of them.")
			}
			if rows[i].State == "covered" {
				return refusal.Newf(CodeMapRefused, "%s is already carried by %s, so there is nothing to settle.", outcome, strings.Join(rows[i].CarriedBy, ", ")).
					Then("Leave it as it is.")
			}
			settled = brief.Settled{At: s.utcNow()}
			switch {
			case strings.HasPrefix(how, "slice:"):
				key := strings.TrimPrefix(how, "slice:")
				var keys []string
				for _, item := range data.Slices {
					keys = append(keys, item.Key)
				}
				if !slices.Contains(keys, key) {
					return refusal.Newf(CodeMapRefused, "The map of %s has no slice %s. Its slices are: %s.", id, work.Cut(key, 32), strings.Join(keys, ", ")).
						Then("Name one of them.")
				}
				settled.As, settled.Slice = "slice", key
			case how == "out-of-scope" || how == "later":
				settled.As = how
			default:
				return refusal.Newf(CodeMapRefused, "'%s' is not a way to settle an outcome. Use slice:<map slice>, out-of-scope or later.", work.Cut(how, 40)).
					Then("Use one of them.")
			}
			reason := ""
			if reasonGiven != "\x00" {
				reason = rules.Bounded(reasonGiven, brief.ReasonChars, true)
			}
			if reason == "" && settled.As != "slice" {
				// Leaving an outcome out is the product manager's decision, and the record says why (M16 clean-up).
				words := "for later"
				if settled.As == "out-of-scope" {
					words = "out of scope"
				}
				return refusal.Newf(CodeNeedsReason, "%s", s.say(fmt.Sprintf("Settling %s as %s needs the product manager's reason, in their words: why it is left out "+
					"(--reason \"...\"). Nothing was settled.", outcome, words),
					fmt.Sprintf("Settling %s as %s needs your reason, in your words: why it is left out. Nothing was settled.", outcome, words))).
					Then("Ask them why, and settle it with their words.")
			}
			if reason != "" {
				settled.Reason = &reason
			}
			data.Settled[outcome] = settled
			return ideas.saveMap(data)
		})
	})
	if err != nil {
		return nil, err
	}
	report, err := s.mapReport(c, ideas, record)
	if err != nil {
		return nil, err
	}
	shown := Answer{"outcome": outcome, "at": settled.At, "as": settled.As}
	if settled.Slice != "" {
		shown["slice"] = settled.Slice
	}
	if settled.Reason != nil {
		shown["reason"] = *settled.Reason
	}
	report["settled"] = shown
	return report, nil
}

// IdeaMapStatus is the map, what carries each outcome, and what is still unsettled; it changes nothing.
func (s *Studio) IdeaMapStatus(c *cli.Call, id string) (Answer, error) {
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	r, err := ideas.Load(id)
	if err != nil {
		return nil, err
	}
	return s.mapReport(c, ideas, r)
}

// IdeaApply makes the epics and draft slices the map names, through Studio's own epic add and slice new, recording
// what each serves; the idea is then shaped. Each thing made is recorded as soon as it exists, so running it again
// makes nothing twice. change is the product manager's word on a small change: fix or adjustment.
func (s *Studio) IdeaApply(c *cli.Call, id, change string) (Answer, error) {
	m, err := s.memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(c); err != nil {
		return nil, err
	}
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	var record *Idea
	var small *product.Small
	var result *brief.MadeFromMap
	var numbers handoff.NumbersChecked
	err = ideas.Held(id, func() error {
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		view, err := s.requireRoute(c, ideas, r)
		if err != nil {
			return err
		}
		route := view["route"].(string)
		present, model, err := s.presentOutcomes(c, ideas, r)
		if err != nil {
			return err
		}
		err = ideas.mapHeld(id, func() error {
			data, err := ideas.loadMap(id)
			if err != nil {
				return err
			}
			if data == nil {
				return refusal.Newf(CodeNoMap, "%s has no map yet.", id).
					Then(s.say(fmt.Sprintf("Record one first (idea map %s --from <file>).", id), "Ask Claude Code to propose one first."))
			}
			if data.BriefSHA256 != deref(ideas.CurrentBriefSHA(id)) {
				return refusal.Newf(CodeMapStale, "The map of %s was recorded for another version of the brief. Nothing was made.", id).Then("Record the map again.")
			}
			if data.Route != route {
				was := RouteWords[data.Route]
				if was == "" {
					was = "?"
				}
				return refusal.Newf(CodeMapStale, "The map of %s was recorded for the route %s, and the route is now %s. Nothing was made.", id, was, RouteWords[route]).
					Then("Record a map for this route.")
			}
			if waiting := notCovered(coverage(data, present)); len(waiting) > 0 {
				is := "are"
				if len(waiting) == 1 {
					is = "is"
				}
				return refusal.Newf(CodeNotSettled, "Nothing was made: %s %s carried by no slice and not settled%s.", strings.Join(waiting, ", "), is,
					s.say(" by the product manager", "")).
					Then(s.say(fmt.Sprintf("Settle each first (idea settle %s --outcome O-N --as ...).", id), "Settle each first."))
			}
			if problems := shapeProblems(route, data.Slices); len(problems) > 0 {
				return refusal.New(CodeMapRefused, "Nothing was made: "+strings.Join(problems, " ")).Then("Record a map for this route.")
			}
			if small, err = s.smallFields(c, id, route, data, model, change); err != nil {
				return err
			}
			serves := func(outcomes []string) *product.Serves {
				seen := map[string]bool{}
				for _, o := range outcomes {
					seen[o] = true
				}
				return &product.Serves{Idea: id, Outcomes: sortOutcomes(sortedKeys(seen))}
			}
			sameServes := func(a, b *product.Serves) bool {
				return a != nil && b != nil && a.Idea == b.Idea && slices.Equal(a.Outcomes, b.Outcomes)
			}
			numbers = h.RefreshNumbers(c) // M20: the numbers GitHub's issues hold are read first, so none is given out twice
			save := func() error { return ideas.saveMap(data) }
			result, err = brief.ApplyMap(m, data.Epics, data.prdSlices(), &data.Applied, save,
				func(ep brief.MapEpic) (string, error) {
					var outcomes []string
					for _, item := range data.Slices {
						if item.Epic == ep.Key {
							outcomes = append(outcomes, carriedBy(data, item.Key)...)
						}
					}
					made, err := brief.AddEpic(c, m, ep.Title, ep.Criteria, serves(outcomes))
					if err != nil {
						return "", err
					}
					return made.EpicID, nil
				},
				func(item brief.MapSlice, epicID string, depends []string) (string, error) {
					made, err := brief.StartSlice(c, m, brief.Start{Epic: epicID, Title: item.Title, DependsOn: depends, Serves: serves(carriedBy(data, item.Key)), Small: small})
					if err != nil {
						return "", err
					}
					return made["slice"].(*product.Slice).SliceID, nil
				},
				func(item brief.MapSlice, here map[string]*product.Slice) string {
					wanted := serves(carriedBy(data, item.Key))
					var same []string
					for _, sid := range sortedKeys(here) {
						if work := here[sid]; sameServes(work.Serves, wanted) && work.Title == strings.TrimSpace(item.Title) {
							same = append(same, sid)
						}
					}
					if len(same) == 1 {
						return same[0]
					}
					return ""
				})
			return err
		})
		if err != nil {
			return err
		}
		data, err := ideas.loadMap(id)
		if err != nil || data == nil {
			return err
		}
		r, err = ideas.Load(id)
		if err != nil {
			return err
		}
		made := &Made{Epics: []string{}, Slices: []string{}}
		for _, ep := range data.Epics {
			if v := data.Applied.Epics[ep.Key]; epicIDRE.MatchString(v) && !slices.Contains(made.Epics, v) {
				made.Epics = append(made.Epics, v)
			}
		}
		for _, item := range data.Slices {
			if v := data.Applied.Slices[item.Key]; sliceIDRE.MatchString(v) {
				made.Slices = append(made.Slices, v)
			}
		}
		r.Made, r.Stage = made, "shaped"
		record = r
		return ideas.Save(r)
	})
	if err != nil {
		return nil, err
	}
	if result.First != "" {
		first := result.First
		if err := m.UpdateSession(func(st *product.Session) error { st.CurrentSlice = &first; return nil }); err != nil {
			return nil, err
		}
	}
	report, err := s.mapReport(c, ideas, record)
	if err != nil {
		return nil, err
	}
	if small != nil {
		report["small_change"] = small
	}
	made := result.Made
	plural := func(n int) string {
		if n == 1 {
			return ""
		}
		return "s"
	}
	note := fmt.Sprintf("Nothing new: everything the map of %s names already exists.", id)
	if len(made["epics"])+len(made["slices"]) > 0 {
		note = fmt.Sprintf("Made %d epic%s and %d draft slice%s from %s, each recording the idea and outcomes it serves.", len(made["epics"]), plural(len(made["epics"])),
			len(made["slices"]), plural(len(made["slices"])), id)
	}
	if len(result.Missing) > 0 {
		note += fmt.Sprintf(" Not made again, because they were removed after being made: %s.", strings.Join(result.Missing, ", "))
	}
	note += fmt.Sprintf(" %s is shaped into work. Nothing is marked ready, sent or started; ", id)
	if small != nil {
		note += "the slice goes through the short interview of a small change."
	} else {
		note += "each slice goes through the interview."
	}
	if !numbers.Checked && deref(numbers.Problem) != "" && len(made["epics"])+len(made["slices"]) > 0 {
		note += fmt.Sprintf(" MACH could not read GitHub before numbering them (%s), so a number may already be in use there; marking a slice ready checks again.",
			strings.TrimRight(*numbers.Problem, "."))
	}
	report["applied"], report["made"], report["kept"], report["missing"], report["stage"] = true, made, result.Kept, result.Missing, "shaped"
	report["note"], report["numbers_from_github"] = note, numbers
	return report, nil
}

// smallFields is, for the small-change route, the record its one draft slice starts with, as `slice new --small` gives
// it, or nil when no small slice is to be made. Whether it is a fix or an adjustment is the product manager's word
// (--change), never read from the brief; a fix's rule is the one shipped rule the brief touches. Checked before
// anything is made.
func (s *Studio) smallFields(c *cli.Call, id, route string, data *IdeaMap, model *brief.BriefModel, change string) (*product.Small, error) {
	if route != "small-change" {
		if change != "" {
			return nil, refusal.New(brief.CodeSmallChange, s.say(fmt.Sprintf("--change is for an idea whose route is a small change; %s's route is %s. Nothing was made.", id, RouteWords[route]),
				fmt.Sprintf("Only a small change is made as a fix or an adjustment; %s's route is %s. Nothing was made.", id, RouteWords[route]))).
				Then(s.say(fmt.Sprintf("Apply it without --change (idea apply %s).", id), "Make it as it is."))
		}
		return nil, nil
	}
	all := true
	for _, item := range data.Slices {
		all = all && data.Applied.Slices[item.Key] != ""
	}
	if all {
		return nil, nil // its slice was made before: nothing new is started, so no kind is asked for
	}
	if change == "" {
		return nil, refusal.New(brief.CodeSmallChange, s.say(fmt.Sprintf("%s's route is a small change. Ask the product manager which kind it is, then apply it with their word: "+
			"--change fix (a shipped rule is not holding) or --change adjustment (wording, presentation, a default or a limit). Nothing was made.", id),
			"This is a small change. Say which kind it is: a fix (a shipped rule is not holding) or an adjustment "+
				"(wording, presentation, a default or a limit). Nothing was made.")).
			Then(s.say(fmt.Sprintf("Ask them, then apply it (idea apply %s --change fix|adjustment).", id), "Say which kind it is."))
	}
	rule := ""
	if change == "fix" {
		var touched []string
		if model != nil {
			touched = model.Touches.ShippedRules
		}
		if len(touched) != 1 {
			return nil, refusal.New(brief.CodeSmallChange, s.say(fmt.Sprintf("A fix names the one shipped rule that is not holding, and %s's brief touches none. Name the rule under "+
				"'What it touches' in the brief (then the verdict and sizing again), or apply it as an adjustment. Nothing was made.", id),
				fmt.Sprintf("A fix names the one shipped rule that is not holding, and %s's brief touches none. Name the rule in the "+
					"brief, or make it an adjustment. Nothing was made.", id))).
				Then(s.say(fmt.Sprintf("Or apply it as an adjustment (idea apply %s --change adjustment).", id), "Or make it an adjustment."))
		}
		rule = touched[0]
	}
	_, shipped := s.shipped(c)
	small, err := brief.StartFields(s.App, change, rule, func(rule string) bool {
		return slices.ContainsFunc(shipped, func(r ShippedRule) bool { return r.Rule == rule && r.InForce })
	})
	if r, ok := refusal.As(err); ok {
		r.Message = strings.TrimRight(r.Message, ".") + ". Nothing was made."
	}
	return small, err
}
