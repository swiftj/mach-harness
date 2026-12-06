package decide

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/refusal"
)

// Written from 0.38.1 tests/test_operator_decides.py (ProductAnswerTest, AmendmentShownTest, ActTest): the person running
// the Factory decides, and the product manager is told, not asked. decide recommends "Answer it here" by rule under
// product.operator_decisions notify (the default), neither way under ask, and the product manager's way under
// product-manager. A person's amendments are shown as data wherever the ticket is described, with "Undo the amendment"
// and "Change the slice's scope here" offered where the intent station takes them, never recommended. The amendment
// records are written into cell.json by hand, in the shape the intent station writes them.

const (
	amendTicket   = "17"
	amendQuestion = "SLICE-009 replaces five rules of SLICE-011. Should they be listed as replaced, and should FR-07 and FR-08 move to SLICE-008?"
	amendWords    = "Yes, list the SLICE-011 rules as replaced, and move the add-document part (FR-07, FR-08) into SLICE-002. @ben-pm see #12"
	amendDiff     = "--- a/spec.md\n+++ b/spec.md\n@@ -10,2 +10,0 @@\n-- FR-07: A document can be added.\n-- FR-08: An added document is checked.\n"
)

// amendment is one entry of cell.json's amendments, as the intent station's spec-amend writes it (0.38.1 cell.py).
func amendment(n int, to string, undone, told any) map[string]any {
	return map[string]any{"n": n, "by": "Dana Smith", "at": "2026-12-01T11:00:00Z", "decided_at": "2026-12-01T10:58:00Z", "words": amendWords,
		"summary": "FR-07 and FR-08 moved to " + to + "; the SLICE-011 rules R1 to R5 are listed as replaced.", "drafted_by": "the contract engineer",
		"base_revision": 1, "from_sha256": strings.Repeat("a", 64), "to_sha256": strings.Repeat("b", 64), "commit": strings.Repeat("c", 40),
		"diff": amendDiff, "ids_removed": []string{"FR-07", "FR-08"}, "ids_added": []string{},
		"moved": []any{map[string]any{"ids": []string{"FR-07", "FR-08"}, "to": to, "told": nil}}, "effects_added": []string{"SLICE-011 R3 replaced"},
		"told": told, "undone": undone}
}

// productCell writes ticket 17's cell.json: a Product Studio slice from GitHub issue #17 at spec-ready, with the contract
// engineer's question open, changed as given (a nil value is written as null).
func (f *fx) productCell(changes map[string]any) {
	cell := map[string]any{"ticket_id": amendTicket, "slice_id": "SLICE-009", "stage": "spec-ready", "risk": "High",
		"product":       map[string]any{"slice_id": "SLICE-009", "revision": 1, "issue": map[string]any{"number": 17, "repository": "acme/widgets"}},
		"spec_question": map[string]any{"text": amendQuestion, "at": "2026-12-01T09:00:00Z"}}
	for k, v := range changes {
		cell[k] = v
	}
	f.p.Record(".factory/worktrees/"+amendTicket+"/cell.json", cell)
}

// stopFor is the belt's stop for a person (as 0.38.1 run.py next_step names it) at the ticket's stage.
func (f *fx) stopFor(needs, stage string) {
	f.steps[amendTicket] = explain.Step{Action: "stop", Stop: true, Needs: explain.Ptr(needs), Stage: explain.Ptr(stage), Reason: "It stopped for a person."}
}

// listed is decide on the ticket, changing no file.
func (f *fx) listed() (*Listing, *Ticket) {
	f.t.Helper()
	before := snapshot(f.t, f.p.Dir)
	var l Listing
	f.p.Mach("decide", amendTicket).OK().Into(&l)
	if !mapsEqual(before, snapshot(f.t, f.p.Dir)) {
		f.t.Fatal("decide changed a file")
	}
	if len(l.Tickets) != 1 {
		f.t.Fatalf("want one ticket waiting: %+v", l)
	}
	checkRecord(f.t, l.Tickets[0])
	return &l, l.Tickets[0]
}

