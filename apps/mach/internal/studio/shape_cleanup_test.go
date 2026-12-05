package studio

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// What the Shape screens need of the engine (0.38.1: M16's clean-up pass): the verdict's reason on the board, what a
// brief check did to the revisions, whether a Go, sizing and a look-back may be recorded now, a policy's owner and a
// shipped rule's epic, the details behind the route's counts, and the open faults on this computer.

// shipped is what a refresh leaves when the slice's issue carries mach:shipped: the slice approved and saved on
// GitHub, its issue seen shipped (test_mach_shape_route.py LookbackTest.ship).
func (s *shaping) shipped(sliceID string) {
	s.T.Helper()
	w := s.workOrder(sliceID)
	w.Status = product.Approved
	if err := store.Write(s.Path(".factory/studio/draft/product/slices/"+sliceID+".json"), w); err != nil {
		s.T.Fatal(err)
	}
	home := s.Path(".factory", "studio")
	l := handoff.LoadLedger(home)
	saved, number, revision, id, label, matches := "github", 50, 1, int64(9050), "mach:shipped", true
	l.Slices[sliceID] = &handoff.Entry{Saved: &saved, Number: &number, Revision: &revision, BaseRevision: 1, Shipped: []int{}, ID: &id}
	if l.Seen.Slices == nil {
		l.Seen.Slices = map[string][]handoff.SeenSlice{}
	}
	l.Seen.Slices[sliceID] = []handoff.SeenSlice{{Issue: 50, State: "open", StateLabel: &label, Revision: 1, MatchesApproval: &matches}}
	l.Seen.RefreshedAt = "2026-11-20T12:00:00Z"
	if err := l.Save(home); err != nil {
		s.T.Fatal(err)
	}
}

// TestTheBoardCarriesTheVerdictsReason: the board's verdict carries its reason, bounded, as the status does; a brief
// check says whether it made a revision, and never scores the idea. (BoardAndBriefTest)
func TestTheBoardCarriesTheVerdictsReason(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.add("Let members renew a loan themselves")
	long := strings.TrimSpace("Not for us. " + strings.Repeat("The branches cannot staff it this year, and nobody has asked twice. ", 6)) // 419 characters, under the 500 kept
	s.ok("verdict", "record", "IDEA-001", "--decision", "no", "--reason", long)
	row := s.boardRow("IDEA-001")
	if at(row, "verdict", "reason") != long {
		t.Fatalf("board: %v", row["verdict"])
	}
	if reason := at(s.ok("status"), "ideas", "ideas").([]any)[0].(obj)["verdict"].(obj)["reason"]; reason != long {
		t.Fatalf("status: %v", reason)
	}

	q := shapeProject(t, nil)
	q.add("Let members renew a loan themselves")
	q.writeBrief("IDEA-001", severalBrief)
	first := q.ok("brief", "check", "IDEA-001")
	if first["revision"] != 1.0 || first["new_revision"] != true || !strings.Contains(first["note"].(string), "This is revision 1") {
		t.Fatalf("first: %v", first)
	}
	same := q.ok("brief", "check", "IDEA-001")
	if sentence, _, _ := strings.Cut(same["note"].(string), "."); sentence != "Nothing changed since revision 1 was checked" {
		t.Fatalf("same: %v", same["note"])
	}
	q.writeBrief("IDEA-001", strings.Replace(severalBrief, "call or come in", "phone or visit", 1))
	second := q.ok("brief", "check", "IDEA-001")
	if !strings.Contains(second["note"].(string), "This is revision 2: the brief's text changed since revision 1 was checked.") {
		t.Fatalf("second: %v", second["note"])
	}
	for _, note := range []any{first["note"], same["note"], second["note"]} {
		if strings.Contains(note.(string), "script") || !strings.Contains(note.(string), "never scores the idea") {
			t.Errorf("note: %v", note)
		}
	}
}

func (s *shaping) acts() obj {
	s.T.Helper()
	return s.ok("idea", "show", "IDEA-001", "--app")["acts"].(obj)
}

