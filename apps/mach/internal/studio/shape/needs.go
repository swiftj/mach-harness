package shape

import (
	"context"
	"encoding/json/jsontext"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/work"
)

// What shaping and handing off need that this package cannot call directly: joining and bringing a project in
// (internal/studio/projects, which sits above this package and imports it), and two readers of the Factory's side
// (the shipped rules, the risk rule). The product memory (internal/studio/product) and the brief side
// (internal/studio/brief) sit below and are called directly. A need left nil refuses under NotJoined where a step
// needs it, or is read as the 0.38.1 area having nothing to say where that is what an empty area means.
// internal/studio/join_shape.go supplies them.

// NotJoined is the refusal code of a command that needs an area of MACH this program does not have joined yet.
const NotJoined = "not-joined"

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function this package calls.
type Needs struct {
	// Brief is the brief side's own needs: the slice checks this package asks of it (brief.Use) reach the shipped
	// rules, an import's records and shaping through them. A value, not a call: it is what Product Studio's join gave
	// the brief side.
	Brief brief.Needs

	// ---- joining and bringing a project in (internal/studio/projects) ----

	// Join is join.join as a refresh calls it: what GitHub holds (found) and this workspace lacks, taken in. Nil: nothing
	// is joined, and the refresh says nothing of it.
	Join func(c *cli.Call, found *Found, app bool) (jsontext.Value, error)
	// AfterJoin is what a join says of itself once the refresh after it is done (0.38.1: studio.refreshed's part for
	// joined): its words said again from what the refresh read, the note status carries written whole, and whether the
	// principles and technical needs came (refreshed is the refresh's answer). Nil: the join's answer as it is.
	AfterJoin func(c *cli.Call, joined jsontext.Value, refreshed Answer, app bool) (jsontext.Value, error)
	// BeforeReady is join.before_ready: a sentence said first when marking ready ("" for none), or a refusal.
	BeforeReady func(c *cli.Call, sliceID string, withoutMocks, app bool) (string, error)
	// SetAside is join.set_aside: the product manager's copy of a slice kept before GitHub's version is taken; restore
	// (join.restore) puts it back if taking it fails; where is the kept folder ("" when there was nothing to keep).
	SetAside func(c *cli.Call, sliceID string) (restore func() error, where string, err error)
	// ReservedNumbers is project_import.reserved_numbers: the numbers of one kind (IDEA, SLICE, EPIC, PP, TN) an
	// unfinished import holds.
	ReservedNumbers func(project, kind string) []int
	// RenamedHere is project_import.renamed_here: an import's records following a new number; the records changed.
	RenamedHere func(project, old, now, at string) ([]string, error)
	// RowsOnReopen is project_import.rows_on_reopen: principles that came with an import after the slice was marked
	// ready, written into its spec as Not assessed rows. The principles, and the rows as the answer carries them.
	RowsOnReopen func(project, sliceID string) (principles []string, rows jsontext.Value, err error)

	// ---- the Factory's side ----

	// Shipped is shipped.read: every shipped rule at the integration branch's local head, and its commit. Nil: none,
	// noted.
	Shipped func(ctx context.Context, project string) work.Shipped
	// RiskFor is the ticket station's scans.risk_for: the risk tier of a file in the project, and why.
	RiskFor func(ctx context.Context, project, file string) (tier, why string)
}

// ShippedRule is a rule that has shipped, as shaping reads it.
type ShippedRule struct {
	Rule    string  `json:"rule"`
	InForce bool    `json:"in_force"`
	EpicID  *string `json:"epic_id"`
	Path    string  `json:"-"` // the slice's spec on the integration branch
}

// BriefResult is a brief checked (shape.py brief_check): the checker's findings as rows, and the brief's model.
type BriefResult struct {
	Passes   bool              `json:"passes"`
	Errors   []string          `json:"errors"`
	Warnings []string          `json:"warnings"`
	Findings []FindingRow      `json:"findings"`
	Model    *brief.BriefModel `json:"model"`
}

// CaseResult is a case checked (shape.py case_report).
type CaseResult struct {
	Passes   bool            `json:"passes"`
	Errors   []string        `json:"errors"`
	Warnings []string        `json:"warnings"`
	Findings []FindingRow    `json:"findings"`
	Model    brief.CaseModel `json:"model"`
}

// FindingRow is one finding of the brief's or the case's checker (validate_brief.as_rows).
type FindingRow struct {
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Line     *int   `json:"line"`
	Message  string `json:"message"`
}

func findingRows(found []brief.Finding, app bool) ([]FindingRow, []string, []string, bool) {
	rows, errs, warns := []FindingRow{}, []string{}, []string{}
	for _, f := range found {
		r := FindingRow{Severity: f.Severity, Rule: f.Rule, Message: f.Message}
		if app {
			r.Message = appFinding(r.Message)
		}
		if f.Line != 0 {
			line := f.Line
			r.Line = &line
		}
		rows = append(rows, r)
		if f.Severity == "error" {
			errs = append(errs, r.Message)
		} else {
			warns = append(warns, r.Message)
		}
	}
	return rows, errs, warns, len(errs) == 0
}

// The checkers are shared with the terminal, so their findings name its commands and files; the app's words leave
// them out (studio.py app_finding).
var appFindingWords = [][2]string{
	{" to accept it (policy accept), or", " to accept it on the slice's Principles and policies page, or"},
	{" See references/spec-structure.md.", ""},
	{"--by names the owner who accepted it, as", "Name who accepted it as"},
	{"--reason is the owner's own words,", "The reason is the owner's own words,"},
}

func appFinding(message string) string {
	for _, w := range appFindingWords {
		message = strings.ReplaceAll(message, w[0], w[1])
	}
	return message
}

// briefCheck is validate_brief.analyze with its findings as rows.
func briefCheck(text string, shipped []ShippedRule, removed []string, app bool) BriefResult {
	states := make([]brief.ShippedRuleState, len(shipped))
	for i, r := range shipped {
		states[i] = brief.ShippedRuleState{Rule: r.Rule, InForce: r.InForce}
	}
	found, model := brief.Analyze(text, states, removed)
	rows, errs, warns, passes := findingRows(found, app)
	return BriefResult{Passes: passes, Errors: errs, Warnings: warns, Findings: rows, Model: &model}
}

// caseCheck is validate_brief.analyze_case with its findings as rows.
func caseCheck(text string, model *brief.BriefModel, app bool) CaseResult {
	found, c := brief.AnalyzeCase(text, model)
	rows, errs, warns, passes := findingRows(found, app)
	return CaseResult{Passes: passes, Errors: errs, Warnings: warns, Findings: rows, Model: c}
}
