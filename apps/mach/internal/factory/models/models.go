// Package models is which model each kind of work starts on, on this machine, and what MACH does when a model cannot be
// used. It is the one place for the tiers, their default models and the order MACH steps down in: the belt (each step's
// model, review seats, lanes, and `mach model-used` when a conversation started a sub-agent on another model), the
// doctor (which models this account can use: Probe, ProbeAll, Remember, Forget, StepDown, RecordChange) and the
// supervisor (a run that died because its model was refused) all ask here.
//
// The project's choice stays in .factory/config.json under `models` and is never rewritten. What this machine found out
// is kept beside it in .factory/local/models.json (State), which only this package writes:
//
//	{"checked": {...the doctor's last check...},
//	 "unusable": {"fable": {"code": "limit", "why": "...", "since": <time>, "until": <time>, "found_by": "..."}},
//	 "changes": [{"at": <time>, "tier": "planning", "asked": "fable", "used": "opus", "why": "...", "where": "..."}]}
//
// A model in `unusable` is skipped until its `until` passes, then tried again. Nothing is guessed: a model is marked only
// when it was asked and refused, and `changes` lists only substitutions that were made. 0.38.1: skills/run/scripts/models.py.
package models

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mach/internal/config"
	"mach/internal/proc"
	"mach/internal/store"
)

// Tiers are the kinds of work whose model the project sets under `models`.
var Tiers = []string{"planning", "contracts", "build", "utility"}

// Ladder is the models MACH knows the place of, strongest first. A model that cannot be used gives way to the next one
// down that can.
var Ladder = []string{"fable", "opus", "sonnet", "haiku"}

// ChangesKept is how many substitutions the record keeps.
const ChangesKept = 50

// CheckDays is how long the doctor's check counts as known before it asks the models again by itself.
const CheckDays = 7

// EarlierBuildDefault is the builder's default before 0.38.0: what the doctor says when a project still sets
// models.build to it (an existing .factory/config.json is never rewritten).
const EarlierBuildDefault = "sonnet"

// ProbePrompt is the smallest honest question a model is asked.
const ProbePrompt = "Reply with the single word OK."

// ProbeTimeout is how long one model has to answer it.
const ProbeTimeout = 60 * time.Second

// rememberHours is how long a refusal is remembered before the model is tried again: credits and limits come back, a
// model this account cannot use at all does not soon, an overloaded model usually answers again within the hour.
var rememberHours = map[string]float64{"limit": 6, "not-found": 24 * 7, "overloaded": 1}

// refusals are the words in Claude Code's or the API's error that say why a model could not be used, searched without
// regard to case. Only the code and a fixed sentence are kept, never the error's own text.
var refusals = []struct {
	code string
	re   *regexp.Regexp
}{
	{"not-found", regexp.MustCompile(`(?i)not_found_error|model[^\n]{0,80}?(not found|does not exist|is not available|not available|unavailable|not supported)` +
		`|invalid model|unknown model|do(es)? not have access to (this |the )?model|no access to (this |the )?model`)},
	{"limit", regexp.MustCompile(`(?i)\b429\b|rate[_ ]limit|credit balance|out of credits|insufficient (credits|balance|funds)|usage limit|quota|billing`)},
	{"overloaded", regexp.MustCompile(`(?i)\b529\b|overloaded`)},
}

// Why is the fixed sentence for each refusal code.
var Why = map[string]string{
	"limit":      "this account's credits or usage limit for it ran out (the API answered 429 or said so)",
	"not-found":  "this account cannot use it (the API said the model was not found or is not available)",
	"overloaded": "it stayed overloaded after Claude Code's own retries",
}

// State is .factory/local/models.json.
type State struct {
	// Checked is the doctor's last check of each model, kept as the doctor wrote it.
	Checked  jsontext.Value      `json:"checked,omitzero"`
	Unusable map[string]Unusable `json:"unusable"`
	Changes  []Change            `json:"changes"`
	Rest     store.Rest          `json:"-"`
}