type keyed struct {
	key         string
	recommended bool
}

// recommended is the options and whether each is recommended, without Park (checkRecord holds Park to its place).
func recommended(item *Ticket) []keyed {
	var out []keyed
	for _, o := range item.Options {
		if o.Key != "park" {
			out = append(out, keyed{o.Key, o.Recommended})
		}
	}
	return out
}

func TestTheContractEngineersQuestionIsRecommendedForAnsweringHereUnlessTheSettingSaysOtherwise(t *testing.T) {
	cases := []struct {
		name     string
		setting  any // product.operator_decisions; nil: not set
		changes  map[string]any
		want     []keyed
		basis    string
		why      string // in the rule's words
		does     map[string][]string
		doesNot  map[string][]string
		readsAs  string // the setting as decide reads it
		answerAt int
	}{
		{name: "by default", want: []keyed{{"answer", true}, {"ask", false}}, basis: "rule", why: "the work carries on at once",
			does:    map[string][]string{"answer": {"amends the slice's spec", "issue #17 of acme/widgets", "mach:question", "The work carries on at once."}},
			doesNot: map[string][]string{"answer": {"Nothing is written to the slice's issue"}}},
		{name: "an unknown value reads as notify", setting: "something else", want: []keyed{{"answer", true}, {"ask", false}}, basis: "rule"},
		{name: "ask", setting: "ask", want: []keyed{{"ask", false}, {"answer", false}}, basis: "judgement",
			does: map[string][]string{"answer": {"amends the slice's spec"}}},
		{name: "product-manager", setting: "product-manager", want: []keyed{{"ask", true}, {"answer", false}}, basis: "rule",
			why: "product manager's to settle", does: map[string][]string{"answer": {"Nothing is written to the slice's issue."}}},
		{name: "once sent to the product manager", want: []keyed{{"wait", false}, {"answer", false}}, basis: "judgement",
			changes: map[string]any{"spec_question": map[string]any{"text": amendQuestion,
				"ask": map[string]any{"by": "Erin Eng", "at": "2026-12-01T09:30:00Z", "posted_at": "2026-12-01T09:31:00Z"}}}},
		{name: "a slice without an issue", changes: map[string]any{"product": map[string]any{"slice_id": "SLICE-009", "revision": 1}},
			want: []keyed{{"answer", true}, {"ask", false}}, basis: "rule",
			does: map[string][]string{"answer": {"no GitHub issue, so nothing is posted"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFx(t)
			if tc.setting != nil {
				f.config(map[string]any{"product": map[string]any{"operator_decisions": tc.setting}})
			}
			f.productCell(tc.changes)
			f.stopFor("product-answer", "spec-ready")
			_, item := f.listed()
			if item.State != "product-answer" || !slices.Equal(recommended(item), tc.want) {
				t.Fatalf("%s: %v", item.State, recommended(item))
			}
			if item.Recommendation.Basis != tc.basis || (tc.basis == "judgement" && item.Recommendation.Why != "") ||
				!strings.Contains(item.Recommendation.Why, tc.why) {
				t.Errorf("recommendation %+v", item.Recommendation)
			}
			for key, said := range tc.does {
				for _, s := range said {
					if !strings.Contains(optionOf(item, key).Does, s) {
						t.Errorf("%s does not say %q: %q", key, s, optionOf(item, key).Does)
					}
				}
			}
			for key, said := range tc.doesNot {
				for _, s := range said {
					if strings.Contains(optionOf(item, key).Does, s) {
						t.Errorf("%s says %q: %q", key, s, optionOf(item, key).Does)
					}
				}
			}
		})
	}
}

func TestAmendmentsThatStandAreShownAsDataWithUndoOfferedAndNeverRecommended(t *testing.T) {
	f := newFx(t)
	f.productCell(map[string]any{"spec_question": nil, "stage": "planned",
		"amendments": []any{amendment(1, "SLICE-002", map[string]any{"by": "Dana Smith", "at": "2026-12-01T11:10:00Z", "words": nil}, nil),
			amendment(2, "SLICE-002", nil, nil)}})
	f.write(amendTicket, "build.json", map[string]any{"loop": 0, "tasks": []any{map[string]any{"id": "T01", "status": "pending"}}})
	f.lifecycle(amendTicket, map[string]any{"station": "build", "type": "gate.evaluated",
		"data": map[string]any{"gate": "build.edit-task", "outcome": "refuse", "reason_code": "not-revising"}})
	l, item := f.listed()
	if item.State != "build-gate" {
		t.Fatalf("state %s", item.State)
	}
	shown := item.Situation.Amendments
	if len(shown) != 1 || shown[0].N != 2 {
		t.Fatalf("only the amendment that stands is shown: %+v", shown)
	}
	change := shown[0]
	if change.Label != "SLICE-009 r1 + amendment 2" || change.By != "Dana Smith" || change.Words != amendWords || change.Told != "not yet" ||
		len(change.Moved) != 1 || !slices.Equal(change.Moved[0].IDs, []string{"FR-07", "FR-08"}) || change.Moved[0].To != "SLICE-002" {
		t.Errorf("%+v", change)
	}
	if !strings.Contains(change.Difference, "full difference is in the ticket's record: .factory/worktrees/17/cell.json") {
		t.Error(change.Difference)
	}
	ks := keys(item)
	undo := optionOf(item, "amend-undo")
	if undo == nil || !undo.Do || ks[len(ks)-1] != "amend-undo" || slices.Contains(ks, "abandon") {
		t.Fatalf("%v", ks)
	}
	for _, o := range item.Options {
		if (o.Key == "amend" || o.Key == "amend-undo") && o.Recommended {
			t.Errorf("%s is recommended", o.Key)
		}
	}
	if !slices.Contains(DataFields, "situation.amendments[].words") {
		t.Error("a person's words are not named as data")
	}
	if !strings.Contains(l.Words(), "SLICE-009 r1 + amendment 2, decided by Dana Smith") {
		t.Error(l.Words())
	}
}

// What decide says of the product manager being told, read from the record intake writes on the amendment.
func TestWhetherTheProductManagerWasToldIsReadFromTheAmendment(t *testing.T) {
	cases := []struct {
		told    any
		product any
		want    string
		url     bool
	}{
		{nil, nil, "not yet", false},
		{map[string]any{"issue": 17, "url": "https://github.com/acme/widgets/issues/17", "at": "2026-12-01T12:00:00Z"}, nil, "told", true},
		{map[string]any{"problem": "GitHub could not be reached.", "attempts": 1, "at": "2026-12-01T12:00:00Z"}, nil, "trying again", false},
		{map[string]any{"problem": "GitHub could not be reached.", "attempts": 5, "gave_up": true}, nil, "not posted", false},
		{nil, map[string]any{"slice_id": "SLICE-009", "revision": 1}, "no GitHub issue", false},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			f := newFx(t)
			changes := map[string]any{"amendments": []any{amendment(1, "SLICE-002", nil, tc.told)}}
			if tc.product != nil {
				changes["product"] = tc.product
			}
			f.productCell(changes)
			f.stopFor("product-answer", "spec-ready")
			_, item := f.listed()
			shown := item.Situation.Amendments
			if len(shown) != 1 || shown[0].Told != tc.want || (shown[0].ToldURL != nil) != tc.url {
				t.Errorf("%+v", shown)
			}
		})
	}
}

