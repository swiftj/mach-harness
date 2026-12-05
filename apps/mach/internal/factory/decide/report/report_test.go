package report

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mach/internal/config"
	"mach/internal/fault"
	"mach/internal/refusal"
)

// Written from 0.38.1 tests/test_self_report.py: a defect is shown first and filed only with the code a preview gave.
// gh is a stand-in that records every call; nothing reaches GitHub.

type gh struct {
	calls    [][]string
	bodies   []string
	auth     int
	open     string
	labels   string
	created  string
	searchOK bool
}

func (g *gh) run(_ context.Context, argv []string, stdin *string) (int, string, string) {
	g.calls = append(g.calls, argv)
	if stdin != nil {
		g.bodies = append(g.bodies, *stdin)
	}
	switch strings.Join(argv[:2], " ") {
	case "auth status":
		return g.auth, "", ""
	case "issue list":
		if g.open == "" {
			return 0, "[]", ""
		}
		return 0, g.open, ""
	case "label list":
		return 0, g.labels, ""
	case "issue create", "issue comment":
		return 0, g.created + "\n", ""
	}
	return 1, "", ""
}

func setup(t *testing.T) (string, string, *gh) {
	t.Helper()
	project := t.TempDir()
	os.MkdirAll(project+"/.factory", 0o755)
	path, err := fault.Write(fault.Context{Project: project, Version: "0.50.0", Command: []string{"build", "start"}, Now: time.Now},
		fault.Fault{Exception: "fs.PathError", Message: "open failed", Frames: []fault.Frame{{File: "internal/station/build/start.go", Line: 12, Function: "build.start"}}})
	if err != nil || path == "" {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(path[strings.LastIndex(path, "/")+1:], ".json")
	return project, id, &gh{created: "https://github.com/swiftj/mach-harness/issues/41", labels: `[{"name": "mach:self-report"}]`}
}

func input(project string, g *gh, target ...string) Input {
	return Input{Project: project, Config: config.Default(), Target: target, Command: "/mach report", Version: "0.50.0", GH: g.run, Now: time.Now(),
		Doctor: func() ([][2]string, error) { return [][2]string{{"git", "ok"}}, nil }}
}

func TestThePreviewShowsTheTextSendsNothingAndConfirmFilesExactlyIt(t *testing.T) {
	project, id, g := setup(t)
	v, err := Run(context.Background(), input(project, g))
	if err != nil {
		t.Fatal(err)
	}
	p := v.(*Preview)
	if p.Sent || !p.CanFile || p.Kind != "issue" || !p.Public || val(p.Label) != Label || p.ConfirmWith == "" ||
		!strings.Contains(p.Body, "fs.PathError") || !strings.Contains(p.Body, "- git: ok") || !strings.HasPrefix(p.Body, "<!-- mach:self-report v1 fingerprint=") {
		t.Fatalf("%+v", p)
	}
	for _, c := range g.calls {
		if c[0] == "issue" && (c[1] == "create" || c[1] == "comment") {
			t.Fatal("a preview filed something")
		}
	}
	in := input(project, g)
	in.Confirm = &p.ConfirmWith
	v, err = Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	filed := v.(*Filed)
	if !filed.Sent || filed.Issue != 41 || g.bodies[0] != p.Body {
		t.Errorf("%+v", filed)
	}
	if rec, _ := fault.Load(project, id); rec.Reported == nil {
		t.Error("the fault is marked reported")
	}
	if _, err := Run(context.Background(), in); !refusal.Is(err, "nothing-to-confirm") {
		t.Errorf("a code files once: %v", err)
	}
}

func TestAnOpenIssueWithTheSameFingerprintGetsACommentInstead(t *testing.T) {
	project, id, g := setup(t)
	rec, _ := fault.Load(project, id)
	g.open = `[{"number": 7, "url": "https://github.com/swiftj/mach-harness/issues/7", "body": "x ` + marker(rec.Fingerprint[:16]) + `"}]`
	v, _ := Run(context.Background(), input(project, g))
	p := v.(*Preview)
	if p.Kind != "comment" || p.Duplicate.Number != 7 || !strings.Contains(p.Body, "Seen again on another machine") || p.NewInstead != "report "+id+" --new" {
		t.Errorf("%+v", p)
	}
}

func TestWithoutGHThePersonGetsTheTextAndASentence(t *testing.T) {
	project, _, g := setup(t)
	g.auth = 1
	v, _ := Run(context.Background(), input(project, g))
	if p := v.(*Preview); p.CanFile || p.Why != "The GitHub command-line program (gh) is not signed in to github.com." || p.Body == "" {
		t.Errorf("%+v", p)
	}
	in := input(project, nil)
	in.GH = nil
	v, _ = Run(context.Background(), in)
	if p := v.(*Preview); p.Why != "The GitHub command-line program (gh) is not installed here." {
		t.Error(p.Why)
	}
}

func TestAWrongOrExpiredCodeFilesNothing(t *testing.T) {
	project, _, g := setup(t)
	v, _ := Run(context.Background(), input(project, g))
	p := v.(*Preview)
	wrong := "zzzzzz"
	in := input(project, g)
	in.Confirm = &wrong
	if _, err := Run(context.Background(), in); !refusal.Is(err, "wrong-code") {
		t.Error(err)
	}
	in.Confirm, in.Now = &p.ConfirmWith, time.Now().Add(time.Hour)
	if _, err := Run(context.Background(), in); !refusal.Is(err, "confirmation-expired") {
		t.Error(err)
	}
}

func TestThePersonsWordsAreBoundedInertAndACredentialShapeIsRefused(t *testing.T) {
	project, _, g := setup(t)
	in := input(project, g, "It broke @someone in #12 at "+project+"/x `rm -rf`")
	in.Drafted = true
	v, err := Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	body := v.(*Preview).Body
	if !strings.Contains(body, "## What went wrong") || strings.Contains(body, "@someone") || strings.Contains(body, project) || strings.Contains(body, "`rm") {
		t.Errorf("%s", body)
	}
	in = input(project, g, "my key is AKIAABCDEFGHIJKLMNOP")
	if v, err := Run(context.Background(), in); err == nil && strings.Contains(v.(*Preview).Body, "AKIAABCDEFGHIJKLMNOP") {
		t.Error("a credential went into the text")
	}
}

func TestSwitchedOffAndTheRepositoryIsChecked(t *testing.T) {
	project, _, g := setup(t)
	in := input(project, g)
	in.Config.Report.Enabled = false
	if _, err := Run(context.Background(), in); !refusal.Is(err, "report-off") {
		t.Error(err)
	}
	in.Config.Report.Enabled, in.Config.Report.Repository = true, "not a repository"
	var r *refusal.Refusal
	if _, err := Run(context.Background(), in); !errors.As(err, &r) || r.Code != "report-repository" {
		t.Error(err)
	}
	in = input(project, g, "Something")
	in.Print = true
	if v, _ := Run(context.Background(), in); !strings.HasPrefix(string(v.(Text)), "Nothing was sent. To file it by hand, open https://github.com/swiftj/mach-harness/issues/new") {
		t.Error(v)
	}
}
