package work

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/slice"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_mach_product_principles.py::EngineerPathTest: the engineer's ticket reads the published principles (intent
// principles) and its spec is held to them (intent validate). Where the principles come from is the ticket station's
// principles check or the committed ready folder, joined in internal/joined (joined.Principles); here a stand-in
// follows that contract: the GitHub answer is given, the folder is read from Git at HEAD and checked by
// rules.PrinciplesFolderCheck, as joined.Principles does. The spec is checked by the real validator (slice.Analyze).

const (
	enginePrinciple    = "A published version MUST NOT be edited in place."
	principlesSpecName = "SLICE-001-invite-teammate-by-email.md"
)

// principlesProject is a project whose mach runs the intent station with the real spec validator and a principles
// stand-in answering *github when it is set, else the committed folder. LOCAL-001 is open.
func principlesProject(t *testing.T, github **PublishedPrinciples) (*testkit.Project, map[string]any) {
	t.Helper()
	n := standIns()
	n.CheckSpec = func(_ context.Context, in SpecInput) ([]Finding, jsontext.Value, error) {
		findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
			Shipped: in.Shipped, Policies: in.Packs})
		data, err := json.Marshal(model, json.Deterministic(true))
		return findings, data, err
	}
	n.Principles = func(c *cli.Call) PublishedPrinciples {
		if *github != nil {
			return **github
		}
		found := PublishedPrinciples{Tried: []string{"GitHub: no project issue."}}
		res, err := gitx.At(c.Project).Run(c, "show", "HEAD:"+folderPrinciples)
		if err != nil || !res.OK() {
			found.Tried = append(found.Tried, "Folder: "+folderPrinciples+" is not committed in the project's own folder.")
			return found
		}
		checked := rules.PrinciplesFolderCheck(jsontext.Value(res.Stdout))
		if checked.State != "accepted" {
			found.Tried = append(found.Tried, "Folder: "+checked.Reason)
			return found
		}
		return PublishedPrinciples{Source: "folder", Revision: checked.Revision, SHA256: checked.SHA256, Principles: checked.Principles, Tried: found.Tried}
	}
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	return p, answerOf(p.Mach("intent", "open", "LOCAL-001"))
}

func principleRecord(statement string) []rules.Principle {
	return []rules.Principle{{ID: "PP-01", Title: "Versions stay as published", Statement: statement, Reason: "Readers rely on what they saw.",
		Status: "active", Revision: 1}}
}

// writePrinciplesSpec writes the spec into the ticket's specs folder and returns it as validate names it.
func writePrinciplesSpec(t *testing.T, info map[string]any, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(info["specs_dir"].(string), principlesSpecName), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return "specs/slices/" + principlesSpecName
}

