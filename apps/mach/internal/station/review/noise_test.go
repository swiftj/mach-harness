package review

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func nit(n int) map[string]any {
	return map[string]any{"severity": "note", "weight": "nit", "title": fmt.Sprintf("Nit number %d", n), "detail": "A clearer variable name would read better in this function."}
}

func important(changes map[string]any) map[string]any {
	f := map[string]any{"severity": "note", "weight": "important", "title": "Weak test for FR-02", "detail": "The test would pass if the seat were never held."}
	for k, v := range changes {
		f[k] = v
	}
	return f
}

func TestAWeightIsForANoteAndIsImportantOrNit(t *testing.T) {
	t.Parallel()
	r := started(t)
	has(t, r.bad("findings-invalid", "architecture", findings(blocker(map[string]any{"weight": "important"}))), "'weight' is for a note")
	has(t, r.bad("findings-invalid", "architecture", findings(important(map[string]any{"weight": "minor"}))), "must be 'important' or 'nit'")
	sec := nit(1)
	sec["class"], sec["impact"] = "security", "low"
	has(t, r.bad("findings-invalid", "architecture", findings(sec)), "never a nit")
	low := nit(1)
	low["impact"] = "low"
	has(t, r.bad("findings-invalid", "security", findings(low)), "never a nit")
	r.vote("architecture", note(nil), important(nil))
	stored := r.readJSON(filepath.Join(r.round, "votes", "architecture.json"))
	if _, ok := stored["findings"].([]any)[0].(map[string]any)["weight"]; ok {
		t.Fatal("an unweighted note gained a weight")
	}
	eq(t, stored["findings"].([]any)[1].(map[string]any)["weight"].(string), "important", "weight kept")
	if _, ok := stored["nits_dropped"]; ok {
		t.Fatal("nothing dropped, nothing said")
	}
}

func TestTheDefaultCapKeepsTheFirstFiveNitsInTheSeatsOrder(t *testing.T) {
	t.Parallel()
	r := started(t)
	done := r.vote("product", nit(1), blocker(nil), nit(2), important(nil), nit(3), nit(4), nit(5), nit(6), note(nil), nit(7))
	eq(t, num(done["nits_dropped"]), 2, "dropped")
	eq(t, num(done["nit_cap"]), 5, "cap")
	var titles []string
	for _, f := range r.readJSON(filepath.Join(r.round, "votes", "product.json"))["findings"].([]any) {
		titles = append(titles, f.(map[string]any)["title"].(string))
	}
	eq(t, strings.Join(titles, "|"), "Nit number 1|Email is never validated|Nit number 2|Weak test for FR-02|Nit number 3|Nit number 4|Nit number 5|README could say more", "kept")
}

func TestTheCapIsASettingAndNeverDropsABlockerOrAnImportantNote(t *testing.T) {
	t.Parallel()
	for _, cap := range []int{2, 0} {
		r := verified(t)
		r.config(map[string]any{"review": map[string]any{"nit_cap": cap}})
		r.start()
		r.vote("architecture", blocker(nil), nit(1), nit(2), nit(3), nit(4), important(nil), note(nil))
		stored := r.readJSON(filepath.Join(r.round, "votes", "architecture.json"))
		nits, blockers, notes := 0, 0, 0
		for _, f := range stored["findings"].([]any) {
			m := f.(map[string]any)
			switch {
			case m["weight"] == "nit":
				nits++
			case m["severity"] == "blocker":
				blockers++
			default:
				notes++
			}
		}
		eq(t, nits, cap, "nits kept")
		eq(t, blockers, 1, "blockers")
		eq(t, notes, 2, "important notes")
		eq(t, num(stored["nits_dropped"]), 4-cap, "dropped")
	}
}

func TestFindingsMDListsImportantNotesAndTheKeptNitsWithTheCount(t *testing.T) {
	t.Parallel()
	r := begin(t, "", map[string]any{"review": map[string]any{"nit_cap": 1}})
	r.vote("architecture", important(nil), nit(1), nit(2), nit(3))
	r.vote("security")
	r.vote("product", note(nil))
	r.tally()
	data, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	text := string(data)
	notes, nits := strings.Index(text, "## Notes: do not block"), strings.Index(text, "## Nits: do not block")
	if notes < 0 || nits < notes || strings.Index(text, "Weak test for FR-02") < notes || strings.Index(text, "Nit number 1") < nits {
		t.Fatalf("sections out of order:\n%s", text)
	}
	if strings.Contains(text, "Nit number 2") {
		t.Fatal("a dropped nit is listed")
	}
	has(t, text, "- 2 more nits from the architecture seat not listed: review.nit_cap keeps 1 per seat.")
}

// No vote, threshold, veto or round rule depends on a note or its weight.
func TestTheTallyIsIdenticalWithAndWithoutNits(t *testing.T) {
	t.Parallel()
	patterns := map[string]map[string][]map[string]any{
		"everyone approves":            {},
		"one seat rejects":             {"architecture": {blocker(nil)}},
		"two seats reject":             {"architecture": {blocker(nil)}, "product": {blocker(nil)}},
		"security seat veto":           {"security": {blocker(nil)}},
		"high-impact security blocker": {"product": {security("high", nil)}},
	}
	keys := []string{"outcome", "approvals", "approvals_needed", "votes", "blockers", "security_veto", "security_blockers", "vetoing",
		"blockers_by_seat", "exceptable", "human_approval_required"}
	decide := func(pattern map[string][]map[string]any, withNits bool) map[string]any {
		r := begin(t, "", nil)
		for _, role := range panel3 {
			items := append([]map[string]any{}, pattern[role]...)
			if withNits {
				for n := 1; n <= 8; n++ {
					items = append(items, nit(n))
				}
				items = append(items, important(nil))
			}
			r.vote(role, items...)
		}
		r.tally()
		d := r.roundDecision()
		out := map[string]any{}
		for _, k := range keys {
			out[k] = d[k]
		}
		return out
	}
	for name, pattern := range patterns {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if a, b := decide(pattern, true), decide(pattern, false); !reflect.DeepEqual(a, b) {
				t.Fatalf("with nits %v\nwithout %v", a, b)
			}
		})
	}
}