func TestANewestAmendmentUndoneOffersNoUndoAndAScopeChangeOnlyBeforeTheMerge(t *testing.T) {
	f := newFx(t)
	f.productCell(map[string]any{"spec_question": nil,
		"amendments": []any{amendment(1, "SLICE-002", map[string]any{"by": "Dana Smith", "at": "2026-12-01T11:10:00Z"}, nil)}})
	f.stopFor("adr-fix", "spec-ready")
	_, item := f.listed()
	if item.State != "adr-fix" || optionOf(item, "amend-undo") != nil || optionOf(item, "amend") == nil || len(item.Situation.Amendments) != 0 {
		t.Fatalf("%s %v %+v", item.State, keys(item), item.Situation.Amendments)
	}
	// Merged: the slice was built with the amendment, which is still said; its scope is no longer changed here.
	f.productCell(map[string]any{"spec_question": nil, "stage": "merged", "merged": map[string]any{"already_on_main": true},
		"amendments": []any{amendment(1, "SLICE-002", nil, nil)}})
	f.steps[amendTicket] = explain.Step{Action: "cleanup", Stage: explain.Ptr("merged"), Reason: "Merged."}
	_, item = f.listed()
	if item.State != "already-on-main" || optionOf(item, "amend") != nil || optionOf(item, "amend-undo") != nil {
		t.Fatalf("%s %v", item.State, keys(item))
	}
	if len(item.Situation.Amendments) != 1 || item.Situation.Amendments[0].N != 1 {
		t.Errorf("%+v", item.Situation.Amendments)
	}
}

