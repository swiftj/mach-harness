package rules

import (
	"slices"
	"testing"
)

// TestAnEpicsAnswersAreWrittenUnderItsCriteriaAndReadBack (0.52.0): who sees a difference and what will be
// demonstrated, each on one line under its heading; an epic without them is written exactly as before.
func TestAnEpicsAnswersAreWrittenUnderItsCriteriaAndReadBack(t *testing.T) {
	plain := must(EpicIssueBody("EPIC-001", []string{"Works"}, nil, false))
	if same := must(EpicIssueBodyWith("EPIC-001", []string{"Works"}, " ", "", nil, false)); same != plain {
		t.Fatalf("an epic without answers changed:\n%s", same)
	}
	if f, d := EpicAnswers(plain); f != "" || d != "" {
		t.Fatalf("answers read from nothing: %q %q", f, d)
	}
	body := must(EpicIssueBodyWith("EPIC-001", []string{"Works", "Fast"}, "Team\nadmins", "An admin  invites", []EpicTask{{Number: 5, SliceID: "SLICE-001"}}, true))
	if f, d := EpicAnswers(body); f != "Team admins" || d != "An admin invites" {
		t.Fatalf("answers: %q %q\n%s", f, d, body)
	}
	if got := EpicCriteria(body); !slices.Equal(got, []string{"Works", "Fast"}) {
		t.Fatalf("criteria: %v", got)
	}
	if got := EpicTasks(body); !slices.Equal(got, []int{5}) {
		t.Fatalf("tasks: %v", got)
	}
	if f, _ := EpicAnswers("## Who sees a difference\nnot ours\n"); f != "" {
		t.Fatal("read from a body MACH did not write")
	}
}
