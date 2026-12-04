package brief

import (
	"fmt"
	"strings"

	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// StartFields is the small-change record a slice starts with when the product manager asked for a small change: a fix
// names the shipped rule that is not holding, which inForce must say is in force on this computer's copy of the main
// branch; an adjustment names none. Shared by `slice new --small` and Shape's `idea apply --change` (shape_route.py
// small_fields). app words the refusals for Product Studio's app. 0.38.1: small_change.py start_fields.
func StartFields(app bool, change, rule string, inForce func(rule string) bool) (*product.Small, error) {
	say := func(terminal, forApp string) string {
		if app {
			return forApp
		}
		return terminal
	}
	switch change {
	case "adjustment":
		if strings.TrimSpace(rule) != "" {
			return nil, refusal.New(CodeSmallChange, say("An adjustment names no shipped rule (--rule is only for a fix).", "An adjustment names no shipped rule; only a fix does."))
		}
		return &product.Small{Change: "adjustment"}, nil
	case "fix":
	default:
		return nil, refusal.New(CodeSmallChange, say("Say which kind of small change this is: --change fix (a shipped rule is not holding) or --change adjustment "+
			"(wording, presentation, a default or a limit).", "Say which kind of small change this is: a fix (a shipped rule is not holding) or an adjustment "+
			"(wording, presentation, a default or a limit)."))
	}
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return nil, refusal.New(CodeSmallChange, say("A fix names the shipped rule that is not holding: --rule SLICE-NNN/FR-NN. Look it up in shipped_rules (slice resume).",
			"A fix names the shipped rule that is not holding, such as SLICE-003/FR-02."))
	}
	if !work.IsShippedRule(rule) {
		return nil, refusal.Newf(CodeSmallChange, "'%s' is not a shipped rule. Write it as SLICE-NNN/ and an INV-NN, FR-NN or RN, such as SLICE-003/FR-02.", work.Cut(rule, 60))
	}
	if inForce == nil || !inForce(rule) {
		return nil, refusal.New(CodeSmallChange, say(fmt.Sprintf("%s is not a shipped rule in force on this computer's copy of the main branch, so there is nothing to fix there. "+
			"Look the rule up in shipped_rules (slice resume), or start an adjustment.", rule),
			fmt.Sprintf("%s is not a shipped rule in force, so there is nothing to fix there. Look the rule up, or start an adjustment.", rule)))
	}
	return &product.Small{Change: "fix", ShippedRule: &rule}, nil
}
