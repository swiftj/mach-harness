package studio

import (
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
	"mach/internal/studio/studiotest"
	"mach/internal/testkit"
)

// A change to what has shipped, the chain from outcome to what shipped, what a slice made from an idea serves, the
// app's words, and the instructions' commands (0.38.1: shape_route.py), through the whole tree.

func (s *shaping) lookups(id string) shape.Lookups {
	s.T.Helper()
	var l shape.Lookups
	if err := store.Read(s.Path(".factory/studio/draft/product/ideas/"+id+".lookups.json"), &l); err != nil {
		s.T.Fatal(err)
	}
	return l
}

// TestAChangeStartsFromAShippedRuleWithItsDependents: a change names a shipped rule in force; its idea's lookups hold
// the rule, the rules of the slices that declared it kept, and the rules it took the place of; its starter brief is the
// product manager's to fill in, and goes through the same check, verdict and sizing as any idea. (ChangeTest)
func TestAChangeStartsFromAShippedRuleWithItsDependents(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.ship("SLICE-002", shippedSpec(t, "SLICE-002", effectsOnSlice001))
	if msg := s.refused("not-shipped", "idea", "change", "SLICE-009/FR-01"); !strings.Contains(msg, "not in any shipped spec") {
		t.Fatalf("%q", msg)
	}
	if msg := s.refused("not-a-rule", "idea", "change", "SLICE-001"); !strings.Contains(msg, "not a shipped rule's ID") {
		t.Fatalf("%q", msg)
	}
	if msg := s.refused("not-in-force", "idea", "change", "SLICE-001/FR-09"); !strings.Contains(msg, "SLICE-002/FR-09 took its place") {
		t.Fatalf("%q", msg)
	}
	made := s.ok("idea", "change", "SLICE-001/INV-02")
	if made["idea_id"] != "IDEA-001" || made["stage"] != "exploring" {
		t.Fatalf("made: %v", made)
	}
	if r := s.idea("IDEA-001"); r.Source.Kind != "change" || r.Source.Rule != "SLICE-001/INV-02" || r.Title != "Change SLICE-001/INV-02" {
		t.Fatalf("record: %+v", r)
	}
	l := s.lookups("IDEA-001")
	var ids []string
	for _, item := range l.ShippedRules {
		ids = append(ids, item.Rule)
	}
	if len(ids) < 2 || ids[0] != "SLICE-001/INV-02" || !slices.Contains(ids, "SLICE-002/FR-01") ||
		slices.ContainsFunc(ids[1:], func(r string) bool { return !strings.HasPrefix(r, "SLICE-002/") }) {
		t.Fatalf("lookups: %v", ids)
	}
	if note := l.ShippedRules[1].Note; note == nil || !strings.Contains(*note, "declared SLICE-001/INV-02 kept (AC-01)") {
		t.Fatalf("note: %v", note)
	}
	if starter := s.Read(".factory/studio/draft/product/briefs/IDEA-001.md"); !strings.Contains(starter, "- Shipped rules: SLICE-001/INV-02") {
		t.Fatalf("starter: %s", starter)
	}
	checked := s.ok("brief", "check", "IDEA-001")
	if checked["passes"] != false || !strings.Contains(strings.Join(strs(checked["errors"]), " "), "placeholder") { // the starter is theirs to fill in
		t.Fatalf("check: %v", checked)
	}
	if msg := s.refused("needs-go", "idea", "size", "IDEA-001"); !strings.Contains(msg, "needs a Go verdict") { // no shortcut
		t.Fatalf("%q", msg)
	}
	if msg := s.refused("brief-fails", "verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Yes."); !strings.Contains(msg, "Go needs a brief that passes") {
		t.Fatalf("%q", msg)
	}
	replaced := s.ok("idea", "change", "SLICE-002/FR-09", "--title", "Show seats differently")
	var lineage [][2]any
	for _, item := range s.lookups(replaced["idea_id"].(string)).ShippedRules {
		lineage = append(lineage, [2]any{item.Rule, item.InForce})
	}
	if !slices.Equal(lineage, [][2]any{{"SLICE-002/FR-09", true}, {"SLICE-001/FR-09", false}}) {
		t.Fatalf("lineage: %v", lineage)
	}
	if source := s.ok("idea", "show", "IDEA-001")["source"].(obj); source["kind"] != "change" || source["rule"] != "SLICE-001/INV-02" ||
		source["words"] != "A change to a rule that has shipped" || len(source) != 3 {
		t.Fatalf("source: %v", source)
	}
}

