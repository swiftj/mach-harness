package studio

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/studio/studiotest"
	"mach/internal/testkit"
	"mach/internal/work"
)

// Each field the host or the app reads that the Go answers once lacked, now there with 0.38.1's meaning, through the
// joined `mach studio` tree on real 0.38.1 memories (HOST.md section 9).

// answer runs a studio verb with --app and reads its answer, failing unless it was done.
func answer(t *testing.T, p *testkit.Project, args ...string) obj {
	t.Helper()
	var out obj
	p.Mach(append(append([]string{"studio"}, args...), "--app")...).OK().Into(&out)
	return out
}

// editJSON changes a JSON record of the project in place.
func editJSON(t *testing.T, p *testkit.Project, name string, change func(obj)) {
	t.Helper()
	var data obj
	if err := json.Unmarshal([]byte(p.Read(name)), &data); err != nil {
		t.Fatal(err)
	}
	change(data)
	out, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	p.Write(name, string(out))
}

// TestValidateAnswersAnInvalidWorkspace: an invalid product memory is answered (exit 0) with the whole report,
// valid false and every problem, not refused.
func TestValidateAnswersAnInvalidWorkspace(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "full")
	if valid := answer(t, p, "validate"); valid["valid"] != true {
		t.Fatalf("the memory as 0.38.1 left it: %v", valid)
	}
	editJSON(t, p, ".factory/studio/draft/product/slices/SLICE-007.json", func(w obj) { w["epic_id"] = "EPIC-099" })
	report := answer(t, p, "validate")
	errors, _ := report["errors"].([]any)
	if report["valid"] != false || len(errors) == 0 || !strings.Contains(strings.Join(strs(errors), " "), "SLICE-007") {
		t.Fatalf("the report: %v", report)
	}
	for _, key := range []string{"counts", "project_id", "validation_scope", "factory_authorized"} {
		if _, has := report[key]; !has {
			t.Errorf("the report has no %s: %v", key, report)
		}
	}
}

func strs(list []any) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i], _ = v.(string)
	}
	return out
}

// TestSliceCheckAnswersItsProblems: a check that finds errors, or open questions with --ready, is answered (exit 0)
// with ready false and every problem, recorded first; never refused.
func TestSliceCheckAnswersItsProblems(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "full")
	open := answer(t, p, "slice", "check", "SLICE-007", "--ready")
	if questions, _ := open["open_questions"].([]any); open["ready"] != false || len(questions) == 0 || open["slice_id"] != "SLICE-007" {
		t.Fatalf("open questions with --ready: %v", open)
	}

	q := studioWith(t, nil)
	started(t, q)
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	text := q.Read(path)
	q.Write(path, text[:strings.Index(text, "## Invariants")]+text[strings.Index(text, "## Functional requirements"):])
	broken := answer(t, q, "slice", "check", "SLICE-001")
	if errors, _ := broken["errors"].([]any); broken["ready"] != false || len(errors) == 0 || broken["status"] != "interviewing" {
		t.Fatalf("errors: %v", broken)
	}
	if w := workOrder(t, q, "SLICE-001"); w.Status != "interviewing" {
		t.Fatalf("not recorded: %s", w.Status)
	}
}

// TestGitHubsOrderIsNullUntilRead: an epic whose order GitHub never showed has github_order null, not [].
func TestGitHubsOrderIsNullUntilRead(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "folder")
	rows, _ := answer(t, p, "status")["order"].([]any)
	if len(rows) == 0 {
		t.Fatal("no order rows")
	}
	for _, row := range rows {
		if got, has := row.(obj)["github_order"]; !has || got != nil {
			t.Fatalf("github_order: %v", row)
		}
	}
}