// The person running the Factory decides any ticket's scope where it stands, one groomed here as much as a Product
// Studio slice (the owner, 2026-12-06): no return to the interview.
func TestATicketGroomedHereIsOfferedAScopeChangeToo(t *testing.T) {
	f := newFx(t)
	f.productCell(map[string]any{"spec_question": nil, "product": nil})
	f.stopFor("adr-fix", "spec-ready")
	_, item := f.listed()
	if o := optionOf(item, "amend"); o == nil || strings.Contains(o.Does, "product manager") || !strings.Contains(o.Does, "no return to the interview") {
		t.Errorf("%v %+v", keys(item), o)
	}
}

func TestTheQuestionOffersUndoBesideTheAnswerButNotASecondWayToChangeTheScope(t *testing.T) {
	f := newFx(t)
	f.productCell(map[string]any{"amendments": []any{amendment(1, "SLICE-002", nil, nil)}})
	f.stopFor("product-answer", "spec-ready")
	_, item := f.listed()
	var all []string
	for _, o := range item.Options {
		all = append(all, o.Key)
	}
	if !slices.Equal(all, []string{"answer", "ask", "amend-undo", "park"}) || !item.Options[0].Recommended {
		t.Errorf("%v", all)
	}
}

// ---- ActTest: decide do carries "amend" and "amend-undo" out through the intent station ----

// intentStandIn answers amend-open and amend-undo as the real intent station does (internal/work cmd_amend.go): it
// records the decision, or marks the newest amendment undone, and answers RECORDED or UNDONE.
func (f *fx) intentStandIn() {
	f.answers["intent amend-open"] = map[string]any{"status": "RECORDED", "ticket_id": amendTicket, "by": "Dana Smith", "stage": "spec-ready",
		"amendment_open": map[string]any{"by": "Dana Smith", "at": "2026-12-04T09:00:00+00:00", "recorded_by": "floor"},
		"next":           "The contract engineer amends the spec to carry out exactly this decision (mach intent spec-amend), then plans the ticket from the amended spec."}
	f.answers["intent amend-undo"] = map[string]any{"status": "UNDONE", "ticket_id": amendTicket, "amendment": 1, "by": "Dana Smith",
		"label": "SLICE-009 r1 + amendment 1 undone", "stage": "spec-ready", "commit": nil}
}

