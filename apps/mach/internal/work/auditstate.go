package work

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
)

// Whether the readiness audit's last report still lets building start, and if it must run again, why. Shared by the
// routing sheet, the build's start gate and the audit station.
//
// A Gold or Silver report stays good when the main branch moves: every build runs the project's tests before it starts
// and refuses if they fail. It is due again only when it is older than audit.max_age_days (30), or a build's tests
// failed before any change since it ran (.factory/audit-due.json), or a person asks. A Bronze report is due again as
// soon as the main branch has moved past the commit it ran at.

const defaultMaxAgeDays = 30

// AuditReport is the part of .factory/audit-report.json read here.
type AuditReport struct {
	Timestamp     string         `json:"timestamp"`
	Head          *string        `json:"head"`
	ReadinessTier *string        `json:"readiness_tier"`
	Blockers      jsontext.Value `json:"blockers"`
}

// AuditDue is .factory/audit-due.json: a reason to doubt the audit since it ran.
type AuditDue struct {
	At       string `json:"at"`
	Code     string `json:"code"`
	TicketID string `json:"ticket_id"`
	Words    string `json:"words"`
}

// AuditState is whether the audit lets building start: "off", "missing", "stale" (with why), "bronze" or "ok".
type AuditState struct {
	State       string         `json:"state"`
	Why         string         `json:"why,omitzero"` // stale: "bronze-moved", "too-old", "baseline-failed"; missing: "missing"
	Reason      string         `json:"reason,omitzero"`
	Tier        *string        `json:"tier,omitzero"`
	RanAt       *string        `json:"ran_at,omitzero"`
	RanAtCommit *string        `json:"ran_at_commit,omitzero"`
	Head        *string        `json:"head,omitzero"`
	Blockers    jsontext.Value `json:"blockers,omitzero"`
	Note        string         `json:"note,omitzero"`
}

func auditShort(commit *string) string {
	if commit == nil || *commit == "" {
		return "no commit"
	}
	return cut(*commit, 10)
}

func auditWhen(value string) (time.Time, bool) {
	if t, ok := store.Time(value); ok {
		return t, true
	}
	if t, err := time.Parse("2006-01-02T15:04:05.999999-07:00", value); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func number(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

// JudgeAudit is the rule itself on what was read: report nil when there is none, due nil when nothing doubted it.
func JudgeAudit(report *AuditReport, head string, due *AuditDue, limit float64, now time.Time) AuditState {
	if report == nil {
		return AuditState{State: "missing", Why: "missing", Reason: "There is no readiness audit report yet."}
	}
	tier := Val(report.ReadinessTier)
	facts := AuditState{Tier: report.ReadinessTier, RanAt: Str(report.Timestamp), RanAtCommit: report.Head, Head: Str(head)}
	if report.Timestamp == "" {
		facts.RanAt = nil
	}
	stale := func(why, words string) AuditState {
		s := facts
		s.State, s.Why, s.Reason = "stale", why, "The readiness audit must run again: "+words+"."
		return s
	}
	passing := tier == "Gold" || tier == "Silver"
	moved := Val(report.Head) != head
	if !passing && moved {
		shown := tier
		if shown == "" {
			shown = "Bronze"
		}
		return stale("bronze-moved", fmt.Sprintf("the repository is at %s and the main branch has moved since the audit ran at %s, so it may be hardened now",
			shown, auditShort(report.Head)))
	}
	ran, known := auditWhen(report.Timestamp)
	age := math.Inf(1)
	if known {
		age = now.Sub(ran).Seconds() / 86400
	}
	if age > limit {
		if !known {
			return stale("too-old", "the report does not say when it ran, so it is taken as too old")
		}
		return stale("too-old", fmt.Sprintf("it ran %d days ago, more than audit.max_age_days (%s) allows", int(age), number(limit)))
	}
	if due != nil {
		if doubted, ok := auditWhen(due.At); ok && (!known || doubted.After(ran)) {
			who := fmt.Sprintf(" (%s)", due.At)
			if due.TicketID != "" {
				who = fmt.Sprintf(" (%s, %s)", due.TicketID, due.At)
			}
			return stale("baseline-failed", "a build's tests failed before any change"+who+", after the audit ran, so the main branch may have broken since")
		}
	}
	result := facts
	result.State = "bronze"
	if passing {
		result.State = "ok"
	}
	result.Blockers = report.Blockers
	if len(result.Blockers) == 0 || string(result.Blockers) == "null" {
		result.Blockers = jsontext.Value("[]")
	}
	if moved {
		result.Note = fmt.Sprintf("The audit ran at %s on commit %s; the main branch has moved since, to %s. A %s audit stays good until it is %s days old "+
			"or a build's tests fail before any change.", report.Timestamp, auditShort(report.Head), auditShort(Str(head)), tier, number(limit))
	}
	return result
}

// MaxAgeDays is audit.max_age_days, or 30.
func MaxAgeDays(cfg *config.Config) float64 {
	if f, ok := restFloat(cfg.Audit.Rest, "max_age_days"); ok {
		if _, isBool := restBool(cfg.Audit.Rest, "max_age_days"); !isBool {
			return f
		}
	}
	return defaultMaxAgeDays
}

// Audit is whether the readiness audit lets building start in this project now.
func Audit(ctx context.Context, project string, cfg *config.Config, now time.Time) AuditState {
	if required, found := restBool(cfg.Build.Rest, "require_audit"); found && !required {
		return AuditState{State: "off"}
	}
	var report *AuditReport
	var r AuditReport
	if store.Read(filepath.Join(store.In(project).Factory(), "audit-report.json"), &r) == nil {
		report = &r
	}
	var due *AuditDue
	var d AuditDue
	if store.Read(filepath.Join(store.In(project).Factory(), "audit-due.json"), &d) == nil {
		due = &d
	}
	head, _ := gitx.At(project).Out(ctx, "rev-parse", "HEAD")
	return JudgeAudit(report, head, due, MaxAgeDays(cfg), now)
}

// MarkAuditDue records that a build's tests failed before any change since the audit: a reason to doubt it. The next
// audit clears it by running after it.
func MarkAuditDue(project, code, ticket, words string, now time.Time) error {
	return store.Write(filepath.Join(store.In(project).Factory(), "audit-due.json"), AuditDue{At: store.Stamp(now), Code: code, TicketID: ticket, Words: words})
}