// TestAFilledInChangeIsSizedAndPublishedWithItsRule: a change filled in is decided and sized like any idea (one
// outcome, one capability, one rule: a small change), and its issue names the rule it came from. (ChangeTest)
func TestAFilledInChangeIsSizedAndPublishedWithItsRule(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/team-space", "ada-pm")
	s := shapeProject(t, gh)
	id := s.ok("idea", "change", "SLICE-001/INV-02")["idea_id"].(string)
	s.writeBrief(id, smallBrief)
	s.ok("verdict", "record", id, "--decision", "go", "--reason", "One address, one membership, stays; the message changes.")
	if out := s.ok("idea", "size", id); out["route"] != "small-change" {
		t.Fatalf("size: %v", out["route"])
	}
	s.ok("idea", "publish", id)
	var body string
	for _, i := range gh.Issues {
		if i.HasLabel(rules.ShapeIdeaLabel) {
			body = i.Body
		}
	}
	first, _, _ := strings.Cut(body, "\n")
	if !strings.Contains(first, "from=rule:SLICE-001/INV-02") {
		t.Fatalf("marker: %q", first)
	}
	if parsed := rules.ParseShapeBody(body); parsed == nil || parsed.Source != (rules.ShapeSource{Kind: "change", Rule: "SLICE-001/INV-02"}) {
		t.Fatalf("parsed: %+v", parsed)
	}
}

