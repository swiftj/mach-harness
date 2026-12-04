package brief

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// A small change (M18, the Product Studio half). A slice started with `slice new --small` is of kind small: the short
// interview and the same spec, validator and gates as any slice. Whether it is still small is the intent station's rule
// (work.JudgeSpec), never a person's or a model's: `slice check` and `slice ready` apply it, and a slice a rule says is not
// small is widened by the check itself, with the rule's fixed sentence. It is never refused for its size and never
// trimmed. 0.38.1: small_change.py.

// Refusal codes of a small change.
const (
	CodeSmallChange = "small-change-invalid" // the kind, change or rule of a small change cannot be used
	CodeNotSmall    = "not-small"            // widen on a slice that is not a small change
	CodeWidened     = "already-widened"
)

// SmallView is what a report says about a small change: its kind, whether it is still on the light path, and when
// widened, why.
type SmallView struct {
	Kind        string           `json:"kind"`
	Change      *string          `json:"change"`
	ShippedRule *string          `json:"shipped_rule"`
	LightPath   bool             `json:"light_path"`
	Widened     *product.Widened `json:"widened"`
	Verdict     *work.Verdict    `json:"verdict,omitzero"`
	Note        string           `json:"note,omitzero"`
	WidenedNow  bool             `json:"widened_now,omitzero"`
	// For the interview (slice resume) only.
	Limits         *work.Limits      `json:"limits,omitzero"`
	SettingsNotes  []string          `json:"settings_notes,omitzero"`
	Method         string            `json:"method,omitzero"`
	QuestionsWords string            `json:"questions_sentence,omitzero"`
	Rules          map[string]string `json:"rules,omitzero"`
}

func smallBase(s *product.Slice) *SmallView {
	v := &SmallView{Kind: product.KindSmall, LightPath: s.Widened == nil, Widened: s.Widened}
	if s.Small != nil {
		change := s.Small.Change
		v.Change, v.ShippedRule = &change, s.Small.ShippedRule
	}
	if s.Widened != nil {
		v.Note = fmt.Sprintf("This small change is a full slice now: %s The interview carries on in full, with every answer kept.", s.Widened.Reason)
	}
	return v
}

// smallView is the view of a small change; with judge and a model, the verdict on a slice still on the light path.
func (e *env) smallView(s *product.Slice, model *slice.Model, text, risk string, judge bool) (*SmallView, error) {
	v := smallBase(s)
	if judge && s.Widened == nil && model != nil {
		verdict, err := e.judgeSmall(s, model, text, risk)
		if err != nil {
			return nil, err
		}
		v.Verdict = &verdict
	}
	return v, nil
}

// judgeSmall is the spec's rules of a small change for this slice: its spec, its one epic, its why's risk tier, its
// dependencies.
func (e *env) judgeSmall(s *product.Slice, model *slice.Model, text, risk string) (work.Verdict, error) {
	limits, _ := work.SmallLimits(e.config())
	data, err := json.Marshal(model)
	if err != nil {
		return work.Verdict{}, err
	}
	var m work.SpecModel
	if err := store.Unmarshal(data, &m); err != nil {
		return work.Verdict{}, err
	}
	depends := append([]string{}, s.Dependencies...)
	if len(depends) > 0 && e.n.Import.WaitingOn != nil {
		// M21: a small change brought in waits for the slices that came with it and had shipped there; they ship here first.
		waiting := e.n.Import.WaitingOn(e.m.Project, s.SliceID, e.shippedIDs())
		depends = slices.DeleteFunc(depends, func(d string) bool { return slices.Contains(waiting, d) })
	}
	var shippedSlices []string
	for _, r := range e.shipped().Rules {
		if head, _, ok := strings.Cut(r.Rule, "/"); ok && !slices.Contains(shippedSlices, head) {
			shippedSlices = append(shippedSlices, head)
		}
	}
	return work.JudgeSpec(&m, text, work.SmallFacts{Epics: []string{s.EpicID}, Risks: []string{risk}, DependsOn: depends,
		ShippedSlices: shippedSlices}, limits), nil
}

// startSmall is the fields a slice starts with when the product manager asked for a small change. A fix names the
// shipped rule that is not holding, which must be in force on this computer's copy of the main branch.
func (e *env) startSmall() (*product.Small, error) {
	return e.smallStart(e.o.Small, e.o.Change, e.o.Rule)
}