// Unusable is a model this machine found it cannot use, until when, and what found it out.
type Unusable struct {
	Code    string     `json:"code"`
	Why     string     `json:"why"`
	Since   string     `json:"since"`
	Until   string     `json:"until"`
	FoundBy string     `json:"found_by"`
	Rest    store.Rest `json:"-"`
}

// Change is one substitution that was made.
type Change struct {
	At    string     `json:"at"`
	Tier  *string    `json:"tier"`
	Asked string     `json:"asked"`
	Used  string     `json:"used"`
	Why   string     `json:"why"`
	Where string     `json:"where"`
	Rest  store.Rest `json:"-"`
}

// Stamp is this record's time form, "2026-12-04T09:15:02Z" (0.38.1 models.stamp).
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// Parse reads a time in Stamp's form only, as 0.38.1 models.parse does; ok false for anything else.
func Parse(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02T15:04:05Z", s)
	return t, err == nil
}

// Path is the record's place in a project.
func Path(project string) string { return store.In(project).Local("models.json") }

// Load is this machine's record; an unreadable one is empty.
func Load(project string) State {
	var s State
	if _, err := store.ReadOr(Path(project), &s); err != nil {
		s = State{}
	}
	if s.Unusable == nil {
		s.Unusable = map[string]Unusable{}
	}
	return s
}

// Update changes the record under its lock, keeping the last ChangesKept substitutions.
func Update(project string, change func(*State) error) error {
	var s State
	return store.Update(Path(project), &s, func(s *State) error {
		if s.Unusable == nil {
			s.Unusable = map[string]Unusable{}
		}
		if err := change(s); err != nil {
			return err
		}
		if n := len(s.Changes); n > ChangesKept {
			s.Changes = s.Changes[n-ChangesKept:]
		}
		return nil
	})
}

var familyREs = func() map[string]*regexp.Regexp {
	m := map[string]*regexp.Regexp{}
	for _, name := range Ladder {
		m[name] = regexp.MustCompile(`(^|[^a-z])` + name + `([^a-z]|$)`)
	}
	return m
}()

// Family is the ladder name a model belongs to: "fable" for "fable", "claude-fable-5" or "Fable"; "" when it names none.
func Family(model string) string {
	text := strings.ToLower(model)
	for _, name := range Ladder {
		if familyREs[name].MatchString(text) {
			return name
		}
	}
	return ""
}

// Configured is the project's model for a tier: `models.<tier>`, else the default.
func Configured(cfg *config.Config, tier string) string {
	m, d := cfg.Models, config.Default().Models
	pick := func(set, def string) string {
		if strings.TrimSpace(set) != "" {
			return set
		}
		return def
	}
	switch tier {
	case "planning":
		return pick(m.Planning, d.Planning)
	case "contracts":
		return pick(m.Contracts, d.Contracts)
	case "build":
		return pick(m.Build, d.Build)
	case "utility":
		return pick(m.Utility, d.Utility)
	case "verify":
		return pick(m.Verify, d.Verify)
	case "audit":
		return pick(m.Audit, d.Audit)
	case "review":
		return pick(m.Review, d.Review)
	}
	return ""
}

// ForRole is the model of an agent that is not a tier's ("verify", "audit", "review"): `models.<role>`, else its own
// default. The verifier, the readiness audit and the Low and Medium review seats keep their own, so moving the builder
// to another model changes no other agent.
func ForRole(cfg *config.Config, role string) string {
	switch role {
	case "verify", "audit", "review":
		return Configured(cfg, role)
	}
	return ""
}

// NamedIn is the one ladder model an error names, or "" when it names none or several.
func NamedIn(text string) string {
	text = strings.ToLower(text)
	found := ""
	for _, name := range Ladder {
		if familyREs[name].MatchString(text) {
			if found != "" {
				return ""
			}
			found = name
		}
	}
	return found
}