// TestAChangeLooksUpWhat0381LookedUp: on the product memory 0.38.1 left after its own `idea change SLICE-001/INV-02`
// (IDEA-007, from the shipped specs committed there), the same change gives the same lookups and the same starter
// brief; a replaced rule is refused with the rule that took its place (web/fixtures/idea.change*.json).
func TestAChangeLooksUpWhat0381LookedUp(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: studiotest.GitHub(t, "ideas"), Shipped: shippedAtHead, RiskFor: riskFor})}
	studiotest.Memory(p, "ideas")
	s := &shaping{Project: p}
	made := s.ok("idea", "change", "SLICE-001/INV-02", "--title", "Let one address hold two memberships")
	id := made["idea_id"].(string)
	theirs, ours := s.lookups("IDEA-007").ShippedRules, s.lookups(id).ShippedRules
	if !slices.EqualFunc(theirs, ours, func(a, b shape.LookupRule) bool {
		return a.Rule == b.Rule && a.InForce == b.InForce && deref(a.EpicID) == deref(b.EpicID) && deref(a.Note) == deref(b.Note)
	}) {
		t.Fatalf("the lookups differ from 0.38.1's:\nwant %s\n got %s", show(theirs), show(ours))
	}
	if a, b := p.Read(".factory/studio/draft/product/briefs/IDEA-007.md"), p.Read(".factory/studio/draft/product/briefs/"+id+".md"); a != b {
		t.Fatalf("the starter brief differs from 0.38.1's:\nwant %q\n got %q", a, b)
	}
	if msg := s.appRefusal("idea", "change", "SLICE-001/FR-09"); msg != "SLICE-001/FR-09 is no longer in force: SLICE-002/FR-09 took its place. Change that rule instead." {
		t.Fatalf("replaced: %q", msg)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func show(v any) string {
	data, _ := json.Marshal(v, json.Deterministic(true))
	return string(data)
}

// writeSlice writes a slice's spec and why into the draft (test_mach_product_issues.py write_slice): the fixture spec
// in the spec file the slice already has, and the fixture why.
func (s *shaping) writeSlice(id string) {
	s.T.Helper()
	name := id + "-invite-teammate.md"
	if found, _ := filepath.Glob(s.Path(".factory/studio/draft/specs/slices/" + id + "-*.md")); len(found) == 1 {
		name = filepath.Base(found[0])
	}
	s.Write(".factory/studio/draft/specs/slices/"+name, shippedSpec(s.T.(*testing.T), id, ""))
	s.Write(".factory/studio/draft/product/intents/"+id+".md", intentFor(id))
}

// intentFor is test_mach_product_issues.py intent_for: a why that passes its check.
func intentFor(id string) string {
	return "# Intent: Invite a teammate\n\n- **Slice:** " + id + " at specs/slices/" + id + "-invite-teammate.md\n- **Status:** Ready for approval\n\n" +
		"## Why\n\n- **Problem:** An admin cannot bring a colleague in.\n- **Who it is for:** A workspace admin.\n" +
		"- **Success looks like:** The colleague receives an invitation.\n\n## Goal ancestry\n\n- **Goal:** Teams can work together\n" +
		"- **Epic:** EPIC-001: Team membership\n- **Slice:** " + id + ": An admin invites one teammate.\n\n## Constraints\n\n- None.\n\n" +
		"## Risk\n\n- **Tier:** High\n- **Reason:** It grants access.\n\n## Deferred work\n\n- None.\n"
}

// TestTheChainReadsOnlyAndSaysWhatIsMissing: per outcome, the slices serving it; per slice, its requirements and
// scenarios and where it stands; per epic, that Product Studio keeps no copy of acceptance; nothing written. (ChainTest)
func TestTheChainReadsOnlyAndSaysWhatIsMissing(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.applied(severalBrief, nil)
	s.writeSlice("SLICE-005")
	files := func() []string {
		var out []string
		_ = filepath.WalkDir(s.Path(".factory"), func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				data, _ := os.ReadFile(path)
				out = append(out, path+"\x00"+string(data))
			}
			return nil
		})
		return out
	}
	before := files()
	chain := s.ok("idea", "chain", "IDEA-001")
	if after := files(); !slices.Equal(before, after) {
		t.Fatal("the chain wrote to the workspace")
	}
	rows := map[string]obj{}
	for _, row := range chain["outcomes"].([]any) {
		rows[row.(obj)["outcome"].(string)] = row.(obj)
	}
	if !slices.Equal(strs(rows["O-1"]["slices"]), []string{"SLICE-005"}) || !slices.Equal(strs(rows["O-2"]["slices"]), []string{"SLICE-006"}) ||
		!slices.Contains(strs(rows["O-1"]["missing"]), "no look-back is recorded") || rows["O-1"]["lookback"] != nil {
		t.Fatalf("outcomes: %v", rows)
	}
	bySlice := map[string]obj{}
	for _, row := range chain["slices"].([]any) {
		bySlice[row.(obj)["slice_id"].(string)] = row.(obj)
	}
	first := bySlice["SLICE-005"]
	if got := strs(at(first, "spec", "functional_requirements")); len(got) < 2 || !slices.Equal(got[:2], []string{"FR-01", "FR-02"}) {
		t.Fatalf("requirements: %v", got)
	}
	if got := strs(at(first, "spec", "scenarios")); !slices.Equal(got, []string{"AC-01", "AC-02", "AC-03"}) {
		t.Fatalf("scenarios: %v", got)
	}
	if first["progress"] != "draft" || bySlice["SLICE-006"]["spec"] != nil || !slices.Contains(strs(bySlice["SLICE-006"]["missing"]), "no spec has been written yet") {
		t.Fatalf("slices: %v", bySlice)
	}
	var epics []string
	for _, e := range chain["epics"].([]any) {
		e := e.(obj)
		epics = append(epics, e["epic_id"].(string))
		if e["acceptance"] != nil || !strings.Contains(e["missing"].(string), "keeps no copy") {
			t.Fatalf("epic: %v", e)
		}
	}
	if !slices.Equal(epics, []string{"EPIC-002", "EPIC-003"}) || chain["factory_authorized"] != false {
		t.Fatalf("epics: %v", epics)
	}
	if err := os.Remove(s.Path(".factory/studio/draft/product/slices/SLICE-006.json")); err != nil {
		t.Fatal(err)
	}
	for _, row := range s.ok("idea", "chain", "IDEA-001")["slices"].([]any) {
		if row := row.(obj); row["slice_id"] == "SLICE-006" && !slices.Equal(strs(row["missing"]), []string{"this slice is not in this workspace"}) {
			t.Fatalf("gone: %v", row)
		}
	}
}

