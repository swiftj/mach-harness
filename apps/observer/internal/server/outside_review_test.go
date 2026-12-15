package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// 0.51.0: a person's review from outside MACH. "Needs you" serves a ticket whose pull request has a
// review asking for changes without the reviewers' names, and the tickets that landed apart, under
// "landed". A send-back that takes from_pr may carry it, as a boolean, only where the last list
// offered it; mach gets --from-pr.
const needsWithReview = `{"reads_only": true, "nothing_waiting": false, "order": ["T-7"], "data_fields": [], "data_note": "Data.",
	"tickets": [{"ticket_id": "T-7", "state": "changes-requested", "decide_command": "/mach decide T-7", "show_first": [],
		"situation": {"summary": "People asked for changes on this ticket's pull request.", "stage": "pr-open",
			"pull_request": "https://github.com/acme/app/pull/7", "review_by": ["rivera-q", "Ola Nakamura"]},
		"options": [{"key": "send-back", "label": "Send back with the review", "does": "x", "do": true, "needs_reason": false, "recommended": true, "needs": [], "takes": ["from_pr"]},
			{"key": "merge-anyway", "label": "Merge anyway", "does": "y", "do": true, "confirm": true, "needs": [], "takes": []}]}],
	"parked": [],
	"landed": [{"ticket_id": "T-3", "state": "landed", "decide_command": "/mach decide T-3", "show_first": [],
		"situation": {"summary": "This ticket has landed.", "stage": "merged", "pull_request": "javascript:alert(1)", "title": "Totals by Ola Nakamura"},
		"options": [{"key": "send-back", "label": "Send back with a review", "does": "z", "do": true, "needs_reason": true, "needs": [], "takes": ["from_pr"]}]}]}`

func TestNeedsServesTheReviewWithoutNamesAndLandedApart(t *testing.T) {
	actor := &fakeActor{needs: needsWithReview}
	h := start(t, config{act: actor})
	got := h.get(t, "/api/v1/needs")
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "rivera") || strings.Contains(string(raw), "Nakamura") || strings.Contains(string(raw), "review_by\"") {
		t.Fatalf("a reviewer's name is served: %s", raw)
	}
	tickets := got["tickets"].([]any)
	situation := tickets[0].(map[string]any)["situation"].(map[string]any)
	if situation["review_by_count"] != 2.0 || situation["pull_request"] != "https://github.com/acme/app/pull/7" {
		t.Fatalf("%v", situation)
	}
	landed, _ := got["landed"].([]any)
	if len(landed) != 1 || landed[0].(map[string]any)["ticket_id"] != "T-3" {
		t.Fatalf("landed: %v", got["landed"])
	}
	if _, ok := landed[0].(map[string]any)["situation"].(map[string]any)["pull_request"]; ok {
		t.Fatalf("an address that is not plain https is served: %v", landed[0])
	}

	// changes-requested: no reason, no from_pr; merge anyway.
	for _, c := range []struct{ path, body, argv string }{
		{"/api/v1/needs/T-7/send-back", `{}`, "decide do T-7 send-back --via=floor --json"},
		{"/api/v1/needs/T-7/merge-anyway", `{}`, "decide do T-7 merge-anyway --via=floor --json"},
		{"/api/v1/needs/T-3/send-back", `{"from_pr": true}`, "decide do T-3 send-back --from-pr --via=floor --json"},
		{"/api/v1/needs/T-3/send-back", `{"reason": "Totals round wrongly.", "from_pr": false}`, "decide do T-3 send-back --reason=Totals round wrongly. --via=floor --json"},
	} {
		resp, _, body := h.write(t, c.path, c.body, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%s %s: %d %s", c.path, c.body, resp.StatusCode, body)
		}
		if argv := strings.Join(actor.decisions[len(actor.decisions)-1].Argv(""), " "); argv != c.argv {
			t.Errorf("argv: %s", argv)
		}
	}

	n := len(actor.decisions)
	for name, c := range map[string]struct{ path, body string }{
		"from_pr on an option without it": {"/api/v1/needs/T-7/merge-anyway", `{"from_pr": true}`},
		"from_pr on a ticket not listed":  {"/api/v1/needs/T-9/send-back", `{"from_pr": true}`},
		"from_pr as an address":           {"/api/v1/needs/T-3/send-back", `{"from_pr": "https://github.com/acme/app/pull/9"}`},
	} {
		if resp, env, body := h.write(t, c.path, c.body, nil); resp.StatusCode != 400 || env.Error.Kind != KindInvalid {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	if len(actor.decisions) != n {
		t.Fatalf("%d refused decisions reached mach", len(actor.decisions)-n)
	}
}
