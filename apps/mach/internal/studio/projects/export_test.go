package projects

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/studio/projects/archive"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// sourceFrom0381 lays the workspace 0.38.1 exported (the archive's members) out as a project's draft, with the
// hand-off ledger's approval hashes for the two slices that were ready and the resume note in the session: the
// same project, as it stood on the computer it was exported from.
func sourceFrom0381(t *testing.T, p *testkit.Project) map[string][]byte {
	t.Helper()
	_, members, _, err := archive.Default().Read(archive0381)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range members {
		if rel, ok := strings.CutPrefix(name, "workspace/"); ok {
			p.Write(".factory/studio/draft/"+rel, string(data))
		}
	}
	slices := obj{}
	for _, id := range []string{"SLICE-001", "SLICE-002"} {
		spec := string(members["workspace/specs/slices/"+id+"-invite-teammate.md"])
		why := string(members["workspace/product/intents/"+id+".md"])
		slices[id] = obj{"number": float64(number(id) + 10), "revision": 1.0, "spec_sha256": rules.SHA256Hex(spec), "why_sha256": rules.SHA256Hex(why),
			"saved": "github", "base_revision": 1.0}
	}
	p.Write(".factory/studio/issues.json", string(canonical(obj{"schema_version": 1, "slices": slices, "epics": obj{},
		"order": obj{"EPIC-001": obj{"slices": []any{"SLICE-001", "SLICE-002"}}}})))
	p.Write(".factory/studio/session.json", string(canonical(obj{"notes": obj{"SLICE-003": obj{"note": "Stopped at the second question."}}})))
	return members
}

// Exported here, the project 0.38.1 exported comes out as the same members under the same names, each record and
// text the same bytes, and the same facts (but for when GitHub was last read, which this computer never did).
func TestTheSameProjectExportsAs0381ExportedIt(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	want := sourceFrom0381(t, p)
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	_, got, _, err := archive.Default().Read(done.File)
	if err != nil {
		t.Fatal(err)
	}
	names := func(m map[string][]byte) string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return strings.Join(out, "\n")
	}
	if names(got) != names(want) {
		t.Fatalf("members:\n%s\n0.38.1:\n%s", names(got), names(want))
	}
	for name := range want {
		if name == archive.FactsName {
			continue
		}
		if !bytes.Equal(got[name], want[name]) {
			t.Errorf("%s differs:\n%s\n0.38.1:\n%s", name, got[name], want[name])
		}
	}
	factsGot, _ := decode(got[archive.FactsName])
	factsWant, _ := decode(want[archive.FactsName])
	delete(factsGot, "last_read_github_at")
	delete(factsWant, "last_read_github_at")
	if !equalJSON(factsGot, factsWant) {
		t.Fatalf("facts:\n%s\n0.38.1:\n%s", canonical(factsGot), canonical(factsWant))
	}
	if !strings.HasPrefix(filepath.Base(done.File), "mach-project-lending-") || filepath.Dir(done.File) != p.Path(".factory/studio/export") ||
		done.Counts["slices"] != 3 || done.Counts["principles"] != 1 || done.Note != exportNote {
		t.Fatalf("answer: %+v", done)
	}
	if strings.Join(done.FromHere.IDs, ",") != "project,principles,EPIC-001,EPIC-002,SLICE-001,SLICE-002,SLICE-003" {
		t.Fatalf("from here: %v", done.FromHere.IDs)
	}

	// The archive this export wrote brings the project into another repository, as 0.38.1's does.
	q, _ := setup(t)
	var in Imported
	q.Mach("studio", "project", "import", done.File).OK().Into(&in)
	if in.Placed["slices"] != 3 || in.ReadyInSource.Count != 2 {
		t.Fatalf("imported: %+v", in.Placed)
	}
	// Two exports in the same second never replace each other.
	var second Exported
	p.Mach("studio", "project", "export").OK().Into(&second)
	if second.File == done.File && !strings.HasSuffix(second.File, "-2.zip") {
		t.Fatalf("the second export replaced the first: %s", second.File)
	}
}

// A slice changed here after it was approved comes as a draft, and the export says so. The approval covers the spec,
// the why and the mocks; the structural check sees only the spec, so it is the why that changed.
func TestASliceChangedAfterItWasApprovedComesAsADraft(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	sourceFrom0381(t, p)
	why := ".factory/studio/draft/product/intents/SLICE-002.md"
	p.Write(why, p.Read(why)+"\nOne more line.\n")
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	_, got, _, _ := archive.Default().Read(done.File)
	work, _ := decode(got["workspace/product/slices/SLICE-002.json"])
	facts, _ := decode(got[archive.FactsName])
	if str(work, "status") != "interviewing" || work["spec_sha256"] != nil || child(child(facts, "slices"), "SLICE-002")["was_ready"] != false {
		t.Fatalf("work order %v; facts %v", work, child(child(facts, "slices"), "SLICE-002"))
	}
	if !containsString(done.Warnings, "SLICE-002 was changed here after it was approved, so it comes as a draft, not as ready.") {
		t.Fatalf("warnings: %v", done.Warnings)
	}
}