// TestAnIdeaWithoutAVerdictHasNull: an idea row's verdict is null when it has none and an object when it has one;
// a fault's source has no number.
func TestAnIdeaWithoutAVerdictHasNull(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "ideas")
	board, _ := answer(t, p, "idea", "list")["ideas"].([]any)
	with, without := 0, 0
	for _, row := range board {
		switch v := row.(obj)["verdict"].(type) {
		case nil:
			without++
		case obj:
			if v["decision"] == nil {
				t.Fatalf("a verdict without its decision: %v", row)
			}
			with++
		}
	}
	if with == 0 || without == 0 {
		t.Fatalf("verdicts %d, none %d: %v", with, without, board)
	}
	fault := answer(t, p, "idea", "show", "IDEA-004")
	if _, has := at(fault, "source").(obj)["number"]; has || at(fault, "source", "ticket") == nil {
		t.Fatalf("a fault's source: %v", fault["source"])
	}
	if _, has := at(fault, "idea", "source").(obj)["number"]; has {
		t.Fatalf("a fault's row: %v", at(fault, "idea", "source"))
	}
}

// TestTheSkillsFilesAreFoundAsAPluginInstalls: where and a small change's interview name absolute paths to the
// intent skill's files when MACH is a plugin (not under the project's .claude/skills); the limits carry 0.38.1's names.
func TestTheSkillsFilesAreFoundAsAPluginInstalls(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "small")
	where := answer(t, p, "where")
	paths := []any{where["interview_method"], where["slice_template"], where["intent_template"]}
	paths = append(paths, where["spec_rules"].([]any)...)
	for _, path := range paths {
		s, _ := path.(string)
		if info, err := os.Stat(s); !filepath.IsAbs(s) || err != nil || info.IsDir() {
			t.Fatalf("where names %q: %v", s, where)
		}
	}
	for id, method := range map[string]string{"SLICE-004": "interview-method.md", "SLICE-003": "small-change.md"} {
		small := at(answer(t, p, "slice", "resume", id), "small_change").(obj)
		if got, _ := small["method"].(string); filepath.Base(got) != method || !filepath.IsAbs(got) {
			t.Errorf("%s method: %v", id, small)
		}
		limits, _ := small["limits"].(obj)
		for _, key := range []string{"requirements", "scenarios", "questions", "changed_shipped_rules"} {
			if _, has := limits[key].(float64); !has {
				t.Errorf("%s limits.%s: %v", id, key, limits)
			}
		}
	}
}

// TestRefreshListsIdeasChangedOnGitHub: ideas.changed_on_github is a list, empty when nothing changed.
func TestRefreshListsIdeasChangedOnGitHub(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "ideas")
	ideas, _ := answer(t, p, "refresh")["ideas"].(obj)
	if list, isList := ideas["changed_on_github"].([]any); !isList || len(list) != 0 {
		t.Fatalf("changed_on_github: %v", ideas)
	}
}

// TestRefreshSaysWhatTheJoinBrought: a refresh that takes the project from GitHub into an empty workspace says it
// again in the join's own words, and writes the note status carries.
func TestRefreshSaysWhatTheJoinBrought(t *testing.T) {
	t.Parallel()
	gh := studiotest.GitHub(t, "team-a")
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh})}
	p.Git("remote", "add", "origin", studiotest.Remote)
	refreshed := answer(t, p, "refresh")
	joined, _ := refreshed["joined"].(obj)
	if joined["joined"] != true || at(joined, "taken", "project") != true {
		t.Fatalf("joined: %v", joined)
	}
	words, _ := joined["project_words"].(string)
	inWords, _ := joined["in_words"].([]any)
	if words == "" || len(inWords) == 0 || inWords[0] != words || !strings.Contains(joined["note"].(string), words) {
		t.Fatalf("the join's words: %v", joined)
	}
	if text, _ := at(answer(t, p, "status"), "joined_note", "text").(string); !strings.HasPrefix(text, words) {
		t.Fatalf("status's note: %q", text)
	}
}

