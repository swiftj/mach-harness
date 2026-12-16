package issues

import (
	"strings"
	"testing"
)

// 0.53.0: Tracker.Assign writes one gh issue edit with the logins to add and remove, on the origin repository only.
func TestAnAssignmentIsOneEditOnTheOrigin(t *testing.T) {
	p, f := githubWorld(t)
	s := testStation()
	tr, err := s.Open(t.Context(), p.Dir, func(string) string { return "" }, p.Now, "")
	if err != nil {
		t.Fatal(err)
	}
	f.clear()
	status, kind, err := tr.Assign(57, repo, []string{"sam-dev"}, []string{"ada-pm"})
	if err != nil || status != "done" || kind != "" {
		t.Fatalf("assign: %s %s %v", status, kind, err)
	}
	found := false
	for _, c := range writes(f.calls()) {
		if strings.Join(c, " ") == "gh issue edit 57 --repo "+repo+" --add-assignee sam-dev --remove-assignee ada-pm" {
			found = true
		}
	}
	if !found {
		t.Fatalf("calls: %v", f.calls())
	}
	if _, _, err := tr.Assign(57, "other/place", []string{"sam-dev"}, nil); err == nil {
		t.Fatal("assigned on a repository that is not the origin")
	}
	if _, _, err := tr.Assign(57, repo, []string{"not a login"}, nil); err == nil {
		t.Fatal("assigned a name that is not a GitHub login")
	}
}
