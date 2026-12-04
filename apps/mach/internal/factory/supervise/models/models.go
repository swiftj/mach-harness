// Package models is which model each tier uses on this machine, and what MACH does when a model cannot be used.
//
// The tiers, their default models and the order MACH steps down in come from config (Default) and the ladder here.
// The project's choice stays in .factory/config.json under `models` and is never rewritten. What this machine has found
// out is kept beside it, machine-local, in .factory/local/models.json (the State record, which only this package
// writes):
//
//	{"checked": {...}, "unusable": {"fable": {"code", "why", "since", "until", "found_by"}},
//	 "changes": [{"at", "tier", "asked", "used", "why", "where"}]}
//
// A model in `unusable` is skipped until its `until` passes, so later runs do not rediscover it; after that it is tried
// again. Nothing here is guessed: a model is marked only when it was asked and refused, and `changes` lists only
// substitutions that were made.
package models

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"strings"
	"sync"
	"time"

	"mach/internal/config"
	"mach/internal/proc"
	"mach/internal/store"
)

// Tiers are the tiers a project names a model for, in the order status says them.
var Tiers = []string{"planning", "contracts", "build", "utility"}

// Ladder is every model MACH knows the place of, strongest first. A model that cannot be used gives way to the next
// one down that can.
var Ladder = []string{"fable", "opus", "sonnet", "haiku"}

// ChangesKept is how many substitutions models.json keeps.
const ChangesKept = 50

// rememberHours is how long a refusal is remembered before the model is tried again: credits and limits come back; a
// model this account cannot use at all does not soon; an overloaded model usually answers again within the hour.
var rememberHours = map[string]float64{"limit": 6, "not-found": 24 * 7, "overloaded": 1}

// ProbePrompt is the smallest honest question a model is asked.
const ProbePrompt = "Reply with the single word OK."

// ProbeTimeout is how long one model has to answer it.
const ProbeTimeout = 60 * time.Second

type refusalPattern struct {
	code string
	re   *regexp.Regexp
}