// Nothing in the archive may name the repository, an account, a folder on this computer or a secret: each refuses,
// naming the file and line, and nothing is written.
func TestNothingNamedLeavesInTheArchive(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	sourceFrom0381(t, p)
	p.Git("remote", "add", "origin", "https://github.com/acme/team-space.git")
	// The why, not the spec: a spec changed after its approval no longer passes the structural check at all.
	spec := ".factory/studio/draft/product/intents/SLICE-001.md"
	original := p.Read(spec)
	p.Write(spec, original+"\nSee https://github.com/acme/team-space/issues/3.\n")
	message, _ := p.Mach("studio", "project", "export").Refused(Refused)
	line := len(lines(original)) + 2
	if message != sprintf("SLICE-001's why names this repository (acme/team-space) on line %d. The archive must not name the repository, so nothing "+
		"was exported. Take it out of the why, then export again. Nothing was changed.", line) {
		t.Fatalf("repository: %q", message)
	}
	noLeftovers(t, p.Path(".factory/studio/export"))

	p.Write(spec, original+"\nAsk "+p.Dir+"/notes.txt first.\n")
	message, _ = p.Mach("studio", "project", "export").Refused(Refused)
	if !strings.Contains(message, "SLICE-001's why names a folder on this computer") {
		t.Fatalf("path: %q", message)
	}
	p.Write(spec, original)
	p.Write(".factory/studio/issues.json", strings.Replace(p.Read(".factory/studio/issues.json"), `"schema_version": 1`, `"schema_version": 1, "approved_by": "ada-pm"`, 1))
	p.Write(".factory/studio/draft/product/intents/SLICE-002.md", p.Read(".factory/studio/draft/product/intents/SLICE-002.md")+"\nAsked by ada-pm.\n")
	message, _ = p.Mach("studio", "project", "export").Refused(Refused)
	if !strings.Contains(message, "SLICE-002's why names the GitHub account ada-pm on line") {
		t.Fatalf("login: %q", message)
	}
}

func TestExportRefusals(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	message, _ := p.Mach("studio", "project", "export").Refused(Refused)
	if message != "There is no project here yet, and this project is not on GitHub, so there is nothing to export. Define the project first (project init). Nothing was changed." {
		t.Fatalf("no project: %q", message)
	}
	message, _ = p.Mach("studio", "project", "export", "--only-mine", "--app").Refused(Refused)
	if !strings.HasPrefix(message, "There is no project in this workspace yet, so there is nothing of yours to export. Export everything to take the project from GitHub.") {
		t.Fatalf("only mine: %q", message)
	}
	sourceFrom0381(t, p)
	missing := filepath.Join(p.Dir, "nowhere")
	message, _ = p.Mach("studio", "project", "export", "--out", missing).Refused(Refused)
	if message != missing+" is not a folder on this computer. Nothing was changed." {
		t.Fatalf("out: %q", message)
	}
	d := draft{p}
	d.slice("lending", "SLICE-009", "EPIC-001", "Lost", "interviewing", "SLICE-099")
	message, _ = p.Mach("studio", "project", "export").Refused(Refused)
	if !strings.HasPrefix(message, "The project's files are not consistent, so they were not exported: ") {
		t.Fatalf("inconsistent: %q", message)
	}
}

// GitHub could not be read: the export says what may be missing, from what the last refresh knew.
func TestGitHubNotReadIsSaid(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	sourceFrom0381(t, p)
	hub := s.onGitHub("acme/team-space")
	hub.Fail["List"] = append(hub.Fail["List"], &tracker.Failure{Kind: "network", Reason: "gh: could not resolve host."})
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	if done.GitHub.Checked || !strings.Contains(done.Note, "MACH could not read GitHub just now") {
		t.Fatalf("answer: %+v", done)
	}
}