func validSpec(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../slice/testdata/SLICE-001-invite-teammate.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// answering is the spec with a Principles section answering PP-01, where the template puts it.
func answering(spec string) string {
	row := fmt.Sprintf("- **PP-01** (revision 1): %q **Applies:** INV-02, AC-01.", enginePrinciple)
	return strings.Replace(spec, "## Dependencies and permissions", "## Principles\n\n"+row+"\n\n## Dependencies and permissions", 1)
}

func TestPublishedPrinciplesAreReadAndTheSpecMustAnswerThem(t *testing.T) {
	t.Parallel()
	items := principleRecord(enginePrinciple)
	revision, sha, repo, by, issue := 1, rules.PrinciplesSHA256(items), "acme/team-space", "ada-pm", int64(3)
	github := &PublishedPrinciples{Source: "github", Issue: &issue, Repository: &repo, Revision: &revision, SHA256: &sha, ApprovedBy: &by, Principles: items}
	p, info := principlesProject(t, &github)
	shown := answerOf(p.Mach("intent", "principles", "LOCAL-001"))["principles"].(map[string]any)
	active := shown["active"].([]any)
	if shown["source"] != "github" || len(active) != 1 || active[0].(map[string]any)["id"] != "PP-01" {
		t.Fatalf("%v", shown)
	}
	spec := writePrinciplesSpec(t, info, validSpec(t))
	msg, _ := p.Mach("intent", "validate", "LOCAL-001", "--spec", spec).Refused("spec-invalid")
	if !strings.Contains(msg, "[principle-unanswered]") {
		t.Error(msg)
	}
	writePrinciplesSpec(t, info, answering(validSpec(t)))
	p.Mach("intent", "validate", "LOCAL-001", "--spec", spec).OK()
}

func TestTheCommittedPrinciplesFolderIsReadWhenGitHubHasNone(t *testing.T) {
	t.Parallel()
	var github *PublishedPrinciples
	p, info := principlesProject(t, &github)
	items := principleRecord(enginePrinciple)
	record := map[string]any{"schema_version": 1, "revision": 1, "sha256": rules.PrinciplesSHA256(items), "principles": items}
	p.Record(folderPrinciples, record)
	p.Commit("Principles")
	shown := answerOf(p.Mach("intent", "principles", "LOCAL-001"))["principles"].(map[string]any)
	if shown["source"] != "folder" || shown["revision"] != float64(1) {
		t.Fatalf("%v", shown)
	}
	var kept struct {
		Source string `json:"source"`
		SHA256 string `json:"sha256"`
	}
	data, err := os.ReadFile(filepath.Join(info["cell_dir"].(string), "principles.json"))
	if err != nil || json.Unmarshal(data, &kept) != nil || kept.Source != "folder" || kept.SHA256 != record["sha256"] {
		t.Fatalf("the ticket's copy: %s (%v)", data, err)
	}
	// Changed after it was approved: its SHA-256 no longer matches, and nothing is read.
	record["principles"] = principleRecord("A published version MAY be edited in place.")
	p.Record(folderPrinciples, record)
	p.Commit("Tampered")
	got := answerOf(p.Mach("intent", "principles", "LOCAL-001"))
	if got["principles"] != nil {
		t.Errorf("a tampered folder is read: %v", got)
	}
	if tried := fmt.Sprint(got["tried"]); !strings.Contains(tried, "SHA-256 does not match") {
		t.Errorf("tried: %s", tried)
	}
}

func TestSeveralProjectIssuesStopGroomingAndNameThem(t *testing.T) {
	t.Parallel()
	github := &PublishedPrinciples{Several: []int{3, 9}}
	p, info := principlesProject(t, &github)
	sentence := "This repository has more than one open project issue (#3 and #9), so MACH cannot tell which one holds the product " +
		"principles, and grooming stops here rather than go on without them: a person closes the one that should not be there, then " +
		"grooming carries on."
	if msg, _ := p.Mach("intent", "principles", "LOCAL-001").Refused("several-projects"); msg != sentence {
		t.Errorf("%q", msg)
	}
	if _, err := os.Lstat(filepath.Join(info["cell_dir"].(string), "principles.json")); err == nil {
		t.Error("no principles are kept while it cannot tell which issue holds them")
	}
	spec := writePrinciplesSpec(t, info, validSpec(t))
	if msg, _ := p.Mach("intent", "validate", "LOCAL-001", "--spec", spec).Refused("several-projects"); msg != sentence {
		t.Errorf("never checked as if there were no principles: %q", msg)
	}
	// A person closes the second: grooming carries on with the principles.
	items := principleRecord(enginePrinciple)
	revision, sha, by, issue := 1, rules.PrinciplesSHA256(items), "ada-pm", int64(3)
	github = &PublishedPrinciples{Source: "github", Issue: &issue, Revision: &revision, SHA256: &sha, ApprovedBy: &by, Principles: items}
	active := answerOf(p.Mach("intent", "principles", "LOCAL-001"))["principles"].(map[string]any)["active"].([]any)
	if len(active) != 1 || active[0].(map[string]any)["id"] != "PP-01" {
		t.Fatalf("%v", active)
	}
	msg, _ := p.Mach("intent", "validate", "LOCAL-001", "--spec", spec).Refused("spec-invalid")
	if !strings.Contains(msg, "[principle-unanswered]") {
		t.Error(msg)
	}
}

func TestNoReadablePrinciplesMeansNoSectionSaidOnce(t *testing.T) {
	t.Parallel()
	var github *PublishedPrinciples
	p, info := principlesProject(t, &github)
	got := answerOf(p.Mach("intent", "principles", "LOCAL-001"))
	if got["principles"] != nil || !strings.Contains(fmt.Sprint(got["note"]), "no Principles section") {
		t.Fatalf("%v", got)
	}
	if _, err := os.Lstat(filepath.Join(info["cell_dir"].(string), "principles.json")); err == nil {
		t.Error("nothing is kept when nothing was read")
	}
	p.Mach("intent", "validate", "LOCAL-001", "--spec", writePrinciplesSpec(t, info, validSpec(t))).OK()
}