// Classify is the code and its sentence when the text says a model was refused or is not available; ok false otherwise.
func Classify(text string) (code, why string, ok bool) {
	for _, r := range refusals {
		if r.re.MatchString(text) {
			return r.code, Why[r.code], true
		}
	}
	return "", "", false
}

// UnusableNow is the models this machine found it cannot use and has not tried again yet, by ladder name.
func (s State) UnusableNow(now time.Time) map[string]Unusable {
	found := map[string]Unusable{}
	for name, e := range s.Unusable {
		if until, ok := Parse(e.Until); ok && slices.Contains(Ladder, name) && until.After(now) {
			found[name] = e
		}
	}
	return found
}

// Remember marks a model as not usable here for a while (hours 0: as long as its code says). nil for a model not on the
// ladder, which is left alone.
func (s *State) Remember(model, code, why, foundBy string, now time.Time, hours float64) *Unusable {
	name := Family(model)
	if name == "" {
		return nil
	}
	if hours <= 0 {
		hours = rememberHours[code]
		if hours == 0 {
			hours = 6
		}
	}
	e := Unusable{Code: code, Why: why, Since: Stamp(now), Until: Stamp(now.Add(time.Duration(hours * float64(time.Hour)))), FoundBy: foundBy}
	if s.Unusable == nil {
		s.Unusable = map[string]Unusable{}
	}
	s.Unusable[name] = e
	return &e
}

// Forget lets a model be asked again at once; false when it was not marked.
func (s *State) Forget(model string) bool {
	name := Family(model)
	if _, ok := s.Unusable[name]; !ok {
		return false
	}
	delete(s.Unusable, name)
	return true
}

// RecordChange appends one substitution that was made. tier "" is none.
func (s *State) RecordChange(tier, asked, used, why, where string, now time.Time) Change {
	c := Change{At: Stamp(now), Asked: asked, Used: used, Why: why, Where: where}
	if tier != "" {
		c.Tier = &tier
	}
	s.Changes = append(s.Changes, c)
	return c
}

// StepDown is the best model to use instead of model: the nearest below it on the ladder not in skip, else the nearest
// above. With knownGood not nil, only those count. "" when there is none, or model is not on the ladder.
func StepDown(model string, skip, knownGood []string) string {
	name := Family(model)
	if name == "" {
		return ""
	}
	at := slices.Index(Ladder, name)
	order := append([]string{}, Ladder[at+1:]...)
	for i := at - 1; i >= 0; i-- {
		order = append(order, Ladder[i])
	}
	for _, candidate := range order {
		if slices.Contains(skip, candidate) || knownGood != nil && !slices.Contains(knownGood, candidate) {
			continue
		}
		return candidate
	}
	return ""
}

// Chosen is the model a sub-agent starts on, and when this machine substituted it, what was asked and why.
type Chosen struct {
	Model string
	Tier  string // the tier it is for, "" for a role's or a seat's model
	Asked string // "" when nothing was substituted
	Why   string
	Until string
}

// Changed reports whether the model is another than the one asked for.
func (c Chosen) Changed() bool { return c.Asked != "" }

// Effective is the model to start a sub-agent on for model: model itself, unless this machine found it cannot be used
// now and a usable one is known.
func Effective(project, model, tier string, now time.Time) Chosen {
	chosen := Chosen{Model: model, Tier: tier}
	gone := Load(project).UnusableNow(now)
	name := Family(model)
	e, ok := gone[name]
	if name == "" || !ok {
		return chosen
	}
	skip := make([]string, 0, len(gone))
	for n := range gone {
		skip = append(skip, n)
	}
	instead := StepDown(model, skip, nil)
	if instead == "" {
		return chosen // nothing better is known: ask for the model as set, and let it answer for itself
	}
	return Chosen{Model: instead, Tier: tier, Asked: model, Why: e.Why, Until: e.Until}
}

