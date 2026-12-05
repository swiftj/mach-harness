package issues

import (
	"strings"
	"testing"

	"mach/internal/issues/rules"
)

// 0.38.1's tests/test_epic_view.py::OthersUnaffectedTest: reading a release's acceptances on an epic's issue is the same with the
// Factory's view comment beside them. The view is never taken for an acceptance, and a real one is still read.
func TestEpicCheckReadsAcceptancesAndIgnoresTheView(t *testing.T) {
	p, f := githubWorld(t)
	view := payload(t, p, "view.md", "How invites work.\n")
	ok(t, p, "epic-view", "41", "--repository", repo, "--epic-id", "EPIC-001", "--commit", strings.Repeat("a", 40), "--view-file", view)
	f.github(func(g *fakeGitHub) {
		g.comment(g.Issues["41"], "ada-pm", mustText(rules.AcceptanceComment("EPIC-001", "r2", strings.Repeat("b", 40), "accepted", "ada-pm", strings.Repeat("c", 64))))
	})
	got := ok(t, p, "epic-check", "41", "--release", "r1", "--commit", strings.Repeat("a", 40))
	epic := obj(got["epic"])
	eq(t, str(epic["epic_id"]), "EPIC-001", "the epic")
	eq(t, str(epic["problem"]), "", "no problem with the epic")
	eq(t, len(got["acceptances"].([]any)), 0, "the view is no acceptance")
	list := ok(t, p, "epic-check", "41", "--release", "r2", "--commit", strings.Repeat("b", 40))["acceptances"].([]any)
	if len(list) != 1 {
		t.Fatalf("acceptances: %v", list)
	}
	a := obj(list[0])
	eq(t, str(a["decision"])+" "+str(a["by"])+" "+str(a["problem"]), "accepted ada-pm ", "the real acceptance")
	if w := writes(f.calls()); len(w) != 1 {
		t.Errorf("epic-check wrote: %v", w)
	}
}