// TestTheChainIsWhat0381Showed: on the product memory 0.38.1 left after looking back on a shaped idea, the chain
// holds what 0.38.1's answered (web/fixtures/idea.chain.looked-back.json), part by part.
func TestTheChainIsWhat0381Showed(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: studiotest.GitHub(t, "lookback"), Shipped: shippedAtHead, RiskFor: riskFor})}
	studiotest.Memory(p, "lookback")
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "web", "fixtures", "idea.chain.looked-back.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Data obj `json:"data"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	chain := (&shaping{Project: p}).ok("idea", "chain", "IDEA-001", "--app")
	// The memory was made at another moment than the fixture: the times differ, nothing else.
	times := regexp.MustCompile(`"at":"[0-9TZ:-]+"`)
	for _, key := range []string{"idea_id", "title", "stage", "made", "outcomes", "assumptions", "slices", "epics", "brief", "last_read", "missing", "note",
		"factory_authorized"} {
		want, _ := json.Marshal(fixture.Data[key], json.Deterministic(true))
		got, _ := json.Marshal(chain[key], json.Deterministic(true))
		if times.ReplaceAllString(string(want), `"at":""`) != times.ReplaceAllString(string(got), `"at":""`) {
			t.Errorf("%s:\nwant %s\n got %s", key, want, got)
		}
	}
}

// TestASliceMadeFromAnIdeaNamesItInItsWhy: a slice made from an idea is ready only once its why names the idea and
// outcomes it serves, once, exactly; resuming it shows the brief fenced as data; a brief changed later is said; a slice
// not made from an idea is checked as before. (ServesTest)
func TestASliceMadeFromAnIdeaNamesItInItsWhy(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.applied(severalBrief, nil)
	s.writeSlice("SLICE-005")
	checked := s.ok("slice", "check", "SLICE-005")
	if !slices.Equal(strs(checked["serves_problems"]), []string{"the why must name the idea and outcomes this slice serves in its header, once, as '- **Serves:** IDEA-001 O-1'"}) ||
		checked["ready"] != false {
		t.Fatalf("check: %v / %v", checked["serves_problems"], checked["ready"])
	}
	if msg := s.refused("not-ready", "slice", "ready", "SLICE-005"); !strings.Contains(msg, "'- **Serves:** IDEA-001 O-1'") {
		t.Fatalf("ready: %q", msg)
	}
	intent := ".factory/studio/draft/product/intents/SLICE-005.md"
	s.Write(intent, strings.Replace(s.Read(intent), "- **Status:**", "- **Serves:** IDEA-001 O-2\n- **Status:**", 1))
	if got := strs(s.ok("slice", "check", "SLICE-005")["serves_problems"]); len(got) == 0 || !strings.Contains(got[0], "it says '- **Serves:** IDEA-001 O-2'") {
		t.Fatalf("the wrong outcome: %v", got)
	}
	s.Write(intent, strings.Replace(s.Read(intent), "IDEA-001 O-2", "IDEA-001 O-1", 1))
	if checked := s.ok("slice", "check", "SLICE-005"); len(strs(checked["serves_problems"])) != 0 || checked["ready"] != true {
		t.Fatalf("named: %v / %v", checked["serves_problems"], checked["ready"])
	}
	// A slice not made from an idea is checked exactly as before.
	plain := at(s.ok("slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate"), "slice", "slice_id").(string)
	s.writeSlice(plain)
	if checked := s.ok("slice", "check", plain); checked["serves_problems"] != nil {
		t.Fatalf("plain check: %v", checked["serves_problems"])
	}
	if resumed := s.ok("slice", "resume", plain); resumed["idea"] != nil {
		t.Fatalf("plain resume: %v", resumed["idea"])
	}
	idea := s.ok("slice", "resume", "SLICE-005")["idea"].(obj)
	if idea["idea_id"] != "IDEA-001" || !slices.Equal(strs(idea["outcomes"]), []string{"O-1"}) || idea["why_line"] != "- **Serves:** IDEA-001 O-1" ||
		idea["brief_matches_map"] != true || idea["scope"] != "One loan, from the loans page" {
		t.Fatalf("resume: %v", idea)
	}
	if fenced := idea["fenced"].(string); !strings.HasPrefix(fenced, "<<<SHAPE-BRIEF-DATA idea=IDEA-001") || !strings.Contains(fenced, "Members renew without calling the library.") {
		t.Fatalf("fenced: %q", fenced)
	}
	if !strings.Contains(idea["note"].(string), "never a settled answer") {
		t.Fatalf("note: %v", idea["note"])
	}
	s.writeBrief("IDEA-001", strings.Replace(severalBrief, "call or come in", "phone or visit", 1))
	later := s.ok("slice", "show", "SLICE-005")["idea"].(obj)
	if later["brief_matches_map"] != false || !strings.Contains(later["brief_note"].(string), "changed after the map was made") {
		t.Fatalf("later: %v", later)
	}
}

