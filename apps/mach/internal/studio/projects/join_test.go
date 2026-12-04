package projects

import (
	"encoding/json/jsontext"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// Stand-ins for what taking the project from GitHub writes through other areas: the project, epic and slice
// records in the draft, their issues linked in issues.json, the session's fields for status.

type joinStandIn struct {
	*standIn
	labels map[string]string // slice ID -> the state label GitHub holds
	takes  map[int]Taken     // issue -> what `slice take` opens
}

func (s *joinStandIn) ledgerWrite(change func(obj)) error {
	path := filepath.Join(s.project, ".factory/studio/issues.json")
	ledger, ok := readObj(path)
	if !ok {
		ledger = obj{"schema_version": 1, "slices": obj{}, "epics": obj{}}
	}
	change(ledger)
	return writeWhole(path, canonical(ledger))
}

func (s *joinStandIn) needs() Needs {
	n := s.standIn.needs()
	n.Hand.Ledger = func(project string) (Ledger, error) {
		l, _ := s.standIn.ledger(project)
		o, _ := readObj(filepath.Join(project, ".factory/studio/issues.json"))
		for id, entry := range child(o, "epics") {
			v, _ := whole(child(obj{"e": entry}, "e")["number"])
			l.Epics[id] = v
		}
		l.ProjectIssue, _ = whole(child(o, "project")["number"])
		return l, nil
	}
	draftDir := filepath.Join(s.project, ".factory/studio/draft")
	n.Join = JoinNeeds{
		Failed: func(c *cli.Call, repository, problem string) string {
			return "MACH could not check GitHub: " + problem
		},
		TakeProject: func(c *cli.Call, repository string, issue ProjectIssue, record jsontext.Value) error {
			o, _ := decode(record)
			if err := writeWhole(filepath.Join(draftDir, "product/project.json"), canonical(o)); err != nil {
				return err
			}
			return s.ledgerWrite(func(l obj) { l["repository"], l["project"] = repository, obj{"number": issue.Number} })
		},
		TakeOverProject: func(c *cli.Call, read GitHubRead) (*ReplacedProject, error) { return nil, nil },
		NeverSaved:      func(c *cli.Call) bool { return false },
		AdoptBases:      func(c *cli.Call, read GitHubRead) []string { return nil },
		TakeEpic: func(c *cli.Call, epicID string, issue int, record jsontext.Value) error {
			o, _ := decode(record)
			if err := writeWhole(filepath.Join(draftDir, "product/epics", epicID+".json"), canonical(o)); err != nil {
				return err
			}
			return s.ledgerWrite(func(l obj) { child(l, "epics")[epicID] = obj{"number": issue} })
		},
		LinkEpic: func(c *cli.Call, epicID string, issue int) error {
			return s.ledgerWrite(func(l obj) { child(l, "epics")[epicID] = obj{"number": issue} })
		},
		RenumberEpic: func(c *cli.Call, epicID string) (string, error) { return "", errors.New("not here") },
		TakeSlice: func(c *cli.Call, issue int, read GitHubRead) (Taken, error) {
			taken, ok := s.takes[issue]
			if !ok {
				return Taken{}, refuse("#" + sprintf("%d", issue) + " is not a slice")
			}
			status := "interviewing"
			if taken.ApprovedHere {
				status = "approved_for_engineering"
			}
			d := draft{p: &testkit.Project{Dir: s.project, T: s.t}}
			d.slice("lending", taken.SliceID, taken.EpicID, taken.Title, status)
			return taken, s.ledgerWrite(func(l obj) { child(l, "slices")[taken.SliceID] = obj{"number": issue} })
		},
		SetAside:        func(c *cli.Call, sliceID string) (*KeptSlice, error) { return &KeptSlice{Where: "kept/"}, nil },
		Restore:         func(c *cli.Call, kept *KeptSlice) error { return nil },
		UnchangedHere:   func(c *cli.Call, sliceID string) bool { return true },
		ChangedOnGitHub: func(c *cli.Call, sliceID string, issue SliceIssue) bool { return false },
		WaitingForMocks: func(c *cli.Call, sliceID string, issue SliceIssue, read GitHubRead) string { return "" },
		LinkedIdeas:     func(c *cli.Call) map[string]int { return map[string]int{} },
		SessionRead: func(c *cli.Call) JoinSession {
			var session JoinSession
			if o, ok := readObj(filepath.Join(s.project, ".factory/studio/session.json")); ok {
				jsonUnmarshal(canonical(o), &session)
			}
			return session
		},
		SessionWrite: func(c *cli.Call, session JoinSession) error {
			return writeWhole(filepath.Join(s.project, ".factory/studio/session.json"), canonical(session))
		},
		SliceState: func(c *cli.Call, sliceID string) (string, bool) {
			o, _ := readObj(filepath.Join(draftDir, "product/slices", sliceID+".json"))
			return s.labels[sliceID], str(o, "status") == "approved_for_engineering"
		},
		Refresh: func(c *cli.Call, read GitHubRead, joined *Joined) (*Joined, error) { return joined, nil },
	}
	return n
}

func joinSetup(t *testing.T) (*testkit.Project, *joinStandIn) {
	t.Helper()
	p := testkit.New(t)
	s := &joinStandIn{standIn: newStandIn(t, p.Dir), labels: map[string]string{}, takes: map[int]Taken{}}
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "studio", Sub: Commands(s.needs())}}}
	return p, s
}