func (e *env) smallStart(small bool, change, rule text) (*product.Small, error) {
	if !small {
		if change.set || rule.set {
			return nil, refusal.New(CodeSmallChange, e.say("--change and --rule describe a small change; add --small.", "Only a small change has a kind and a shipped rule."))
		}
		return nil, nil
	}
	switch change.v {
	case "adjustment":
		if strings.TrimSpace(rule.v) != "" {
			return nil, refusal.New(CodeSmallChange, e.say("An adjustment names no shipped rule (--rule is only for a fix).", "An adjustment names no shipped rule; only a fix does."))
		}
		return &product.Small{Change: "adjustment"}, nil
	case "fix":
	default:
		return nil, refusal.New(CodeSmallChange, e.say("Say which kind of small change this is: --change fix (a shipped rule is not holding) or --change adjustment "+
			"(wording, presentation, a default or a limit).", "Say which kind of small change this is: a fix (a shipped rule is not holding) or an adjustment "+
			"(wording, presentation, a default or a limit)."))
	}
	named := strings.TrimSpace(rule.v)
	if named == "" {
		return nil, refusal.New(CodeSmallChange, e.say("A fix names the shipped rule that is not holding: --rule SLICE-NNN/FR-NN. Look it up in shipped_rules (slice resume).",
			"A fix names the shipped rule that is not holding, such as SLICE-003/FR-02."))
	}
	if !work.IsShippedRule(named) {
		return nil, refusal.Newf(CodeSmallChange, "'%s' is not a shipped rule. Write it as SLICE-NNN/ and an INV-NN, FR-NN or RN, such as SLICE-003/FR-02.", cutText(named, 60))
	}
	inForce := false
	for _, r := range e.shipped().InForce {
		inForce = inForce || r.Rule == named
	}
	if !inForce {
		return nil, refusal.New(CodeSmallChange, e.say(fmt.Sprintf("%s is not a shipped rule in force on this computer's copy of the main branch, so there is nothing to fix there. "+
			"Look the rule up in shipped_rules (slice resume), or start an adjustment.", named),
			fmt.Sprintf("%s is not a shipped rule in force, so there is nothing to fix there. Look the rule up, or start an adjustment.", named)))
	}
	return &product.Small{Change: "fix", ShippedRule: &named}, nil
}

// widenIfNeeded: at `slice check` and `slice ready`, a slice on the light path that a rule says is not small is widened
// by the check, with the rule's fixed sentence as the reason. Never a refusal; nothing in the spec or the why changes.
func (e *env) widenIfNeeded(s *product.Slice, result *Check) {
	v := result.SmallChange
	if v == nil || s.Widened != nil || v.Verdict == nil || v.Verdict.Small {
		return
	}
	s.Widened = &product.Widened{At: e.now(), Reason: v.Verdict.Sentence, Rule: v.Verdict.Rule}
	view := smallBase(s)
	view.WidenedNow = true
	result.SmallChange = view
}

// smallResume is the interview's field: which method to follow, the limits, and the words for leaving the path.
func (e *env) smallResume(s *product.Slice, check *Check) *SmallView {
	if s.Kind != product.KindSmall {
		return nil
	}
	limits, notes := work.SmallLimits(e.config())
	v := smallBase(s)
	if check != nil && check.SmallChange != nil && s.Widened == nil {
		v.Verdict = check.SmallChange.Verdict
	}
	v.Limits, v.SettingsNotes = &limits, notes
	if s.Widened == nil {
		v.Method = skillFile(e.c.Project, "intent", "references", "small-change.md")
		v.QuestionsWords = work.SmallSentenceOf("questions", limits)
		v.Rules = map[string]string{}
		for _, rule := range append(append([]string{}, work.SpecRules...), "questions") {
			v.Rules[rule] = work.SmallSentenceOf(rule, limits)
		}
		v.Note = fmt.Sprintf("A small change: follow the short interview in small-change.md. Ask at most %d yes-or-no questions. "+
			"When an answer or a check shows it is not small, it becomes a full slice: never trim the change to keep it small.", limits.Questions)
	} else {
		v.Method = skillFile(e.c.Project, "intent", "references", "interview-method.md")
	}
	return v
}

// smallStatus is a status row's kind and, when it left the light path, why.
func smallStatus(s *product.Slice) jsontext.Value {
	if s.Kind != product.KindSmall {
		return nil
	}
	var change, rule any
	if s.Small != nil {
		change, rule = s.Small.Change, s.Small.ShippedRule
	}
	data, _ := json.Marshal(map[string]any{"change": change, "shipped_rule": rule, "light_path": s.Widened == nil, "widened": s.Widened})
	return data
}

func cmdSliceWiden(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	id := e.c.Arg(0)
	o := e.o
	if o.Why.set == o.ByRule.set {
		return nil, refusal.New(CodeSmallChange, e.say("Give the product manager's reason (--why) or the rule that does not hold (--by-rule), one of them.",
			"Give the reason, in your words."))
	}
	var s *product.Slice
	err := e.m.Commit("Widening "+id, func(tx *product.Tx) error {
		var err error
		if s, err = e.m.EditableSlice(id); err != nil {
			return err
		}
		if s.Kind != product.KindSmall {
			return refusal.Newf(CodeNotSmall, "%s is not a small change, so it is already a full slice.", id)
		}
		if s.Widened != nil {
			return refusal.Newf(CodeWidened, "%s is already a full slice (%s): %s", id, s.Widened.At, s.Widened.Reason)
		}
		if o.ByRule.set {
			if !slices.Contains(work.SmallRules, o.ByRule.v) {
				return refusal.Newf(CodeSmallChange, "'%s' is not a rule for a small change. The rules are: %s.", cutText(o.ByRule.v, 40), strings.Join(work.SmallRules, ", "))
			}
			limits, _ := work.SmallLimits(e.config())
			v := work.VerdictOf([]string{o.ByRule.v}, limits)
			s.Widened = &product.Widened{At: e.now(), Reason: v.Sentence, Rule: v.Rule}
		} else {
			why := strings.Join(strings.Fields(o.Why.v), " ")
			if why == "" {
				return refusal.New(CodeSmallChange, e.say("Give the reason in the product manager's words (--why).", "Give the reason, in your words."))
			}
			s.Widened = &product.Widened{At: e.now(), Reason: why}
		}
		return tx.PutSlice(s)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"widened": true, "slice": s, "small_change": e.smallResume(s, nil), "factory_authorized": false,
		"note": "It is a full slice now: the interview carries on in full, with every answer kept. Nothing in its spec or why was changed."}, nil
}