// TestTheRouteSpeaksTheAppsWords: with --app, the route's refusals and next steps name no terminal command, option or
// Git word. (AppAndInstructionsTest)
func TestTheRouteSpeaksTheAppsWords(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.projectAndEpic()
	s.goFor("IDEA-001", severalBrief)
	s.appRefusal("idea", "map", "IDEA-001", "--from", s.mapFile(severalMap()))
	s.appRefusal("idea", "apply", "IDEA-001")
	s.appRefusal("idea", "change", "SLICE-009/FR-01")
	s.appRefusal("lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "met", "--note", "x")
	nextOf := func() obj {
		return at(s.ok("status", "--app"), "ideas", "ideas").([]any)[0].(obj)["next"].(obj)
	}
	var steps []obj
	s.ok("idea", "size", "IDEA-001")
	steps = append(steps, nextOf())
	partial := severalMap()
	mapSlice(partial, 1)["outcomes"] = []any{"O-1"}
	s.recordMap("IDEA-001", partial)
	steps = append(steps, nextOf())
	s.ok("idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", "later", "--reason", "After the summer.")
	steps = append(steps, nextOf())
	sized := s.ok("idea", "size", "IDEA-001", "--app")
	texts := []string{sized["note"].(string), at(sized, "high_risk", "basis").(string)}
	var kinds []string
	for _, step := range steps {
		kinds = append(kinds, step["kind"].(string))
		texts = append(texts, step["sentence"].(string))
	}
	if !slices.Equal(kinds, []string{"map", "settle", "apply"}) {
		t.Fatalf("steps: %v", kinds)
	}
	for _, text := range texts {
		if found := appWords.FindString(text); found != "" {
			t.Errorf("the app is shown %q: %s", found, text)
		}
	}
}

// TestEveryCommandTheInstructionsNameExists: skills/studio/references/shape.md names commands as `STUDIO <command>
// ...`; each, and each option it shows, is a verb of the tree. (AppAndInstructionsTest)
func TestEveryCommandTheInstructionsNameExists(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "skills", "studio", "references", "shape.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	named := regexp.MustCompile("`STUDIO ([^`]+)`").FindAllStringSubmatch(text, -1)
	if len(named) <= 20 {
		t.Fatalf("only %d commands named", len(named))
	}
	tree := Commands(Needs{GitHub: tracker.NewFake("acme/app", "pm-one")})[0]
	find := func(c *cli.Command, name string) *cli.Command {
		for _, s := range c.Sub {
			if s.Name == name {
				return s
			}
		}
		return nil
	}
	options := regexp.MustCompile(`(?:^|[^\w-])--([a-z][a-z-]*)`)
	for _, m := range named {
		words := strings.Fields(m[1])
		verb := find(tree, words[0])
		if verb == nil {
			t.Errorf("no studio %s (%s)", words[0], m[1])
			continue
		}
		if verb.Run == nil {
			if verb = find(verb, words[1]); verb == nil {
				t.Errorf("no studio %s %s (%s)", words[0], words[1], m[1])
				continue
			}
		}
		fs := flag.NewFlagSet(m[1], flag.ContinueOnError)
		if verb.Flags != nil {
			verb.Flags(fs)
		}
		for _, o := range options.FindAllStringSubmatch(m[1], -1) {
			if o[1] != "json" && fs.Lookup(o[1]) == nil {
				t.Errorf("%s has no --%s", m[1], o[1])
			}
		}
	}
	for _, needed := range []string{"idea size", "idea map", "idea settle", "idea map-status", "idea apply", "idea change", "idea chain", "lookback record",
		"idea renumber", "idea lookups", "brief check", "verdict record"} {
		if !strings.Contains(text, "`STUDIO "+needed) {
			t.Errorf("the instructions do not name %s", needed)
		}
	}
}