// Summary is one sentence for the status when a tier runs on another model on this machine; "" when none does.
func Summary(project string, cfg *config.Config, now time.Time) string {
	var parts []string
	for _, tier := range Tiers {
		asked := Configured(cfg, tier)
		if c := Effective(project, asked, tier, now); c.Changed() {
			parts = append(parts, tier+" runs on "+c.Model+" instead of "+asked+" until "+c.Until+", because "+c.Why)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "On this machine " + strings.Join(parts, "; ") + ". .factory/config.json is unchanged; run the doctor with --models to check again sooner."
}

// ProbeCommand is the smallest honest question: one short reply, no MCP server, nothing else asked of it.
func ProbeCommand(claude, model string) []string {
	return []string{claude, "-p", ProbePrompt, "--model", model, "--output-format", "json", "--strict-mcp-config"}
}

// Answer is what one model said when asked: Usable true, false (with Code and Why), or nil when the answer says
// nothing about the model (not signed in, no network, an older Claude Code): "not checked".
type Answer struct {
	Usable *bool  `json:"usable"`
	Code   string `json:"code,omitzero"`
	Why    string `json:"why,omitzero"`
	// TimedOut says the model was stopped at the time limit without an answer. Not kept in the record.
	TimedOut bool `json:"-"`
}

// Probe asks one model one short question, with env as the program's whole environment.
func Probe(ctx context.Context, claude, model, dir string, env []string) Answer {
	res, err := proc.Run(ctx, proc.Cmd{Argv: ProbeCommand(claude, model), Dir: dir, Env: env, Timeout: ProbeTimeout})
	if err != nil {
		return Answer{Why: "Claude Code could not be started (" + err.Error() + ")"}
	}
	if res.TimedOut {
		// What it had printed when it was stopped is the only word on why it was still running.
		why := "it did not answer within 60 seconds"
		if said := strings.Join(strings.Fields(tail(res.Stderr+"\n"+res.Stdout, 300)), " "); said != "" {
			why += "; before it was stopped it printed: " + said
		}
		return Answer{Why: why, TimedOut: true}
	}
	var result map[string]jsontext.Value
	for _, line := range strings.Split(res.Stdout, "\n") {
		var event map[string]jsontext.Value
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		if _, ok := event["is_error"]; ok || string(event["type"]) == `"result"` {
			result = event
		}
	}
	yes, no := true, false
	if result != nil && res.Code == 0 && string(result["is_error"]) != "true" {
		return Answer{Usable: &yes}
	}
	if result != nil {
		var subtype string
		_ = json.Unmarshal(result["subtype"], &subtype)
		if strings.HasPrefix(subtype, "error_max_budget") {
			return Answer{Usable: &yes} // it answered; only the spending limit stopped it
		}
	}
	text := tail(res.Stdout, 2000) + "\n" + tail(res.Stderr, 2000)
	if result != nil {
		raw, _ := json.Marshal(result)
		text = string(raw) + "\n" + text
	}
	if code, why, ok := Classify(text); ok {
		return Answer{Usable: &no, Code: code, Why: why}
	}
	first := "no answer"
	source := res.Stderr
	if strings.TrimSpace(source) == "" {
		source = res.Stdout
	}
	for _, line := range strings.Split(source, "\n") {
		if strings.TrimSpace(line) != "" {
			first = strings.TrimSpace(line)
			break
		}
	}
	if r := []rune(first); len(r) > 120 {
		first = string(r[:120])
	}
	return Answer{Why: "its answer did not say whether the model can be used (" + first + ")"}
}

// ProbeAll asks several models at once, each name once; each has its own time limit.
func ProbeAll(names []string, ask func(name string) Answer) map[string]Answer {
	out := map[string]Answer{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			a := ask(name)
			mu.Lock()
			out[name] = a
			mu.Unlock()
		}(name)
	}
	wg.Wait()
	return out
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
