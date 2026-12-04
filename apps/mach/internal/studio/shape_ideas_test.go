package studio

import (
	"context"
	"encoding/json/v2"
	"strings"
	"sync"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Ideas on GitHub read back at refresh, and the app's words (0.38.1: shape.py), through the whole tree.

// shippedBrief is test_mach_shape.py SHIPPED_BRIEF: the fixture brief touching two rules SLICE-001 shipped.
var shippedBrief = severalBrief

// listings is a GitHub that counts the listings of each label.
type listings struct {
	*tracker.Fake
	mu     sync.Mutex
	listed map[string]int
}

func (l *listings) List(ctx context.Context, repository, label string, limit int) ([]tracker.Issue, bool, *tracker.Failure) {
	l.mu.Lock()
	l.listed[label]++
	l.mu.Unlock()
	return l.Fake.List(ctx, repository, label, limit)
}

func (l *listings) count(label string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.listed[label]
}

// onGitHub is a shaping project on the Fake GitHub acme/team-space, signed in as ada-pm.
func onGitHub(t *testing.T) (*shaping, *listings) {
	t.Helper()
	gh := &listings{Fake: tracker.NewFake("acme/team-space", "ada-pm"), listed: map[string]int{}}
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh, Shipped: shippedAtHead, RiskFor: riskFor})}
	s := &shaping{Project: p, gh: gh.Fake}
	s.ship("SLICE-001", fixtureSpec(t))
	p.Git("remote", "add", "origin", "https://github.com/acme/team-space.git")
	return s, gh
}

// decided is an idea with a Go on the brief touching SLICE-001's rules (ShapeBase.decided).
func (s *shaping) decided() {
	s.T.Helper()
	s.goFor("IDEA-001", shippedBrief)
}

func (s *shaping) boardRow(id string) obj {
	s.T.Helper()
	for _, row := range s.ok("idea", "list")["ideas"].([]any) {
		if row := row.(obj); row["idea_id"] == id {
			return row
		}
	}
	s.T.Fatalf("%s is not on the board", id)
	return nil
}

// TestRefreshReadsTheIdeasBack: refresh lists the idea issues once and nothing more while there are no ideas; flags an
// issue changed on GitHub after its verdict, writing nothing, until publishing puts the brief back; sees a verdict
// comment gone and an issue closed; and says GitHub could not be read. (RefreshTest)
func TestRefreshReadsTheIdeasBack(t *testing.T) {
	t.Parallel()
	t.Run("no ideas", func(t *testing.T) {
		t.Parallel()
		s, gh := onGitHub(t)
		s.ok("refresh")
		before := gh.count(rules.ShapeIdeaLabel)
		if out := s.ok("refresh"); out["ideas"] != nil {
			t.Fatalf("ideas: %v", out["ideas"])
		}
		// One listing of the idea issues, to bring in ideas others published; nothing more for ideas.
		if n := gh.count(rules.ShapeIdeaLabel) - before; n != 1 {
			t.Fatalf("%d listings of the idea issues", n)
		}
	})
	t.Run("changed after its verdict", func(t *testing.T) {
		t.Parallel()
		s, gh := onGitHub(t)
		s.decided()
		number := int(s.ok("idea", "publish", "IDEA-001")["issue"].(float64))
		quiet := s.ok("refresh")["ideas"].(obj)
		if quiet["refreshed"] != true || quiet["issues"] != 1.0 || quiet["changed_on_github"] == nil || len(quiet["changed_on_github"].([]any)) != 0 {
			t.Fatalf("quiet: %v", quiet)
		}
		writes := len(gh.Writes)
		issue := gh.Issue(number)
		issue.Body = strings.Replace(issue.Body, "under 15", "under 5", 1)
		found := s.ok("refresh")["ideas"].(obj)
		if len(gh.Writes) != writes {
			t.Fatalf("refresh wrote to GitHub: %v", gh.Writes[writes:])
		}
		changed := found["changed_on_github"].([]any)
		if len(changed) != 1 || at(changed[0], "idea_id") != "IDEA-001" || at(changed[0], "issue") != float64(number) || at(changed[0], "after_verdict") != true {
			t.Fatalf("changed: %v", changed)
		}
		row := s.boardRow("IDEA-001")
		if at(row, "github", "changed_on_github") != true || at(row, "github", "changed_after_verdict") != true || at(row, "next", "kind") != "publish" {
			t.Fatalf("row: %v / %v", row["github"], row["next"])
		}
		s.ok("idea", "publish", "IDEA-001") // puts the approved brief back
		if parsed := rules.ParseShapeBody(gh.Issue(number).Body); parsed == nil || !parsed.Intact {
			t.Fatalf("the body: %+v", parsed)
		}
		if again := s.ok("refresh")["ideas"].(obj); len(again["changed_on_github"].([]any)) != 0 {
			t.Fatalf("again: %v", again)
		}
	})
	t.Run("a verdict comment gone and the issue closed", func(t *testing.T) {
		t.Parallel()
		s, gh := onGitHub(t)
		s.decided()
		number := int(s.ok("idea", "publish", "IDEA-001")["issue"].(float64))
		issue := gh.Issue(number)
		issue.Comments, issue.State = nil, "closed"
		s.ok("refresh")
		row := s.boardRow("IDEA-001")
		if at(row, "github", "verdict_on_github") != false || at(row, "github", "state") != "closed" {
			t.Fatalf("row: %v", row["github"])
		}
		if r := s.idea("IDEA-001"); r.Issue == nil || r.Issue.State != "closed" {
			t.Fatalf("record: %+v", r.Issue)
		}
	})
	t.Run("signed out", func(t *testing.T) {
		t.Parallel()
		s, gh := onGitHub(t)
		s.add("Let members renew a loan themselves")
		gh.Login = ""
		found := s.ok("refresh")["ideas"].(obj)
		if found["refreshed"] != false || !strings.Contains(found["problem"].(string), "not signed in") {
			t.Fatalf("signed out: %v", found)
		}
	})
}

