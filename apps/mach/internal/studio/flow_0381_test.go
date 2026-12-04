package studio

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"mach/internal/studio/product"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape/tracker"
	"mach/internal/studio/studiotest"
	"mach/internal/testkit"
)

// A product memory MACH 0.38.1 wrote, carried on by `mach studio` alone, from where the product manager left it to a
// second project in another repository.
//
// The memory is `start`: a project started from nothing in 0.38.1 (its definition still a draft, PRD-01 imported,
// mapped, settled and applied into EPIC-001 with SLICE-005 and SLICE-006, an idea, a shipped spec of SLICE-001 in the
// project's own folder), with nothing on GitHub yet. It is the moment a person stops after the first session, so
// every step after it is one they take next; and as GitHub holds nothing of it, everything GitHub holds at the end was
// put there by mach.

// ledger is the hand-off ledger (issues.json) of a project, as far as this test reads it.
type ledger struct {
	Project *struct {
		Number int `json:"number"`
	} `json:"project"`
	Epics map[string]struct {
		Number int `json:"number"`
	} `json:"epics"`
	Slices map[string]struct {
		Number   int `json:"number"`
		Revision int `json:"revision"`
	} `json:"slices"`
	Principles setRecord `json:"principles"`
	Needs      setRecord `json:"needs"`
}

type setRecord struct {
	Saved *string `json:"saved"`
	Issue *int    `json:"issue"`
}

