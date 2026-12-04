package shape

import (
	"os"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/replaced"
	"mach/internal/studio/shape/tracker"
)

// request puts an issue labelled as a request by an account with write access.
func request(gh *tracker.Fake, title, body string) int {
	n := gh.Add(title, body, "open", rules.DefaultRequestLabel)
	id := int64(7)
	i := gh.Issue(n)
	i.Author = "asker"
	i.UpdatedAt = "2026-12-01T10:00:00Z"
	i.Events = append(i.Events, tracker.LabelEvent{Event: "labeled", Label: rules.DefaultRequestLabel, Login: "maintainer", ID: &id, Type: "User", At: "2026-12-01T10:00:00Z"})
	return n
}

func TestARequestIsPickedUpAndTheIssueToldOnce(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	number := request(gh, "Let admins add people", "Admins wait a day.")
	p := newStudio(t, gh)
	p.mem.project()
	p.mem.epic("EPIC-001", "People")
	refreshed := p.answer("refresh")
	items := refreshed["requests"].(map[string]any)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["state"] != "accepted" {
		t.Fatalf("requests %v", refreshed["requests"])
	}
	shown := p.answer("request", "show", "1")
	if !strings.Contains(shown["request"].(map[string]any)["fenced"].(string), "Admins wait a day.") {
		t.Fatalf("show %v", shown)
	}
	out := p.answer("request", "pick", "1", "--epic", "EPIC-001", "--title", "Admins add people")
	if out["picked"] != true || out["github_updates"].(map[string]any)["made"].(float64) != 1 {
		t.Fatalf("pick %v", out)
	}
	if c := gh.Issue(number).Comments; len(c) != 1 || !rules.HasStatusMarker(c[0].Body) {
		t.Fatalf("comments %+v", c)
	}
	// The slice records identifiers only, and the text the interview starts from is kept as it was.
	var slice product.Slice
	if err := store.Read(p.Path(".factory/studio/draft/product/slices/SLICE-001.json"), &slice); err != nil || slice.Origin == nil || slice.Origin.Number != 1 {
		t.Fatalf("slice %+v %v", slice, err)
	}
	p.Mach("studio", "request", "met", "1").Refused("not-met")
}

func TestAStatusWriteGitHubRefusesIsGivenUpAndReportedOnce(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	request(gh, "A", "B")
	gh.Fail["Comment"] = []*tracker.Failure{{Kind: "auth", Reason: "bad credentials"}}
	p := newStudio(t, gh)
	p.mem.project()
	p.mem.epic("EPIC-001", "People")
	p.answer("refresh")
	out := p.answer("request", "pick", "1", "--epic", "EPIC-001", "--title", "T")
	if out["github_updates"].(map[string]any)["could_not_be_made"].(float64) != 1 {
		t.Fatalf("pick %v", out)
	}
	first := p.answer("refresh")["requests"].(map[string]any)
	if n := len(first["could_not_update"].([]any)); n != 1 {
		t.Fatalf("first report %v", first)
	}
	second := p.answer("refresh")["requests"].(map[string]any)
	if n := len(second["could_not_update"].([]any)); n != 0 {
		t.Fatalf("reported twice: %v", second)
	}
}

func TestADamagedRequestCacheIsSetAsideNeverTrusted(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	p.Write(".factory/studio/requests.json", "{not json")
	out := p.answer("request", "list")
	if out["requests"].(map[string]any)["problem"] != "the local request cache was damaged and was partly reset" {
		t.Fatalf("list %v", out)
	}
	if !p.Exists(".factory/studio/requests.json.damaged") {
		t.Fatal("the damaged file was not kept")
	}
	p.Mach("studio", "request", "show", "x").Refused("not-a-request")
	p.Mach("studio", "request", "show", "5").Refused("unknown-request")
}

func TestAKeptVersionIsListedAndPutBackWithWhatIsThereNowKeptFirst(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	p.mem.project()
	p.mem.epic("EPIC-001", "Sign in")
	p.mem.slice("SLICE-001", "EPIC-001", "Sign in", true)
	home := p.Path(".factory", "studio")
	if _, err := replaced.Keep(home, p.Now(), "SLICE-001-issue-4-version-2", map[string]string{"spec.md": "# SLICE-001: theirs\n", "why.md": "their why\n"},
		replaced.Meta{What: "slice", SliceID: "SLICE-001", Issue: 4, Revision: 2, By: product.KeepValue("pm-two")}); err != nil {
		t.Fatal(err)
	}
	listed := p.answer("replaced", "list")
	rows := listed["kept"].([]any)
	if len(rows) != 1 || !strings.HasPrefix(rows[0].(map[string]any)["words"].(string), "@pm-two's version 2 of SLICE-001 (#4), kept ") {
		t.Fatalf("list %v", listed)
	}
	name := rows[0].(map[string]any)["name"].(string)
	out := p.answer("replaced", "restore", name)
	if out["kept_yours"] == nil {
		t.Fatalf("restore %v", out)
	}
	spec, _ := os.ReadFile(p.Path(".factory/studio/draft/specs/slices/SLICE-001-sign-in.md"))
	if string(spec) != "# SLICE-001: theirs\n" {
		t.Fatalf("spec %q", spec)
	}
	if n := len(replaced.List(home, p.Dir)); n != 2 {
		t.Fatalf("%d kept", n)
	}
	p.Mach("studio", "replaced", "restore", "nothing-like-it").Refused("not-kept")
}
