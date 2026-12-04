// Package auditstate is the intent station's audit_state.py (skills/intent/scripts/audit_state.py): whether the readiness
// audit's last report still lets building start, and if it must run again, why (State, Judge), and the record that a build's
// tests failed before any change (MarkDue). The answers and the file written are audit_state.py's exactly.
package auditstate

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mach/station/internal/claim"
	"mach/station/internal/pyjson"
)

const (
	Report            = ".factory/audit-report.json"
	Due               = ".factory/audit-due.json"
	DefaultMaxAgeDays = 30
)

var Passing = []string{"Gold", "Silver"}

// Now is datetime.now(timezone.utc); tests replace it.
var Now = func() time.Time { return time.Now().UTC() }

func now() time.Time { return Now().UTC().Truncate(time.Microsecond) }

func load(path string) any {
	raw, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(raw) {
		return nil
	}
	v, err := pyjson.Loads(raw)
	if err != nil {
		return nil
	}
	return v
}

// when is audit_state._when: datetime.fromisoformat(str(value)), naive taken as UTC.
func when(value any) (time.Time, bool) {
	return claim.FromISOFormat(pyjson.PyStr(value))
}

// Short is audit_state.short: a commit's first 10 characters, or "no commit".
func Short(commit any) string {
	if !pyjson.Truthy(commit) {
		return "no commit"
	}
	r := []rune(pyjson.PyStr(commit))
	if len(r) > 10 {
		r = r[:10]
	}
	return string(r)
}

// MaxAgeDays is audit_state.max_age_days: audit.max_age_days from the settings, or the one given, or 30.
func MaxAgeDays(config *pyjson.Map, given *float64) float64 {
	if given != nil {
		return *given
	}
	section := pyjson.Dict(config.Get("audit"))
	value := any(int64(DefaultMaxAgeDays))
	if section.Has("max_age_days") {
		value = section.Get("max_age_days")
	}
	if n, ok := pyjson.Number(value); ok {
		return n
	}
	return DefaultMaxAgeDays
}

func strip(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f
	})
}

// HeadOf is audit_state.head_of: what `git -C <root> rev-parse HEAD` prints, stripped, or nil.
func HeadOf(root string) any {
	cmd := exec.Command("git", "-C", root, "rev-parse", "HEAD")
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &strings.Builder{}
	if err := cmd.Run(); err != nil {
		if _, exited := err.(*exec.ExitError); !exited {
			return nil
		}
	}
	if head := strip(out.String()); head != "" {
		return head
	}
	return nil
}

// MarkDue is audit_state.mark_due: record that a build's tests failed before any change since the audit. Never fails.
func MarkDue(root, code, ticketID, words string) {
	path := filepath.Join(root, Due)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return
	}
	record := pyjson.M("at", now().Format("2006-01-02T15:04:05")+"+00:00", "code", code, "ticket_id", ticketID, "words", words)
	_ = os.WriteFile(path, []byte(pyjson.DumpsWith(record, pyjson.Options{Indent: 2, EnsureASCII: true})+"\n"), 0o666)
}

// formatG is Python's format(limit, "g").
func formatG(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	return strconv.FormatFloat(f, 'g', 6, 64)
}

func micros(a, b time.Time) int64 {
	return (a.Unix()-b.Unix())*1000000 + int64(a.Nanosecond()/1000-b.Nanosecond()/1000)
}

func passing(tier any) bool {
	s, ok := tier.(string)
	return ok && (s == "Gold" || s == "Silver")
}

// Judge is audit_state.judge: the rule itself, on what was read: missing, stale (with why and the words), bronze or ok.
// head is nil or the main branch's commit; now nil is the current time.
func Judge(report any, head any, due any, limit float64, at *time.Time) *pyjson.Map {
	rep := pyjson.Dict(report)
	if rep == nil {
		return pyjson.M("state", "missing", "why", "missing", "reason", "There is no readiness audit report yet.")
	}
	ran, hasRan := when(rep.Get("timestamp"))
	commit := rep.Get("head")
	tier := rep.Get("readiness_tier")
	facts := pyjson.M("tier", tier, "ran_at", rep.Get("timestamp"), "ran_at_commit", commit, "head", head)
	stale := func(why, words string) *pyjson.Map {
		return pyjson.M("state", "stale", "why", why, "reason", "The readiness audit must run again: "+words+".").Update(facts)
	}
	headStr, headIsStr := head.(string)
	commitStr, commitIsStr := commit.(string)
	moved := !(commit == nil && head == nil || commitIsStr && headIsStr && commitStr == headStr)
	if !passing(tier) && moved {
		name := "Bronze"
		if pyjson.Truthy(tier) {
			name = pyjson.PyStr(tier)
		}
		return stale("bronze-moved", fmt.Sprintf("the repository is at %s and the main branch has moved since the audit ran at %s, "+
			"so it may be hardened now", name, Short(commit)))
	}
	current := now()
	if at != nil {
		current = *at
	}
	age := math.Inf(1)
	if hasRan {
		age = float64(micros(current, ran)) / 1e6 / 86400
	}
	if age > limit {
		if !hasRan {
			return stale("too-old", "the report does not say when it ran, so it is taken as too old")
		}
		return stale("too-old", fmt.Sprintf("it ran %d days ago, more than audit.max_age_days (%s) allows", int64(math.Trunc(age)), formatG(limit)))
	}
	if dueMap := pyjson.Dict(due); dueMap != nil {
		if doubted, ok := when(dueMap.Get("at")); ok && (!hasRan || doubted.After(ran)) {
			who := fmt.Sprintf(" (%s)", pyjson.PyStr(dueMap.Get("at")))
			if pyjson.Truthy(dueMap.Get("ticket_id")) {
				who = fmt.Sprintf(" (%s, %s)", pyjson.PyStr(dueMap.Get("ticket_id")), pyjson.PyStr(dueMap.Get("at")))
			}
			return stale("baseline-failed", "a build's tests failed before any change"+who+", after the audit ran, so the main branch may have broken since")
		}
	}
	state := "bronze"
	if passing(tier) {
		state = "ok"
	}
	blockers := rep.Get("blockers")
	if !pyjson.Truthy(blockers) {
		blockers = []any{}
	}
	result := pyjson.M("state", state).Update(facts).Set("blockers", blockers)
	if moved {
		result.Set("note", fmt.Sprintf("The audit ran at %s on commit %s; the main branch has moved since, to %s. "+
			"A %s audit stays good until it is %s days old or a build's tests fail before any change.",
			pyjson.PyStr(rep.Get("timestamp")), Short(commit), Short(head), pyjson.PyStr(tier), formatG(limit)))
	}
	return result
}

// State is audit_state.state: whether the readiness audit lets building start: off, missing, stale (with why), bronze or ok.
func State(root string, config *pyjson.Map, at *time.Time) *pyjson.Map {
	section := pyjson.Dict(config.Get("build"))
	if v, ok := section.Get("require_audit").(bool); ok && !v {
		return pyjson.M("state", "off")
	}
	return Judge(load(filepath.Join(root, Report)), HeadOf(root), load(filepath.Join(root, Due)), MaxAgeDays(config, nil), at)
}