// acceptedRequest writes the request cache as a refresh leaves it: one request, accepted (labelled by a writer).
func (s *shaping) acceptedRequest(number int, title, body string) {
	s.T.Helper()
	item := obj{"number": number, "title": title, "body": body, "labels": []any{"mach:request"},
		"decision": obj{"state": "accepted", "labelled_by": "ben-pm"}}
	data, err := json.Marshal(obj{"schema_version": 1, "repository": "acme/team-space", "nonce": strings.Repeat("0", 32), "picked": obj{}, "outbox": []any{},
		"items": obj{itoa(number): item}})
	if err != nil {
		s.T.Fatal(err)
	}
	s.Write(".factory/studio/requests.json", string(data))
}

// TestShapeSpeaksTheAppsWords: with --app, Shape's refusals and the next steps of the board and the not-saved list
// name no terminal command, option or Git word. (AppWordingTest)
func TestShapeSpeaksTheAppsWords(t *testing.T) {
	t.Parallel()
	s, gh := onGitHub(t)
	s.add("Let members renew a loan themselves")
	s.acceptedRequest(57, "Renew online", "Members keep phoning to renew. Please let them renew online. Contact ada@example.com.")
	for _, args := range [][]string{{"brief", "check", "IDEA-001"}, {"case", "show", "IDEA-001"},
		{"verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Yes."},
		{"idea", "add", "x", "--from-issue", "57"}, {"idea", "add", "x", "--from-request", "60"}} {
		s.appRefusal(args...)
	}
	s.writeBrief("IDEA-001", shippedBrief)
	s.ok("verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Members ask for it at every desk.")
	gh.Fail["Create"] = []*tracker.Failure{{Kind: "network", Reason: "error connecting to api.github.com"}}
	s.appRefusal("idea", "publish", "IDEA-001")
	s.add("A second idea")
	status := s.ok("status", "--app")
	var sentences, kinds []string
	for _, row := range at(status, "ideas", "ideas").([]any) {
		sentences = append(sentences, at(row, "next", "sentence").(string))
	}
	notSaved, _ := at(status, "saved", "not_saved").([]any)
	for _, item := range notSaved {
		sentences = append(sentences, at(item, "text").(string))
		kinds = append(kinds, at(item, "kind").(string))
	}
	if len(sentences) < 3 || !strings.Contains(strings.Join(kinds, " "), "idea_unfinished") {
		t.Fatalf("sentences %v; not saved %v", sentences, kinds)
	}
	for _, sentence := range sentences {
		if found := appWords.FindString(sentence); found != "" {
			t.Errorf("the app is shown %q: %s", found, sentence)
		}
	}
}