func lendingOnGitHub(s *joinStandIn) {
	epic := 2
	revision := 1
	s.read = GitHubRead{Checked: true, Connected: true, Repository: "acme/lending",
		Projects: []ProjectIssue{{Number: 1, State: "open", ID: "lending", Text: &ProjectText{Name: "Lending", Vision: "Borrow.", Outcomes: []string{"Books"}}}},
		Epics:    []EpicIssue{{Number: 2, State: "open", ID: "EPIC-001", Title: "Loans", Criteria: []string{"A loan has a due date"}}},
		Slices: []SliceIssue{{Number: 3, State: "open", Labels: []string{"mach:slice", "mach:ready"}, SliceID: "SLICE-001", Revision: &revision, Epic: &epic},
			{Number: 4, State: "closed", Labels: []string{"mach:slice", "mach:shipped"}, SliceID: "SLICE-002", Revision: &revision, Epic: &epic}},
		Ideas: []IdeaItem{{IdeaID: "IDEA-001", Issue: 5, Title: "Fines"}}}
	s.takes[3] = Taken{SliceID: "SLICE-001", Title: "Borrow a book", EpicID: "EPIC-001", StateLabel: "mach:ready", ApprovedHere: true}
	s.takes[4] = Taken{SliceID: "SLICE-002", Title: "Return a book", EpicID: "EPIC-001", StateLabel: "mach:shipped", ApprovedHere: true}
	s.labels["SLICE-001"], s.labels["SLICE-002"] = "mach:ready", "mach:shipped"
}

// A fresh clone: the project, its epics and slices come from GitHub with nothing typed; the ideas are listed to read.
func TestAFreshCloneTakesTheProjectFromGitHub(t *testing.T) {
	p, s := joinSetup(t)
	lendingOnGitHub(s)
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if !joined.Joined || !joined.Taken.Project || len(joined.Taken.Epics) != 1 || len(joined.Taken.Slices) != 2 || len(joined.Taken.Ideas) != 1 {
		t.Fatalf("joined: %+v", joined)
	}
	if joined.ProjectWords != "This repository's project is Lending. MACH brought it in from GitHub: 1 epic and 2 slices, 1 ready and 1 shipped." {
		t.Fatalf("words: %q", joined.ProjectWords)
	}
	if !p.Exists(".factory/studio/draft/product/project.json") || !p.Exists(".factory/studio/draft/product/epics/EPIC-001.json") {
		t.Fatal("not taken")
	}
	session, _ := readObj(p.Path(".factory/studio/session.json"))
	if child(session, "joined_note") == nil || len(list(session, "github_ideas")) != 1 {
		t.Fatalf("session: %v", session)
	}
	// Run again, it brings only what is new: nothing.
	var again Joined
	p.Mach("studio", "project", "join").OK().Into(&again)
	if again.Taken.Project || len(again.Taken.Slices) != 0 || strings.Join(again.AlreadyHere.Epics, ",") != "EPIC-001" {
		t.Fatalf("again: %+v", again)
	}
}

func TestWhenThereIsNothingToTake(t *testing.T) {
	p, s := joinSetup(t)
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || joined.Note != "This repository is not on GitHub, so there is no project there to bring in." {
		t.Fatalf("not on GitHub: %+v", joined)
	}
	s.read = GitHubRead{Connected: true, Problem: "gh is not signed in.", Kind: "auth"}
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || !strings.Contains(joined.Note, "Sign in to GitHub with gh auth login") {
		t.Fatalf("failed: %q", joined.Note)
	}
	s.read = GitHubRead{Checked: true, Connected: true, Repository: "acme/lending"}
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || joined.Note != "GitHub holds no project for this repository yet, so there is nothing to bring in." {
		t.Fatalf("none: %q", joined.Note)
	}
	s.read.Projects = []ProjectIssue{{Number: 9, State: "open", ID: "lending"}}
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || joined.ProjectOnGitHub == nil || joined.ProjectOnGitHub.Readable {
		t.Fatalf("unreadable: %+v", joined)
	}
	p.Mach("studio", "project", "join", "--batch", "2000").Refused(Refused)
}

// While bringing in a project file stands unfinished, slices on GitHub under the numbers it holds wait.
func TestSlicesWaitForAnUnfinishedImport(t *testing.T) {
	p, s := joinSetup(t)
	lendingOnGitHub(s)
	p.Write(".factory/studio/imports/0123456789abcdef.json", string(canonical(obj{"archive_sha256": strings.Repeat("0123456789abcdef", 4),
		"finished_at": nil, "started_at": "2026-12-04T10:00:00Z", "map": obj{"SLICE-001": "SLICE-001"}})))
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if strings.Join(joined.WaitingForImport, ",") != "SLICE-001" || len(joined.Taken.Slices) != 1 {
		t.Fatalf("waiting: %+v", joined)
	}
}

func TestSeveralProjectsAreAWarningNeverAStop(t *testing.T) {
	s := &Studio{}
	got := s.severalProjects([]int{3, 7}, 3, "the oldest one MACH can read")
	want := "This repository has more than one project issue on GitHub (#3 and #7). A repository holds one project, so MACH used #3, the oldest one MACH " +
		"can read. Closing #7 changes nothing in your work: it leaves one project issue, and its text stays in its history. MACH can close #7 for you (project close-issue 7)."
	if got != want {
		t.Fatalf("%q", got)
	}
	warned := renumberedOnce([]string{"Your draft SLICE-001 is now SLICE-005, so #9 could open as SLICE-001.", "Your draft SLICE-005 is now SLICE-006, so #10 could open as SLICE-005.", "other"},
		&[]JoinRenumbered{})
	if strings.Join(warned, "|") != "other|Your draft SLICE-001 is now SLICE-006, so the slices on GitHub could come in under their own numbers." {
		t.Fatalf("%q", warned)
	}
}