// TestRefreshSaysWhichShippedRulesMoved: a slice whose spec names a shipped rule no longer in force since its check
// is in refresh's shipped_moved, as in status.
func TestRefreshSaysWhichShippedRulesMoved(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "shipped")
	// The integration branch at a commit other than the one the specs were checked at, with no rule shipped: every
	// effects row now names a rule not in force.
	nothing := func(context.Context, string) work.Shipped {
		at := "0123456789abcdef0123456789abcdef01234567"
		return work.Shipped{Commit: &at}
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: studiotest.GitHub(t, "shipped"), Shipped: nothing})}
	slices, _ := answer(t, p, "status")["slices"].([]any)
	inStatus := map[string]any{}
	for _, row := range slices {
		if m := row.(obj)["shipped_moved"]; m != nil {
			inStatus[row.(obj)["slice_id"].(string)] = m
		}
	}
	if len(inStatus) == 0 {
		t.Fatalf("status names no slice whose shipped rules moved: %v", slices)
	}
	refreshed, _ := answer(t, p, "refresh")["shipped_moved"].(obj)
	for id := range inStatus {
		if refreshed[id] == nil {
			t.Fatalf("refresh's shipped_moved lacks %s: %v", id, refreshed)
		}
	}
}

// TestLookupsAreFilledForTheApp: a shipped rule looked up before its spec named its epic gets the epic from the
// shipped rules, and a policy without an owner gets its pack's (null when no pack names one); similar ideas carry no
// request number.
func TestLookupsAreFilledForTheApp(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "ideas")
	path := ".factory/studio/draft/product/ideas/IDEA-002.lookups.json"
	editJSON(t, p, path, func(l obj) {
		delete(l["shipped_rules"].([]any)[0].(obj), "epic_id")
		delete(l["policies"].([]any)[0].(obj), "owner")
	})
	shipped := func(context.Context, string) work.Shipped {
		epic := "EPIC-007"
		return work.Shipped{Rules: []work.ShippedRule{{Rule: "SLICE-001/FR-01"}}, InForce: []work.InForceRule{{Rule: "SLICE-001/FR-01", EpicID: &epic}}}
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: studiotest.GitHub(t, "ideas"), Shipped: shipped})}
	items := at(answer(t, p, "idea", "show", "IDEA-002"), "lookups", "items").(obj)
	rules := items["shipped_rules"].([]any)
	if at(rules[0], "epic_id") != "EPIC-007" || at(rules[1], "epic_id") != "EPIC-001" {
		t.Fatalf("shipped rules: %v", rules)
	}
	if owner, has := items["policies"].([]any)[0].(obj)["owner"]; !has || owner != nil {
		t.Fatalf("policies: %v", items["policies"])
	}
	for _, s := range items["similar"].([]any) {
		if _, has := s.(obj)["request"]; has && s.(obj)["idea"] != nil {
			t.Fatalf("a similar idea with a request number: %v", s)
		}
	}
}

// TestAPackWithoutAHandleSaysNull: a policy pack whose owner names no handle lists owner_handle null; one that names
// it lists it.
func TestAPackWithoutAHandleSaysNull(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "principles")
	pack := func(name, owner string) string {
		return "---\nid: POL-" + name + "\ntitle: " + name + "\nowner: " + owner + "\nstatus: active\napplies-to:\n  - all\n---\n\n# " + name +
			"\n\n- **POL-" + name + "-01:** Personal data stays in the EU region.\n"
	}
	p.Write("policies/privacy/policy.md", pack("privacy", "Data protection officer (@acme/privacy)"))
	p.Write("policies/brand/policy.md", pack("brand", "The brand team"))
	p.Commit("Two policy packs")
	handles := map[any]any{}
	for _, row := range answer(t, p, "policy", "list")["packs"].([]any) {
		got, has := row.(obj)["owner_handle"]
		if !has {
			t.Fatalf("a pack without owner_handle: %v", row)
		}
		handles[row.(obj)["id"]] = got
	}
	if handles["POL-privacy"] != "@acme/privacy" || handles["POL-brand"] != nil || len(handles) != 2 {
		t.Fatalf("owner handles: %v", handles)
	}
}