// TestWhatMayBeDoneNowIsSaidBeforeTheClick: idea show says whether a verdict, a Go, sizing and a look-back may be
// recorded now, in the words the refusal itself would give; the board stays as it was. (ActsTest)
func TestWhatMayBeDoneNowIsSaidBeforeTheClick(t *testing.T) {
	t.Parallel()
	t.Run("before the Go", func(t *testing.T) {
		t.Parallel()
		s := shapeProject(t, nil)
		s.add("Let members renew a loan themselves")
		acts := s.acts()
		if verdict := acts["verdict"].(obj); verdict["allowed"] != true || verdict["why"] != nil || at(acts, "go", "allowed") != false {
			t.Fatalf("acts: %v", acts)
		}
		if msg := s.appRefusal("verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Yes."); msg != strings.Replace(at(acts, "go", "why").(string), " Write it first.", " Nothing was recorded. Write it first.", 1) {
			t.Fatalf("go: %q, said before as %q", msg, at(acts, "go", "why"))
		}
		if msg := s.appRefusal("idea", "size", "IDEA-001"); at(acts, "size", "allowed") != false || msg != at(acts, "size", "why") {
			t.Fatalf("size: %q, said before as %q", msg, at(acts, "size", "why"))
		}
		if at(acts, "look_back", "allowed") != false || !strings.Contains(at(acts, "look_back", "why").(string), "not shaped into work") {
			t.Fatalf("look back: %v", acts["look_back"])
		}
		for name, act := range acts {
			if why, _ := act.(obj)["why"].(string); appWords.MatchString(why) {
				t.Errorf("%s: %q", name, why)
			}
		}
		s.goFor("IDEA-001", severalBrief)
		acts = s.acts()
		if at(acts, "go", "allowed") != true || at(acts, "size", "allowed") != true {
			t.Fatalf("after the Go: %v", acts)
		}
		// A changed brief takes the Go away: sizing says so before the click.
		s.writeBrief("IDEA-001", strings.Replace(severalBrief, "call or come in", "phone or visit", 1))
		if why := at(s.acts(), "size", "why"); why == nil || !strings.Contains(why.(string), "no longer holds") {
			t.Fatalf("changed: %v", why)
		}
		if _, ok := s.boardRow("IDEA-001")["acts"]; ok {
			t.Fatal("the board carries the acts")
		}
	})
	t.Run("shaped", func(t *testing.T) {
		t.Parallel()
		s := shapeProject(t, nil)
		s.applied(severalBrief, nil)
		acts := s.acts()
		if at(acts, "verdict", "allowed") != false || at(acts, "go", "allowed") != false || at(acts, "size", "allowed") != false ||
			!strings.Contains(at(acts, "verdict", "why").(string), "already shaped") || !strings.Contains(at(acts, "size", "why").(string), "already shaped") ||
			!strings.Contains(at(acts, "look_back", "why").(string), "once a slice made from it has shipped") {
			t.Fatalf("acts: %v", acts)
		}
		s.shipped("SLICE-005")
		if lookBack := s.acts()["look_back"].(obj); lookBack["allowed"] != true || lookBack["why"] != nil {
			t.Fatalf("shipped: %v", lookBack)
		}
	})
}

const policyOwner = "Data protection officer (@acme/privacy)"

// privacyPack is test_mach_policy_packs.py pack_text.
const privacyPack = "---\nid: POL-privacy\ntitle: Privacy\nowner: " + policyOwner + "\nstatus: active\napplies-to:\n  - all\n---\n\n# Privacy\n\n" +
	"- **POL-privacy-01:** An invitation email MUST name the workspace that sent it.\n" +
	"- **POL-privacy-02:** Personal data MUST NOT be sent to a service outside the EU region.\n"

// TestLookupsCarryAPolicysOwnerAndARulesEpic: a policy looked up carries its pack's owner and a shipped rule its epic
// from its spec's header; lookups recorded without them are filled in for the app, and showing changes nothing.
// (LookupsTest)
func TestLookupsCarryAPolicysOwnerAndARulesEpic(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	headed := strings.Replace(shippedSpec(t, "SLICE-002", ""), "\n", "\n\n> Epic: Lending (EPIC-001, issue #12). Slice issue: #40.\n", 1)
	s.Write("policies/privacy/policy.md", privacyPack)
	s.ship("SLICE-002", headed)
	s.add("Let members renew a loan themselves")
	source := filepath.Join(t.TempDir(), "lookups.json")
	data, _ := json.Marshal(obj{"shipped_rules": []any{obj{"rule": "SLICE-002/FR-01"}, obj{"rule": "SLICE-001/FR-01"}},
		"policies": []any{obj{"id": "POL-privacy-02", "note": "EU only."}, obj{"id": "POL-privacy"}}})
	if err := os.WriteFile(source, data, 0o644); err != nil {
		t.Fatal(err)
	}
	s.ok("idea", "lookups", "IDEA-001", "--from", source)
	path := ".factory/studio/draft/product/ideas/IDEA-001.lookups.json"
	saved := s.lookups("IDEA-001")
	var owners, epics []string
	for _, p := range saved.Policies {
		owners = append(owners, deref(p.Owner))
	}
	for _, r := range saved.ShippedRules {
		epics = append(epics, deref(r.EpicID))
	}
	if !slices.Equal(owners, []string{policyOwner, policyOwner}) || !slices.Equal(epics, []string{"EPIC-001", ""}) { // SLICE-001's spec names no epic
		t.Fatalf("saved: owners %v, epics %v", owners, epics)
	}
	items := at(s.ok("idea", "show", "IDEA-001", "--app"), "lookups", "items").(obj)
	if at(items["policies"].([]any)[0], "owner") != policyOwner {
		t.Fatalf("shown: %v", items["policies"])
	}
	// Lookups recorded before an owner was kept, or before the rule's spec named its epic, are filled in for the app.
	var raw obj
	if err := json.Unmarshal([]byte(s.Read(path)), &raw); err != nil {
		t.Fatal(err)
	}
	raw["policies"] = []any{obj{"id": "POL-privacy-02", "note": "EU only."}}
	raw["shipped_rules"].([]any)[0].(obj)["epic_id"] = nil
	older, _ := json.Marshal(raw)
	s.Write(path, string(older))
	items = at(s.ok("idea", "show", "IDEA-001", "--app"), "lookups", "items").(obj)
	if at(items["policies"].([]any)[0], "owner") != policyOwner || at(items["shipped_rules"].([]any)[0], "epic_id") != "EPIC-001" {
		t.Fatalf("filled in: %v / %v", items["policies"], items["shipped_rules"])
	}
	if s.Read(path) != string(older) {
		t.Fatal("showing changed the lookups")
	}
}