// What GitHub holds that this workspace lacks comes from the GitHub half of export; a slice it replaces is the
// newer version, and its files here leave the archive.
func TestWhatGitHubHoldsCompletesTheArchive(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	members := sourceFrom0381(t, p)
	// Another product manager marked SLICE-004 ready on GitHub under an epic this workspace does not have.
	hub := s.onGitHub("acme/team-space")
	projectIssue(t, hub, "lending", "Lending", "Members borrow what they need.", "Members can borrow books")
	epic := epicIssue(t, hub, "EPIC-003", "Fines", "x")
	spec := strings.ReplaceAll(string(members["workspace/specs/slices/SLICE-001-invite-teammate.md"]), "SLICE-001", "SLICE-004")
	why := strings.ReplaceAll(string(members["workspace/product/intents/SLICE-001.md"]), "SLICE-001", "SLICE-004")
	sliceIssue(t, hub, "SLICE-004", "Pay a fine", epic, spec, why, "open", "ada", "mach:ready")
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	_, got, _, _ := archive.Default().Read(done.File)
	if _, ok := got["workspace/product/slices/SLICE-004.json"]; !ok || done.Counts["slices"] != 4 || done.Counts["epics"] != 3 {
		t.Fatalf("counts %v", done.Counts)
	}
	if strings.Join(done.FromGitHub.IDs, ",") != "EPIC-003,SLICE-004" || !strings.HasSuffix(done.Note, fromGitHubTo) {
		t.Fatalf("from GitHub: %+v; %q", done.FromGitHub, done.Note)
	}
	facts, _ := decode(got[archive.FactsName])
	if child(child(facts, "slices"), "SLICE-004")["from_github"] != true || strings.Join(strs(child(facts, "order")["EPIC-003"]), ",") != "SLICE-004" {
		t.Fatalf("facts: %s", canonical(facts))
	}
	for name := range members {
		if _, ok := got[name]; !ok {
			t.Errorf("%s left the archive", name)
		}
	}
	_ = maps.Clone(got)
}

func TestTheScanner(t *testing.T) {
	t.Parallel()
	sc := &scanner{repositories: []string{"acme/team-space"}, logins: longestFirst([]string{"ada-pm", "ux", "benjamin"}), paths: []string{"/Users/someone/project"}}
	for _, d := range []string{"ada-pm", "benjamin"} {
		sc.distinct = append(sc.distinct, d)
	}
	for text, want := range map[string]string{
		"See acme/team-space for more.":  "repository:acme/team-space",
		"see Acme/Team-Space.":           "repository:Acme/Team-Space",
		"not acme/team-spaces":           "",
		"asked ada-pm":                   "login:ada-pm",
		"the ux of it":                   "",
		"approved by ux":                 "login:ux",
		`"by": "ux"`:                     "login:ux",
		"ping @ux":                       "login:ux",
		"github.com/ux":                  "login:ux",
		"benjamin wrote it":              "login:benjamin",
		"Benjamins":                      "",
		"in /Users/someone/project/x.md": "path:/Users/someone/project",
		"in /Users/someone/projects":     "",
		"user ux":                        "login:ux",
		"subuser ux":                     "",
	} {
		v := sc.inLine(text)
		got := ""
		if v[0] != "" {
			got = v[0] + ":" + v[1]
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if line, kind, _, found := sc.first("fine\ntoken = ghp_Zr4kQ9mX2bT7vL1pW8sN3cY6dH0fJ5gA9eRt\n"); !found || kind != "secret" || line != 2 {
		t.Errorf("secret: %d %s %v", line, kind, found)
	}
	if kind, value := sc.inBytes([]byte("\x89PNG...tEXtAuthor\x00ada-pm\x00")); kind != "login" || value != "ada-pm" {
		t.Errorf("picture: %s %s", kind, value)
	}
	for address, want := range map[string]string{"git@github.com:acme/team-space.git": "acme/team-space", "https://gitlab.example.com/a/b/c.git": "b/c",
		"/srv/git/repo.git": ""} {
		if got := remoteRepository(address); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
	_ = os.Getenv
}

// A slice issue whose text was changed on GitHub after it was approved is not taken into the archive, and says why;
// the slices here still are.
func TestAnIssueChangedAfterApprovalIsLeftOutWithWhy(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	members := sourceFrom0381(t, p)
	hub := s.onGitHub("acme/team-space")
	projectIssue(t, hub, "lending", "Lending", "Members borrow what they need.", "Members can borrow books")
	epic := epicIssue(t, hub, "EPIC-003", "Fines", "x")
	spec := strings.ReplaceAll(string(members["workspace/specs/slices/SLICE-001-invite-teammate.md"]), "SLICE-001", "SLICE-004")
	why := strings.ReplaceAll(string(members["workspace/product/intents/SLICE-001.md"]), "SLICE-001", "SLICE-004")
	n := sliceIssue(t, hub, "SLICE-004", "Pay a fine", epic, spec, why, "open", "ada", "mach:ready")
	hub.Issue(n).Body += "\nAn edit on GitHub.\n"
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	var row *NotIncluded
	for i := range done.NotIncluded {
		if done.NotIncluded[i].ID == "SLICE-004" {
			row = &done.NotIncluded[i]
		}
	}
	if row == nil || row.Issue == nil || *row.Issue != n || !strings.Contains(row.Reason, "was changed on GitHub after it was approved") {
		t.Fatalf("not included: %+v", done.NotIncluded)
	}
	if strings.Join(done.LeftOut, ",") != "SLICE-004" || done.Counts["slices"] != 3 {
		t.Fatalf("left out %v; counts %v", done.LeftOut, done.Counts)
	}
}