func ledgerOf(t *testing.T, p *testkit.Project) ledger {
	t.Helper()
	var l ledger
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/issues.json")), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func labelled(hub *tracker.Fake, label string) []int {
	var out []int
	for n, i := range hub.Issues {
		if i.HasLabel(label) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

const renewalsPRD = `# Renewals PRD

Members keep what they borrow a little longer.

## Renewing

A member renews a loan once, for one more week.
`

func TestA0381MemoryIsCarriedOnFromStartToASecondProject(t *testing.T) {
	t.Parallel()
	hub := studiotest.GitHub(t, "start")
	ada := studioWith(t, hub)
	studiotest.Memory(ada, "start")
	specOf := func(id, title string) string {
		return ".factory/studio/draft/specs/slices/" + id + "-" + strings.ToLower(strings.ReplaceAll(title, " ", "-")) + ".md"
	}

	// 1. The memory reads as 0.38.1 left it: the project, its epic, the slice the interview was on, and nothing on GitHub.
	status := ok(t, ada, "status")
	if status["current_slice"] != "SLICE-005" || len(hub.Issues) != 0 {
		t.Fatalf("status: current %v, %d issues", status["current_slice"], len(hub.Issues))
	}
	if checked := ok(t, ada, "validate"); checked["valid"] != true {
		t.Fatalf("validate: %v", checked)
	}

	// 2. A second PRD, brought in, mapped onto a new epic, settled and applied: one new slice made from it.
	ada.Write("renewals.md", renewalsPRD)
	if id := at(ok(t, ada, "prd", "import", ada.Path("renewals.md")), "prd", "prd_id"); id != "PRD-02" {
		t.Fatalf("prd import: %v", id)
	}
	ada.Write("renewals-map.json", `{"epics": [{"key": "E1", "title": "Renewals", "criteria": ["A member renews a loan once."]}],
		"slices": [{"key": "M1", "title": "Renew a loan", "scope": "One renewal of one loan.", "epic": "E1", "cites": ["5-7"]}]}`)
	if mapped := ok(t, ada, "prd", "map", "PRD-02", "--from", ada.Path("renewals-map.json")); mapped["recorded"] != true {
		t.Fatalf("prd map: %v", mapped)
	}
	ok(t, ada, "prd", "settle", "PRD-02", "--section", "1", "--as", "out-of-scope", "--reason", "The opening is background.")
	applied := ok(t, ada, "prd", "apply", "PRD-02")
	made := at(applied, "made").(obj)
	if strings.Join(anyStrings(made["epics"]), ",") != "EPIC-002" || strings.Join(anyStrings(made["slices"]), ",") != "SLICE-007" {
		t.Fatalf("prd apply: %v", made)
	}
	if w := workOrder(t, ada, "SLICE-007"); w.EpicID != "EPIC-002" || w.Source == nil || w.Source.PRDID != "PRD-02" {
		t.Fatalf("SLICE-007: %+v", w)
	}

	// 3. The interview on SLICE-005 resumes from PRD-01; its spec and why are written, the why naming the PRD it came
	// from, and the check passes it as ready for approval.
	resumed := ok(t, ada, "slice", "resume", "SLICE-005")
	whyLine, _ := at(resumed, "prd", "why_line").(string)
	if !strings.HasPrefix(whyLine, "- **PRD:** PRD-01 (sha256 ") {
		t.Fatalf("resume: %v", resumed["prd"])
	}
	written(t, ada, "SLICE-005", "Invite a teammate")
	intent := ".factory/studio/draft/product/intents/SLICE-005.md"
	ada.Write(intent, strings.Replace(ada.Read(intent), "- **Status:** Draft", whyLine+"\n- **Status:** Draft", 1))
	if checked := ok(t, ada, "slice", "check", "SLICE-005"); checked["ready"] != true || checked["status"] != product.ReadyForApproval {
		t.Fatalf("check: %v", checked)
	}

	// 4. A principle and a technical need, published to GitHub. A principle added after the spec was written is one
	// the spec must answer, so SLICE-005 answers it before it is checked again.
	ok(t, ada, "principle", "add", "--title", "Plain words", "--statement", "Every message SHALL use words a member knows.", "--reason", "Clarity.")
	if checked := ada.Mach("studio", "slice", "check", "SLICE-005"); !strings.Contains(checked.Stdout, "PP-01") {
		t.Fatalf("the new principle is not asked of SLICE-005: %s", checked.Stdout)
	}
	spec := specOf("SLICE-005", "Invite a teammate")
	ada.Write(spec, withPrinciples(ada.Read(spec), "- **PP-01** (revision 1): \"Every message SHALL use words a member knows.\" **Applies:** AC-01.\n"))
	ok(t, ada, "principle", "publish")
	ok(t, ada, "need", "add", "--kind", "people", "--statement", "About forty teams use it in its first year.", "--why", "It sets the size.")
	ok(t, ada, "need", "publish")
	if l := ledgerOf(t, ada); l.Principles.Issue == nil || hub.Issue(*l.Principles.Issue) == nil || l.Needs.Saved == nil || *l.Needs.Saved != "github" {
		t.Fatalf("the principles are not on GitHub: %+v", l.Principles)
	}

	// 5. SLICE-005 marked ready: handed to GitHub with its project and epic, labelled for the builders.
	ready := ok(t, ada, "slice", "ready", "SLICE-005")
	if ready["saved_to"] != "github" || at(ready, "slice", "status") != product.Approved {
		t.Fatalf("ready: %v", ready)
	}
	issue := int(ready["issue"].(float64))
	if i := hub.Issue(issue); i == nil || !i.HasLabel("mach:slice") || !i.HasLabel(tracker.Ready) || i.State != "open" {
		t.Fatalf("the slice's issue: %+v", hub.Issue(issue))
	}
	if len(labelled(hub, "mach:project")) != 1 || len(labelled(hub, "mach:epic")) != 1 || len(labelled(hub, "mach:slice")) != 1 {
		t.Fatalf("on GitHub: project %v, epics %v, slices %v", labelled(hub, "mach:project"), labelled(hub, "mach:epic"), labelled(hub, "mach:slice"))
	}
	if l := ledgerOf(t, ada); l.Slices["SLICE-005"].Number != issue || l.Slices["SLICE-005"].Revision != 1 {
		t.Fatalf("ledger: %+v", l.Slices)
	}

	// 6. Someone else, on a fresh clone, takes the project from GitHub, changes SLICE-005 and saves version 2. Ada's
	// refresh sees it, and she takes their version.
	ben := studioWith(t, hub)
	var joined projects.Joined
	ben.Mach("studio", "project", "join").OK().Into(&joined)
	if !joined.Joined || !joined.Taken.Project || len(joined.Taken.Slices) != 1 || joined.Taken.Slices[0].SliceID != "SLICE-005" {
		t.Fatalf("join: %+v", joined)
	}
	ok(t, ben, "slice", "reopen", "SLICE-005")
	ben.Write(spec, strings.Replace(ben.Read(spec), "## Assumptions\n\n", "## Assumptions\n\n- Admins read invitations the same day; found in docs/support-log.md.\n", 1))
	if again := ok(t, ben, "slice", "ready", "SLICE-005"); again["issue"] != ready["issue"] || again["revision"] != 2.0 {
		t.Fatalf("Ben's version: %v", again)
	}
	if refreshed := ok(t, ada, "refresh"); refreshed["refreshed"] != true {
		t.Fatalf("refresh: %v", refreshed)
	}
	if !strings.Contains(ada.Read(spec), "docs/support-log.md") {
		ok(t, ada, "reconcile", "SLICE-005", "--take", "theirs")
	}
	if !strings.Contains(ada.Read(spec), "docs/support-log.md") || workOrder(t, ada, "SLICE-005").Status != product.Approved {
		t.Fatalf("Ada does not hold version 2: %+v", workOrder(t, ada, "SLICE-005"))
	}
	if l := ledgerOf(t, ada); l.Slices["SLICE-005"].Revision != 2 {
		t.Fatalf("Ada's ledger: %+v", l.Slices["SLICE-005"])
	}

	// 7. The project exported: one file with both PRDs, the idea, the principles and needs, three slices; SLICE-005
	// was ready, at version 2.
	out, members := exported(t, ada)
	for kind, want := range map[string]int{"epics": 2, "slices": 3, "prds": 2, "ideas": 1, "principles": 1, "needs": 1} {
		if out.Counts[kind] != want {
			t.Fatalf("export counts: %v", out.Counts)
		}
	}
	facts := factsOf(t, members)
	if f := facts.Slices["SLICE-005"]; !f.WasReady || f.Revision == nil || *f.Revision != 2 || facts.Slices["SLICE-007"].WasReady {
		t.Fatalf("facts: %+v", facts.Slices)
	}

	// 8. Brought into another repository, with a GitHub of its own: the project as it was, every slice a draft; then
	// on the product manager's word, what was ready there is marked ready here, after the principles and needs.
	elsewhere := tracker.NewFake("acme/lending-desk", "quinn-pm")
	second := studioWith(t, elsewhere)
	var in projects.Imported
	second.Mach("studio", "project", "import", out.File).OK().Into(&in)
	if !in.Imported || in.Mode != "new" || in.IntoProject != "team-space" || in.Placed["slices"] != 3 || in.ReadyInSource.Count != 1 {
		t.Fatalf("import: %+v", in)
	}
	if w := workOrder(t, second, "SLICE-005"); w.Status == product.Approved || w.SpecSHA256 != nil {
		t.Fatalf("SLICE-005 is not a draft here: %+v", w)
	}
	if second.Read(spec) != ada.Read(spec) || len(elsewhere.Issues) != 0 {
		t.Fatal("the spec did not come as it was, or something was sent to GitHub")
	}
	var marked projects.ReadyAll
	second.Mach("studio", "project", "imports", "ready").OK().Into(&marked)
	if !marked.Complete || strings.Join(marked.PublishedFirst, ",") != "principles,needs" || len(marked.MarkedReady) != 1 || marked.MarkedReady[0].Slice != "SLICE-005" {
		t.Fatalf("imports ready: %+v", marked)
	}
	if w := workOrder(t, second, "SLICE-005"); w.Status != product.Approved {
		t.Fatalf("SLICE-005 here: %+v", w)
	}
	if got := labelled(elsewhere, "mach:slice"); len(got) != 1 || !elsewhere.Issue(got[0]).HasLabel(tracker.Ready) {
		t.Fatalf("the second GitHub's slices: %v", got)
	}
	if l := ledgerOf(t, second); l.Principles.Issue == nil || l.Needs.Saved == nil {
		t.Fatal("the principles were not published in the second repository")
	}
}