// TestReconcileNeedsTakesTheirsOrKeepsMine: a newer version of the technical needs saved on GitHub by someone else is
// taken whole, or this workspace's kept and theirs counted as seen; with nothing newer there is nothing to choose.
// (test_mach_technical_needs.py StudioTest, reconcile needs)
func TestReconcileNeedsTakesTheirsOrKeepsMine(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T) *shaping {
		s := shapeProject(t, nil)
		s.projectAndEpic()
		home := s.Path(".factory", "studio")
		l := handoff.LoadLedger(home)
		saved, one, two, mine := "github", 1, 2, "mine"
		l.Needs = &handoff.SetRecord{Saved: &saved, Revision: &one, BaseRevision: 1, SHA256: &mine}
		theirs := []rules.Need{{NeedID: "TN-01", Kind: "people", Statement: "Librarians and members use it.", Why: "Both renew.", Status: "active", Revision: 2}}
		l.Seen.Needs = &handoff.SeenSet{Revision: &two, SHA256: "theirs", Intact: true, Approved: true, ApprovedBy: "pm-two", Needs: theirs,
			None: []string{"never"}, ReadAt: "2026-11-24T10:00:00Z"}
		if err := l.Save(home); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := setUp(t)
	s.ok("reconcile", "needs", "--take", "theirs")
	var needs product.Needs
	if err := store.Read(s.Path(".factory/studio/draft/product/needs.json"), &needs); err != nil {
		t.Fatal(err)
	}
	if len(needs.Needs) != 1 || needs.Needs[0].NeedID != "TN-01" || !slices.Equal(needs.None, []string{"never"}) {
		t.Fatalf("needs: %+v", needs)
	}
	l := handoff.LoadLedger(s.Path(".factory", "studio"))
	if l.Needs.Revision == nil || *l.Needs.Revision != 2 || l.Needs.BaseRevision != 2 || l.Needs.ApprovedBy.Ptr() == nil || l.Needs.ApprovedBy.Value() != "pm-two" ||
		handoff.Needs.View(l).NewerElsewhere {
		t.Fatalf("ledger: %+v", l.Needs)
	}
	if msg := s.refused("nothing-to-choose", "reconcile", "needs", "--take", "theirs"); !strings.Contains(msg, "no newer version of the technical needs") {
		t.Fatalf("%q", msg)
	}

	q := setUp(t)
	out := q.ok("reconcile", "needs", "--take", "mine")
	if out["took"] != "mine" || out["github_version"] != 2.0 || q.Exists(".factory/studio/draft/product/needs.json") {
		t.Fatalf("mine: %v", out)
	}
	if l := handoff.LoadLedger(q.Path(".factory", "studio")); l.Needs.BaseRevision != 2 || handoff.Needs.View(l).NewerElsewhere {
		t.Fatalf("kept: %+v", l.Needs)
	}
}

// TestADamagedIdeaLedgerIsReadPartByPart: ideas.json is read part by part, as issues.json is: one idea's entry not in
// its form is set aside and said on the board, the others kept.
func TestADamagedIdeaLedgerIsReadPartByPart(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.add("One")
	s.add("Two")
	s.Write(".factory/studio/ideas.json", `{"schema_version": 1, "repository": "acme/app", "ideas": {`+
		`"IDEA-001": {"saved": "folder", "number": null, "run": null, "published": null},`+
		`"IDEA-002": {"saved": "github", "number": "seven", "run": null, "published": null}}, "seen": {"refreshed_at": "2026-11-24T10:00:00Z"}}`)
	board := s.ok("idea", "list")
	if note, _ := board["ledger_note"].(string); !strings.Contains(note, "ideas/IDEA-002") || len(board["ideas"].([]any)) != 2 {
		t.Fatalf("board: %v", board)
	}
}