// TestNoTitleIsNull: a request, a slice on GitHub and a slice in an epic's order with no title to show have title
// null; a request shown in full never gives its plain title.
func TestNoTitleIsNull(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "request")
	editJSON(t, p, ".factory/studio/requests.json", func(c obj) {
		for _, item := range c["items"].(obj) {
			item.(obj)["title"] = ""
		}
	})
	items, _ := at(answer(t, p, "request", "list"), "requests", "items").([]any)
	if len(items) == 0 {
		t.Fatal("no requests")
	}
	for _, item := range items {
		if got, has := item.(obj)["title"]; !has || got != nil {
			t.Fatalf("a request's title: %v", item)
		}
	}
	number := at(items[0], "number").(float64)
	shown := answer(t, p, "request", "show", strings.TrimSuffix(strings.TrimSuffix(jsonText(number), ".0"), "."))
	if _, has := shown["request"].(obj)["title"]; has {
		t.Fatalf("request show gives a plain title: %v", shown["request"])
	}

	q := onMemory(t, "full")
	editJSON(t, q, ".factory/studio/issues.json", func(l obj) {
		for _, rows := range at(l, "seen", "slices").(obj) {
			for _, row := range rows.([]any) {
				row.(obj)["title"] = ""
			}
		}
	})
	for _, id := range []string{"SLICE-001", "SLICE-002"} {
		editJSON(t, q, ".factory/studio/draft/product/slices/"+id+".json", func(w obj) { w["title"] = "" })
	}
	status := answer(t, q, "status")
	nulls := 0
	for _, row := range status["order"].([]any) {
		for _, item := range row.(obj)["slices"].([]any) {
			if got, has := item.(obj)["title"]; !has {
				t.Fatalf("an ordered slice without title: %v", item)
			} else if got == nil {
				nulls++
			}
		}
	}
	if nulls == 0 {
		t.Fatalf("no ordered slice with title null: %v", status["order"])
	}
}

func jsonText(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// TestTheirTextHasEveryField: someone else's project text waiting for a choice gives name, vision and outcomes, null
// where GitHub gave none.
func TestTheirTextHasEveryField(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "full")
	editJSON(t, p, ".factory/studio/issues.json", func(l obj) {
		seen := l["seen"].(obj)
		seen["text_changed"] = obj{"project": obj{"issue": 1.0, "readable": true, "raw_sha256": nil, "read_at": "2026-12-04T10:00:00Z",
			"name": "Team Space"}}
	})
	changed, _ := at(answer(t, p, "status"), "project", "changed_elsewhere").(obj)
	theirs, _ := changed["theirs"].(obj)
	if theirs["name"] != "Team Space" {
		t.Fatalf("changed_elsewhere: %v", changed)
	}
	for _, key := range []string{"vision", "outcomes"} {
		if got, has := theirs[key]; !has || got != nil {
			t.Fatalf("theirs.%s: %v", key, theirs)
		}
	}
}

// TestALookBackSaysWhoPostedIt: a look-back posted on the idea's issue says who posted it; the record keeps posted
// and the issue only.
func TestALookBackSaysWhoPostedIt(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "lookback")
	done := answer(t, p, "lookback", "record", "IDEA-001", "--assumption", "A-2", "--result", "confirmed", "--note", "Members renewed the same day.")
	comment, _ := done["comment"].(obj)
	if comment["posted"] != true || comment["by"] != "ada-pm" || comment["issue"] != 1.0 {
		t.Fatalf("comment: %v", comment)
	}
	var record struct {
		Lookback struct {
			Assumptions map[string]struct {
				Comment map[string]any `json:"comment"`
			} `json:"assumptions"`
		} `json:"lookback"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/draft/product/ideas/IDEA-001.json")), &record); err != nil {
		t.Fatal(err)
	}
	if kept := record.Lookback.Assumptions["A-2"].Comment; kept["posted"] != true || kept["by"] != nil || kept["issue"] != 1.0 {
		t.Fatalf("the record's comment: %v", kept)
	}
}