// Words in Claude Code's or the API's error that say why a model could not be used. Only the reason code and a fixed
// sentence are kept, never the error text itself.
var refusals = []refusalPattern{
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

var ladderRE = map[string]*regexp.Regexp{}

func init() {
	for _, name := range Ladder {
		ladderRE[name] = regexp.MustCompile(`(^|[^a-z])` + name + `([^a-z]|$)`)
	}
}

// Family is the ladder name a configured model belongs to: "fable" for "fable", "claude-fable-5" or "Fable"; "" when
// it names none of them.
func Family(model string) string {
	text := strings.ToLower(model)
	for _, name := range Ladder {
		if ladderRE[name].MatchString(text) {
			return name
		}
	}
	return ""
}

// NamedIn is the one ladder model an error names, or "" when it names none or several.
func NamedIn(text string) string {
	text = strings.ToLower(text)
	found := ""
	for _, name := range Ladder {
		if ladderRE[name].MatchString(text) {
			if found != "" {
				return ""
			}
			found = name
		}
	}
	return found
}

// Classify is (code, why) when the text says a model was refused or is not available; ("", "") otherwise.
func Classify(text string) (code, why string) {
	for _, p := range refusals {
		if p.re.MatchString(text) {
			return p.code, Why[p.code]
		}
	}
	return "", ""
}

// Configured is the project's model for a tier: its settings' `models`, else the default.
func Configured(cfg *config.Config, tier string) string {
	switch tier {
	case "planning":
		return cfg.Models.Planning
	case "contracts":
		return cfg.Models.Contracts
	case "build":
		return cfg.Models.Build
	case "utility":
		return cfg.Models.Utility
	}
	return ""
}

// Unusable is one model this machine found it cannot use.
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

// State is .factory/local/models.json.
type State struct {
	Checked  jsontext.Value       `json:"checked,omitzero"` // the doctor's check: its own shape, kept as written
	Unusable map[string]*Unusable `json:"unusable"`
	Changes  []Change             `json:"changes"`
	Rest     store.Rest           `json:"-"`
}

// Path is where this machine's record is.
func Path(project string) string { return store.In(project).Local("models.json") }

// Load reads the record; a missing or unreadable one is empty.
func Load(project string) *State {
	s := &State{}
	if store.Read(Path(project), s) != nil {
		s = &State{}
	}
	if s.Unusable == nil {
		s.Unusable = map[string]*Unusable{}
	}
	if s.Changes == nil {
		s.Changes = []Change{}
	}
	return s
}

// Save writes it, keeping the last ChangesKept changes.
func Save(project string, s *State) error {
	if len(s.Changes) > ChangesKept {
		s.Changes = s.Changes[len(s.Changes)-ChangesKept:]
	}
	return store.Write(Path(project), s)
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// UnusableNow is the models this machine found it cannot use and has not yet tried again, by ladder name.
func (s *State) UnusableNow(now time.Time) map[string]*Unusable {
	found := map[string]*Unusable{}
	for name, e := range s.Unusable {
		if e == nil {
			continue
		}
		if until, ok := store.Time(e.Until); ok && until.After(now) && Family(name) == name {
			found[name] = e
		}
	}
	return found
}

// Remember marks a model as not usable here for a bounded time, in s (the caller saves). Nil for a model not on the
// ladder.
func (s *State) Remember(model, code, why, foundBy string, now time.Time) *Unusable {
	name := Family(model)
	if name == "" {
		return nil
	}
	hours, ok := rememberHours[code]
	if !ok {
		hours = 6
	}
	e := &Unusable{Code: code, Why: why, Since: stamp(now), Until: stamp(now.Add(time.Duration(hours * float64(time.Hour)))), FoundBy: foundBy}
	s.Unusable[name] = e
	return e
}

// Forget takes a model off the list; false when it was not on it.
func (s *State) Forget(model string) bool {
	name := Family(model)
	if _, ok := s.Unusable[name]; !ok {
		return false
	}
	delete(s.Unusable, name)
	return true
}

// RecordChange appends one substitution that was made. Never called for one that was not.
func (s *State) RecordChange(tier, asked, used, why, where string, now time.Time) Change {
	c := Change{At: stamp(now), Asked: asked, Used: used, Why: why, Where: where}
	if tier != "" {
		c.Tier = &tier
	}
	s.Changes = append(s.Changes, c)
	return c
}

// StepDown is the best model to use instead of model: the nearest one below it on the ladder that is not in skip,
// else the nearest above it. "" when there is none, or model is not on the ladder.
func StepDown(model string, skip map[string]bool) string {
	name := Family(model)
	if name == "" {
		return ""
	}
	at := 0
	for i, n := range Ladder {
		if n == name {
			at = i
		}
	}
	order := append([]string{}, Ladder[at+1:]...)
	for i := at - 1; i >= 0; i-- {
		order = append(order, Ladder[i])
	}
	for _, candidate := range order {
		if !skip[candidate] {
			return candidate
		}
	}
	return ""
}

// Substitute is why the model a step starts on differs from the one asked for.
type Substitute struct {
	Asked string `json:"asked"`
	Used  string `json:"used"`
	Why   string `json:"why"`
	Until string `json:"until"`
}

// Effective is the model to start a sub-agent on, and why it differs from model (nil when it does not).
func Effective(project, model string, now time.Time) (string, *Substitute) {
	gone := Load(project).UnusableNow(now)
	name := Family(model)
	if name == "" || gone[name] == nil {
		return model, nil
	}
	skip := map[string]bool{}
	for n := range gone {
		skip[n] = true
	}
	instead := StepDown(model, skip)
	if instead == "" {
		return model, nil // nothing better is known: ask for the model as set, and let it answer for itself
	}
	return instead, &Substitute{Asked: model, Used: instead, Why: gone[name].Why, Until: gone[name].Until}
}

// Summary is one plain sentence for status when a tier runs on another model on this machine; "" when none does.
func Summary(project string, cfg *config.Config, now time.Time) string {
	var parts []string
	for _, tier := range Tiers {
		asked := Configured(cfg, tier)
		used, change := Effective(project, asked, now)
		if change != nil {
			parts = append(parts, tier+" runs on "+used+" instead of "+asked+" until "+change.Until+", because "+change.Why)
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
}

// Probe asks one model one short question, with env as the program's whole environment.
func Probe(ctx context.Context, claude, model, dir string, env []string) Answer {
	res, err := proc.Run(ctx, proc.Cmd{Argv: ProbeCommand(claude, model), Dir: dir, Env: env, Timeout: ProbeTimeout})
	if err != nil {
		return Answer{Why: "Claude Code could not be started (" + err.Error() + ")"}
	}
	if res.TimedOut {
		return Answer{Why: "it did not answer within 60 seconds"}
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
	if code, why := Classify(text); code != "" {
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
	if len(first) > 120 {
		first = first[:120]
	}
	return Answer{Why: "its answer did not say whether the model can be used (" + first + ")"}
}

// ProbeAll asks several models at once; each has its own time limit.
func ProbeAll(ctx context.Context, names []string, ask func(name string) Answer) map[string]Answer {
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