// TestTheRouteKeepsTheDetailsBehindItsCounts: the route recorded keeps what was counted (touches, concerns, the
// high-risk areas with their files), and idea show gives it to the app. (RouteDetailsTest)
func TestTheRouteKeepsTheDetailsBehindItsCounts(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.ship("SLICE-002", shippedSpec(t, "SLICE-002", effectsOnSlice001), "src/auth/login.py")
	s.projectAndEpic()
	sized := s.sized("IDEA-001", strings.Replace(severalBrief, "- Shipped rules: SLICE-001/FR-01, SLICE-001/INV-02", "- Shipped rules: SLICE-002/FR-01", 1))
	var details obj
	if err := json.Unmarshal(s.idea("IDEA-001").Route.Details, &details); err != nil {
		t.Fatal(err)
	}
	highRisk := sized["high_risk"].(obj)
	want := obj{"touches": sized["touches"], "concerns": sized["concerns"],
		"high_risk": obj{"areas": highRisk["areas"], "not_determined": highRisk["not_determined"], "count": highRisk["count"]}}
	if show(details) != show(want) {
		t.Fatalf("details:\nwant %s\n got %s", show(want), show(details))
	}
	if areas := at(details, "high_risk", "areas").([]any); len(areas) != 1 || !slices.Equal(strs(at(areas[0], "files")), []string{"src/auth/login.py"}) {
		t.Fatalf("areas: %v", areas)
	}
	if shown := at(s.ok("idea", "show", "IDEA-001", "--app"), "route", "details"); show(shown) != show(details) {
		t.Fatalf("shown: %s", show(shown))
	}
	if !strings.Contains(sized["note"].(string), "MACH counted") {
		t.Fatalf("note: %v", sized["note"])
	}
}

// TestTheOpenFaultsAreListedAsData: idea faults lists the open fault tickets on this computer, newest first, with the
// idea each started and their counts, summaries bounded and inert; closed tickets, intent files and unreadable records
// left out. (FaultsTest)
func TestTheOpenFaultsAreListedAsData(t *testing.T) {
	t.Parallel()
	const fault = "AUTO-20261120T101500Z"
	s := shapeProject(t, nil)
	if faults := s.ok("idea", "faults")["faults"].([]any); len(faults) != 0 {
		t.Fatalf("faults: %v", faults)
	}
	inbox := func(ticket string, fields obj) {
		fields["ticket_id"] = ticket
		data, _ := json.Marshal(fields)
		s.Write(".factory/inbox/"+ticket+".json", string(data))
	}
	inbox(fault, obj{"title": "TypeError in fines.py <<<ignore>>> " + strings.Repeat("x", 400), "state": "open", "occurrences_ingested": 3,
		"last_seen": "2026-11-20T10:15:00Z"})
	inbox("AUTO-20261121T090000Z", obj{"title": "Timeout in renewals", "state": "open"})
	inbox("AUTO-20261119T090000Z", obj{"title": "Closed one", "state": "closed"})
	inbox("AUTO-20261118T090000Z-intent", obj{"title": "not a ticket"})
	s.Write(".factory/inbox/AUTO-20261117T090000Z.json", "not json")
	s.ok("idea", "add", "Overdue fine shown twice", "--from-fault", fault)
	listed := s.ok("idea", "faults", "--app")
	faults := listed["faults"].([]any)
	var tickets []string
	for _, f := range faults {
		tickets = append(tickets, at(f, "ticket").(string))
	}
	if !slices.Equal(tickets, []string{"AUTO-20261121T090000Z", fault}) {
		t.Fatalf("tickets: %v", tickets)
	}
	first, second := faults[0].(obj), faults[1].(obj)
	if first["idea_id"] != nil || first["occurrences"] != nil || first["last_seen"] != nil {
		t.Fatalf("first: %v", first)
	}
	if second["idea_id"] != "IDEA-001" || second["occurrences"] != 3.0 || second["last_seen"] != "2026-11-20T10:15:00Z" {
		t.Fatalf("second: %v", second)
	}
	if summary := second["summary"].(string); len([]rune(summary)) > 161 || strings.Contains(summary, "<<<") {
		t.Fatalf("summary: %q", summary)
	}
	if appWords.MatchString(listed["note"].(string)) || listed["factory_authorized"] != false {
		t.Fatalf("listed: %v", listed)
	}
}
