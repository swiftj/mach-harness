package models

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"sort"
	"time"

	"mach/internal/config"
)

// Found is what the doctor's models check found, in this package's words where they name a change.
type Found struct {
	// NotChecked says why no model was asked and nothing is on record: "skipped", "not yet", "no claude", or what
	// the answers said when none told either way. "" when there is a check on record.
	NotChecked string
	At         string   // when the check on record was made
	Answered   []string // the models that answered, best first
	Unknown    []string // the models whose answer said neither way
	UnknownWhy string
	Changes    []string // "build now runs on sonnet instead of opus, because ..."
	Stays      []string // "build stays on opus, because no other model was found that this account can use"
	Until      string   // when MACH tries the set models again
	Untold     []string // tiers whose model could not be told
}

// checked is the doctor's last check as models.json keeps it under "checked".
type checked struct {
	At     string            `json:"at"`
	Models map[string]Answer `json:"models"`
}

// foundBy is what the record says found a model out, when the doctor did.
const foundBy = "the doctor's check"

// Check is which models this account can use, with this machine's record (.factory/local/models.json) set to match.
// mode "ask" asks every model on the ladder (and any configured model not on it) now; "skip" asks none; "" asks only
// when the record holds no check from the last CheckDays and automatic is true. claude is the program on PATH ("" for
// none); ask puts one short question to each named model, all at once. Where a tier's model cannot be used the record
// marks it, so MACH starts that tier on the best model that can; .factory/config.json is never written. A model whose
// answer says nothing either way changes nothing. 0.38.1: doctor.check_models.
func Check(project string, cfg *config.Config, mode string, automatic bool, claude string, now time.Time, ask func(names []string) map[string]Answer) (Found, error) {
	asked := map[string]string{}
	for _, tier := range Tiers {
		asked[tier] = Configured(cfg, tier)
	}
	last := checkedOf(Load(project))
	fresh := false
	if last != nil {
		if at, ok := Parse(last.At); ok && now.Sub(at) < CheckDays*24*time.Hour {
			fresh = true
		}
	}
	if mode == "skip" {
		return Found{NotChecked: "skipped"}, nil
	}
	if mode == "" && !fresh && !automatic {
		return Found{NotChecked: "not yet"}, nil
	}
	asking := mode == "ask" || !fresh
	if !asking {
		state := Load(project)
		return summarize(&state, last, asked, now, false), nil
	}
	if claude == "" {
		return Found{NotChecked: "no claude"}, nil
	}
	names := append([]string{}, Ladder...)
	for _, tier := range Tiers {
		if model := asked[tier]; Family(model) == "" && !slices.Contains(names, model) {
			names = append(names, model)
		}
	}
	answers := ask(names)
	told := false
	for _, a := range answers {
		if a.Usable != nil {
			told = true
		}
	}
	if !told {
		// Nothing was learnt (not signed in, no network, an older Claude Code): nothing is recorded, so it is asked again
		// next time.
		why := ""
		for _, name := range names {
			if a, ok := answers[name]; ok {
				why = a.Why
				break
			}
		}
		return Found{NotChecked: why}, nil
	}
	var found Found
	err := Update(project, func(s *State) error {
		c := &checked{At: Stamp(now), Models: answers}
		raw, err := json.Marshal(c, json.Deterministic(true))
		if err != nil {
			return err
		}
		s.Checked = jsontext.Value(raw)
		for _, name := range names {
			a, ok := answers[name]
			switch {
			case !ok || a.Usable == nil:
			case *a.Usable:
				s.Forget(name)
			default:
				hours := 0.0
				if a.Code == "not-found" {
					hours = 24 * CheckDays
				}
				s.Remember(name, a.Code, a.Why, foundBy, now, hours)
			}
		}
		found = summarize(s, c, asked, now, true)
		return nil
	})
	return found, err
}

func checkedOf(s State) *checked {
	if len(s.Checked) == 0 {
		return nil
	}
	var c checked
	if json.Unmarshal(s.Checked, &c) != nil {
		return nil
	}
	return &c
}

// summarize says what the check on record found and, when record is set, records each tier's change in s.
func summarize(s *State, c *checked, asked map[string]string, now time.Time, record bool) Found {
	found := Found{At: c.At, Answered: []string{}}
	for _, name := range Ladder {
		if a, ok := c.Models[name]; ok && a.Usable != nil && *a.Usable {
			found.Answered = append(found.Answered, name)
		}
	}
	// The ladder's models first, as they were asked, then any other.
	var others []string
	for name := range c.Models {
		if !slices.Contains(Ladder, name) {
			others = append(others, name)
		}
	}
	sort.Strings(others)
	for _, name := range append(append([]string{}, Ladder...), others...) {
		if a, ok := c.Models[name]; ok && a.Usable == nil {
			found.Unknown = append(found.Unknown, name)
		}
	}
	if len(found.Unknown) > 0 {
		found.UnknownWhy = c.Models[found.Unknown[0]].Why
	}
	gone := s.UnusableNow(now)
	skip := make([]string, 0, len(gone))
	for name := range gone {
		skip = append(skip, name)
	}
	sort.Strings(skip)
	for _, tier := range Tiers {
		model := asked[tier]
		name := Family(model)
		if name == "" {
			name = model
		}
		e, ok := gone[name]
		if !ok {
			continue
		}
		if found.Until == "" || e.Until < found.Until {
			found.Until = e.Until
		}
		instead := StepDown(model, skip, found.Answered) // only a model that answered counts
		if instead == "" {
			found.Stays = append(found.Stays, tier+" stays on "+model+", because no other model was found that this account can use")
			continue
		}
		found.Changes = append(found.Changes, tier+" now runs on "+instead+" instead of "+model+", because "+e.Why)
		if record {
			s.RecordChange(tier, model, instead, e.Why, foundBy, now)
		}
	}
	for _, tier := range Tiers {
		name := Family(asked[tier])
		if name == "" {
			name = asked[tier]
		}
		if slices.Contains(found.Unknown, name) {
			found.Untold = append(found.Untold, tier)
		}
	}
	return found
}
