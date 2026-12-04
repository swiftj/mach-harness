package work

import (
	"context"
	"fmt"
	"strings"

	"mach/internal/refusal"
	"mach/internal/slice"
)

// rulesCacheKey is where RulesChanged keeps what it read in a caller's cache.
const rulesCacheKey = "intent.rules_changed"

// RulesChanged is what this ticket's spec was answered under that has changed since: the product principles, the
// policy packs, and the shipped rules the spec names; at most one fixed line each, in that order (0.38.1 cell.py
// rules_changed). Advice only: nothing is restarted, blocked or routed differently. A check that cannot be made says
// so in its line rather than stopping the caller. It reads local files and Git only; GitHub is never asked. cache,
// kept by the caller for one command over many tickets, has each thing read once; nil reads afresh.
func RulesChanged(ctx context.Context, n Needs, t *Ticket, cell *Cell, cache map[string]any) []string {
	s := &station{n: n}
	cc, _ := cache[rulesCacheKey].(*changedCache)
	if cc == nil {
		cc = &changedCache{}
		if cache != nil {
			cache[rulesCacheKey] = cc
		}
	}
	var lines []string // nil when nothing changed: the answers leave the field out
	if line := s.principlesChanged(ctx, t, cell, cc); line != "" {
		lines = append(lines, line)
	}
	line, err := s.policiesChangedOr(ctx, t, cell, cc)
	if err != nil {
		line = fmt.Sprintf("Whether the policy packs changed since this spec answered them could not be checked (%s).", errorKind(err))
	}
	if line != "" {
		lines = append(lines, line)
	}
	if flag := s.shippedMoved(ctx, t, cell, cc); flag != nil {
		problems, _ := flag["problems"].([]slice.EffectProblem)
		checked := ""
		if cell.Shipped != nil {
			checked = Val(cell.Shipped.Commit)
		}
		if checked == "" {
			checked = "an unknown commit"
		}
		now, _ := flag["now"].(string)
		plural := "s"
		if len(problems) == 1 {
			plural = ""
		}
		lines = append(lines, fmt.Sprintf("A shipped rule this spec names is no longer in force on the main branch (%d row%s; checked at %s, now %s). "+
			"This work goes on as it was answered; it is flagged, not restarted.", len(problems), plural, cut(checked, 12), cut(now, 12)))
	}
	return lines
}

// errorKind is a short name for what kind of error stopped a check: the refusal's code, or the error's type.
func errorKind(err error) string {
	if r, ok := refusal.As(err); ok {
		return r.Code
	}
	name := fmt.Sprintf("%T", err)
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimPrefix(name, "*")
}