func TestChangingTheScopeNeedsTheirWordsAndRunsAmendOpenWithTheirName(t *testing.T) {
	f := newFx(t)
	f.intentStandIn()
	f.productCell(map[string]any{"spec_question": nil})
	f.stopFor("adr-fix", "spec-ready")
	if msg := f.refusedDo("needs-reason", amendTicket, "amend", "--by", "Dana Smith"); !strings.Contains(msg, "own words") {
		t.Error(msg)
	}
	if len(f.calls) != 0 {
		t.Fatalf("a refused decision ran %v", f.calls)
	}
	r := f.do(amendTicket, "amend", "--by", "Dana Smith", "--reason", "Move FR-07 and FR-08 to SLICE-008.", "--via", "floor")
	want := []string{"intent", "amend-open", amendTicket, "--by=Dana Smith", "--words=Move FR-07 and FR-08 to SLICE-008.", "--via=floor"}
	if !r.Done || len(f.calls) != 1 || !slices.Equal(f.calls[0], want) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !strings.Contains(r.Now, "amends the slice's spec") || r.Station == nil || r.Station.Name != "intent" || r.Station.Command != "amend-open" {
		t.Errorf("%+v", r)
	}
}

// A refusal of the intent station is the answer, under its own code, and nothing is recorded.
func TestTheIntentStationsRefusalOfAScopeChangeIsPassedOnUnderItsCode(t *testing.T) {
	f := newFx(t)
	f.productCell(map[string]any{"spec_question": nil})
	f.stopFor("adr-fix", "spec-ready")
	f.refuse["intent amend-open"] = refusal.New("decisions-to-product-manager", "This project sends decisions about a slice's scope to the product manager.").
		Then("To decide in the Factory, set it to 'notify' or 'ask'.")
	msg := f.refusedDo("decisions-to-product-manager", amendTicket, "amend", "--by", "Dana Smith", "--reason", "Move FR-07 and FR-08 to SLICE-008.")
	if !strings.Contains(msg, "nothing was recorded") {
		t.Error(msg)
	}
}

func TestUndoRunsAmendUndoWithOptionalWordsAndTellsTheProductManagerAtOnce(t *testing.T) {
	f := newFx(t)
	f.intentStandIn()
	var told []string
	f.n.TellAmendments = func(c *cli.Call, id string) (jsontext.Value, error) {
		told = append(told, id)
		return jsontext.Value(`{"told":1,"problems":0}`), nil
	}
	f.rebuild()
	f.productCell(map[string]any{"spec_question": nil, "amendments": []any{amendment(1, "SLICE-002", nil, nil)}})
	f.stopFor("adr-fix", "spec-ready")
	r := f.do(amendTicket, "amend-undo", "--by", "Dana Smith")
	if !r.Done || len(f.calls) != 1 || !slices.Equal(f.calls[0], []string{"intent", "amend-undo", amendTicket, "--by=Dana Smith", "--via=terminal"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !slices.Equal(told, []string{amendTicket}) {
		t.Errorf("told %v", told)
	}
	var counts map[string]int
	if err := json.Unmarshal(r.Told, &counts); err != nil || counts["told"] != 1 || counts["problems"] != 0 {
		t.Errorf("told %s", r.Told)
	}
	// Their words, when they give them, go to the station as --words.
	f.calls = nil
	f.productCell(map[string]any{"spec_question": nil, "amendments": []any{amendment(1, "SLICE-002", nil, nil)}})
	f.do(amendTicket, "amend-undo", "--by", "Lee Park", "--reason", "We keep the add-document part here after all.")
	if len(f.calls) != 1 || f.calls[0][len(f.calls[0])-1] != "--words=We keep the add-document part here after all." {
		t.Errorf("%v", f.calls)
	}
	// A write to the issue that fails is said with the answer; the next pull tries it again.
	f.n.TellAmendments = func(c *cli.Call, id string) (jsontext.Value, error) {
		return nil, refusal.New("tracker-failed", "GitHub could not be reached.")
	}
	f.rebuild()
	f.calls = nil
	f.productCell(map[string]any{"spec_question": nil, "amendments": []any{amendment(1, "SLICE-002", nil, nil)}})
	r = f.do(amendTicket, "amend-undo", "--by", "Kim Lee")
	if !r.Done || !strings.Contains(string(r.Told), "GitHub could not be reached.") {
		t.Errorf("%+v %s", r, r.Told)
	}
}
