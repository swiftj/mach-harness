package verify

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/gitx"
	"mach/internal/store"
	"mach/internal/work"
)

// tools MACH looks for, so the verifier knows what it has.
var tools = []string{"playwright", "cypress", "vhs", "asciinema", "ffmpeg", "curl", "grpcurl", "k6", "protoc", "buf", "xcrun", "adb", "cliclick",
	"xdotool", "screencapture", "node", "npx"}

// byproductRE is files running a build or a test suite leaves behind: never part of a change, so the gates ignore
// them even when the project forgot to git-ignore them.
var byproductRE = regexp.MustCompile(`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)` +
	`|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$`)

// changedFiles is the checkout's uncommitted changes, by-products left out.
func (v *vt) changedFiles() []string {
	lines, _ := gitx.At(v.work).Lines(v.c, "status", "--porcelain", "--untracked-files=all")
	var out []string
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}
		name := strings.Trim(strings.TrimSpace(line[3:]), `"`)
		if !byproductRE.MatchString(name) {
			out = append(out, name)
		}
	}
	return out
}

// StartDetail is verify-start.json: everything start found, for the verifier to read as it needs.
type StartDetail struct {
	Status          string            `json:"status"`
	TicketID        string            `json:"ticket_id"`
	AppType         string            `json:"app_type"`
	Workdir         string            `json:"workdir"`
	EvidenceDir     string            `json:"evidence_dir"`
	EntryPoints     map[string]any    `json:"entry_points"`
	RunRecipe       RecipeInForce     `json:"run_recipe"`
	Suite           Suite             `json:"suite"`
	Contracts       Contracts         `json:"contracts"`
	Required        []string          `json:"required_evidence"`
	EvidenceMode    string            `json:"evidence_mode,omitzero"`
	EvidenceModeWhy string            `json:"evidence_mode_why,omitzero"`
	BrowserCheck    *ScreenCheck      `json:"browser_check,omitzero"`
	BrowserRoute    *Route            `json:"browser_route,omitzero"`
	CaptureInstead  string            `json:"capture_instead,omitzero"`
	Tools           []string          `json:"tools_available"`
	BuilderNotes    map[string]any    `json:"builder_notes"`
	Prove           []Target          `json:"prove"`
	CompareMocks    []map[string]any  `json:"compare_with_mocks,omitzero"`
	Neighbours      map[string]any    `json:"neighbours,omitzero"`
	NeighboursNote  *string           `json:"neighbours_note,omitzero"`
	NeighboursSet   string            `json:"neighbours_setting,omitzero"`
	Caches          []string          `json:"caches,omitzero"`
	RecordsFile     string            `json:"records_file"`
	Proof           map[string]string `json:"proof"`
	ProvenByTests   *TestsProof       `json:"proven_by_tests,omitzero"`
	App             map[string]any    `json:"app,omitzero"`
	DriverTools     map[string]any    `json:"driver_tools,omitzero"`
	SignIn          *SignInBrief      `json:"sign_in,omitzero"`
	MaxTries        int               `json:"max_tries"`
	Next            string            `json:"next"`
	Rest            store.Rest        `json:"-"`
}

func (s *station) start() verb {
	return verb{name: "start", args: "<ticket>", summary: "check the gates, run (or reuse) the suite and contract checks, and say what to prove and how",
		run: func(v *vt, _ any) (any, error) { return v.start() }}
}

func (v *vt) start() (any, error) {
	stage := v.cell.Stage
	if stage != work.Built && stage != work.Verified {
		return nil, refused("wrong-stage", "The ticket's stage is '%s'. Only a built ticket can be verified; the build station must finish first.", stage)
	}
	if !v.build.found || v.build.Status != "BUILT" {
		return nil, refused("not-built", "build-report.json is missing from the ticket's folder, so there is nothing certified as built to verify.")
	}
	head := v.head()
	if v.build.Head != head {
		return nil, refused("code-changed", "The ticket's code changed after the build finished. Finish the build again before verifying.")
	}
	if dirty := v.changedFiles(); len(dirty) > 0 {
		return nil, refused("uncommitted-changes", "The ticket's checkout has uncommitted changes (%s). Verification runs exactly what was built.",
			strings.Join(dirty[:min(5, len(dirty))], ", "))
	}
	appType := v.appType()
	if _, ok := requiredEvidence[appType]; !ok {
		return nil, refused("refused", "The ticket has no usable app type ('%s'). The plan sets it; regroom the ticket.", appType)
	}
	command := v.testCommand()
	if command == "" {
		return nil, refused("refused", "No test command is recorded for this ticket.")
	}
	proof := v.decideProof()
	v.res = &Results{Proof: proof, Records: map[string]Record{}} // how each check is proven decides what is driven
	v.forget()
	var check *ScreenCheck
	if v.driven() {
		check = v.screenCheck(v.c)
	}
	if check != nil && !check.CanCapture && v.set.screen == "require" {
		return nil, refused("no-screen-capture", "%s", v.requireStop(check))
	}

	// The earlier run's evidence is kept beside the new, in previous-<n>/.
	os.MkdirAll(v.evidence(), 0o755)
	entries, _ := os.ReadDir(v.evidence())
	var stale []string
	previous := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "previous-") {
			previous++
		} else {
			stale = append(stale, e.Name())
		}
	}
	archive := ""
	if len(stale) > 0 {
		archive = fmt.Sprintf("previous-%d", previous+1)
		if err := os.Mkdir(v.ev(archive), 0o755); err != nil {
			return nil, fmt.Errorf("keeping the earlier evidence of %s: %w", v.t.ID, err)
		}
		for _, name := range stale {
			if err := os.Rename(v.ev(name), v.ev(archive, name)); err != nil {
				return nil, fmt.Errorf("keeping the earlier evidence of %s: %w", v.t.ID, err)
			}
		}
	}
	os.Remove(v.t.Path(RecordsFile)) // an input already applied to an earlier run's results
	started := fsNow(v.evidence())
	suite := v.reusedSuite(command, head)
	if suite == nil {
		s := v.runLogged(v.c, command, v.ev(suiteLog), 10*time.Minute)
		suite = &s
	}
	contracts := v.checkContracts(v.c)
	near := v.chooseNeighboursFor(v.c)
	v.res = &Results{Proof: proof, Records: map[string]Record{}}
	if len(near.Chosen) > 0 {
		v.res.Neighbours = near
	}
	v.forget()
	targets := v.targets()
	var found []string
	for _, name := range tools {
		if v.n.System.which(name) != "" {
			found = append(found, name)
		}
	}
	if _, err := os.Stat(filepath.Join(v.work, "node_modules", ".bin", "playwright")); err == nil && !contains(found, "playwright") {
		found = append(found, "playwright (project-local)")
	}
	if found == nil {
		found = []string{}
	}
	recipe, problem := v.recipe()
	v.res = &Results{TicketID: v.t.ID, SliceID: v.cell.SliceID, AppType: appType, Head: head, ToolsAvailable: found, ReviewLoop: v.build.ReviewLoop,
		StartedAt: v.now(), StartedEpoch: started, Suite: *suite, Contracts: contracts, Records: map[string]Record{}, Proof: proof,
		Tries: map[string][]Try{}, Unproven: map[string]Unproven{}, MaxTries: v.set.maxTries, RunRecipe: recipe, BrowserCheck: check}
	if len(near.Chosen) > 0 {
		v.res.Neighbours = near
	}
	v.forget()
	if tp := v.prepareTestEvidence(v.c, targets, *suite); tp != nil {
		v.res.TestsProof = tp
	}
	mode := v.evidenceMode()
	v.res.EvidenceMode = mode
	mocks, err := v.prepareMocks()
	if err != nil {
		return nil, err
	}
	if len(mocks) > 0 {
		v.res.Mocks, v.res.MockRecords = mocks, map[string]MockRecord{}
	}
	if err := v.save(); err != nil {
		return nil, err
	}
	log := v.t.Log()
	log.Gate("verify", "verify.start", "pass", nil, false, nil)
	var prev any
	if archive != "" {
		prev = "evidence/" + archive
	}
	log.Enter("verify", map[string]any{"stage": string(stage), "head": work.Short(head), "items": len(targets), "suite_passed": suite.Passed,
		"contracts_valid": contracts.Valid, "previous_evidence": prev})

	pointsPath, points := v.entryPoints()
	inForce := v.recipeInForce()
	detail := StartDetail{Status: "STARTED", TicketID: v.t.ID, AppType: appType, Workdir: v.work, EvidenceDir: v.evidence(), RunRecipe: inForce,
		Suite: *suite, Contracts: contracts, Required: kindLines(v.required()), BrowserCheck: check, Tools: found, Prove: targets,
		RecordsFile: v.t.Path(RecordsFile), MaxTries: v.set.maxTries, ProvenByTests: v.res.TestsProof}
	if points != "" {
		detail.EntryPoints = map[string]any{"file": pointsPath, "text": points}
	} else {
		detail.EntryPoints = map[string]any{"file": nil, "said": "The builder left no entry points note. Find what the app answers with 'mach verify do discover' " +
			"(for web: the root page and the same-origin links on it) instead of guessing routes."}
	}
	if mode != nil {
		detail.EvidenceMode, detail.EvidenceModeWhy = mode.Mode, mode.Why
		if mode.Mode == "headless" {
			detail.CaptureInstead = v.captureInstead()
		}
	}
	if check != nil {
		r := routeOf(check, v.work)
		detail.BrowserRoute = &r
	}
	detail.BuilderNotes = map[string]any{"deviations": orEmptyList(v.build.Deviations), "tests_passing_on_first_run": orEmptyList(v.build.TestsPassingOnFirstRun)}
	ids := make([]string, 0, len(mocks))
	for id := range mocks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		m := mocks[id]
		detail.CompareMocks = append(detail.CompareMocks, map[string]any{"id": id, "sha256": m.SHA256, "file": "evidence/" + m.File, "for": m.For,
			"binding": m.Binding, "note": orNull(m.Note), "compare": "Capture the built screen for this mock's scenario in this run, look at the two side by side, " +
				"then record 'mach verify compare " + v.t.ID + " " + id + " --result matches|differs|cannot-compare --capture <picture> --note ...', " +
				"with each difference in plain words (--difference) when it differs."})
	}
	if len(near.Chosen) > 0 {
		detail.Neighbours = map[string]any{"commit": near.Commit, "branch": near.Branch, "epic_id": near.EpicID, "limit": near.Limit}
	} else {
		detail.NeighboursNote = near.Note
	}
	detail.NeighboursSet = near.SettingNote
	detail.Caches = v.env.Notices()
	detail.Proof = map[string]string{"proof": proof.Proof, "why": proof.Why}
	if proof.Said != "" {
		detail.Proof["said"] = proof.Said
	}
	if v.driven() && contains(needsRun, appType) {
		detail.App = v.appGuidance(recipe, problem)
	}
	if v.driven() {
		tools, err := v.driverTools()
		if err != nil {
			return nil, err
		}
		detail.DriverTools = tools
		detail.SignIn = v.signInBrief()
	}
	detail.Next = v.nextStep(mode, check)
	if err := store.Write(v.t.Path(StartFile), &detail); err != nil {
		return nil, err
	}
	return &startAnswer{detail: &detail, say: v.startSummary(&detail, targets, *suite, inForce, pointsPath, points != "")}, nil
}

// startAnswer is start's answer: the whole detail for a program, a short summary for a person.
type startAnswer struct {
	detail *StartDetail
	say    string
}

func (a *startAnswer) MarshalJSON() ([]byte, error) { return store.Marshal(a.detail) }
func (a *startAnswer) Words() string                { return a.say }

func orEmptyList(raw jsontext.Value) jsontext.Value {
	if len(raw) == 0 || string(raw) == "null" {
		return jsontext.Value("[]")
	}
	return raw
}

// startSummary is what start says to a person: short and plain. Everything else is in verify-start.json.
func (v *vt) startSummary(d *StartDetail, targets []Target, suite Suite, inForce RecipeInForce, pointsPath string, hasPoints bool) string {
	said := d.Proof["said"]
	if said == "" {
		said = d.Proof["why"]
	}
	ran := "passed"
	if !suite.Passed {
		ran = "FAILED"
	}
	if suite.Reused != nil {
		ran += " (the build's run on this commit, reused)"
	}
	formed := "well formed"
	if !d.Contracts.Valid {
		formed = "NOT well formed"
	}
	lines := []string{fmt.Sprintf("Verification of %s started (%s, commit %s).", v.t.ID, d.AppType, cut(v.res.Head, 12)),
		"Proof: " + d.Proof["proof"] + ". " + said, "Suite: " + ran + "; contracts " + formed + ".", "", "Checks to prove:"}
	for _, t := range targets {
		title := ""
		if t.Title != nil && *t.Title != "" {
			title = cut(" "+*t.Title, 70)
		}
		lines = append(lines, fmt.Sprintf("  %-12s %-6s %s.%s", t.ID, t.Proof, t.ProofWhy, title))
	}
	lines = append(lines, "", inForce.Said)
	if v.driven() && d.App != nil && d.App["recipe"] == nil {
		lines = append(lines, fmt.Sprint(d.App["said"]))
	}
	if hasPoints {
		lines = append(lines, "Entry points: "+pointsPath)
	} else {
		lines = append(lines, "Entry points: none from the builder. "+fmt.Sprint(d.EntryPoints["said"]))
	}
	if len(d.Required) > 0 {
		lines = append(lines, "Required evidence: "+strings.Join(d.Required, "; ")+".")
	}
	if d.SignIn != nil && d.SignIn.Set {
		lines = append(lines, "Signing in: "+d.SignIn.Said)
	}
	if d.CaptureInstead != "" {
		lines = append(lines, d.CaptureInstead)
	} else if d.BrowserRoute != nil && d.BrowserRoute.Tool != nil {
		lines = append(lines, "Browser route: "+d.BrowserRoute.Use+" "+d.BrowserRoute.Not)
	}
	lines = append(lines, "Records file: "+d.RecordsFile, "Everything else (steps, conditions, tools, kit, notes): "+v.t.Path(StartFile), "", "Next: "+d.Next)
	return strings.Join(lines, "\n")
}

// entryPoints is the builder's entry points note, or "" when there is none.
func (v *vt) entryPoints() (string, string) {
	path := v.t.Path(EntryPoints)
	text, err := readFile(path)
	if err != nil {
		return path, ""
	}
	return path, strings.TrimSpace(strings.ToValidUTF8(text, "\uFFFD"))
}

// recipe is the recipe in force, checked, and what is wrong with it when it cannot be used as written.
func (v *vt) recipe() (*Recipe, string) {
	raw := v.set.rawRecipe(v.appType())
	if raw == nil {
		return nil, ""
	}
	r, err := normalise(raw)
	if err != nil {
		return nil, err.Error()
	}
	return r, ""
}

// recipeInForce is the verify.run in force, and whether this verification saved or changed it, in a sentence.
func (v *vt) recipeInForce() RecipeInForce {
	raw := v.set.rawRecipe(v.appType())
	out := RecipeInForce{Recipe: orNull(raw)}
	if raw == nil {
		out.Said = "No verify.run is set; MACH did not start the app."
	} else {
		var m map[string]any
		json.Unmarshal(raw, &m)
		ready, _ := json.Marshal(m["ready"])
		said := fmt.Sprintf("verify.run in force: start '%v', ready %s", m["start"], pyJSON(string(ready)))
		if s, ok := m["stop"].(string); ok && s != "" {
			said += ", stop '" + s + "'"
		}
		if s, ok := m["seed"].(string); ok && s != "" {
			said += ", seed '" + s + "'"
		}
		if env, ok := m["env"].(map[string]any); ok && len(env) > 0 {
			var names []string
			for k := range env {
				names = append(names, k)
			}
			sort.Strings(names)
			said += ", env " + strings.Join(names, ", ")
		}
		out.Said = said + "."
	}
	if saved := v.res.RecipeSaved; saved != nil {
		out.Saved = true
		if len(saved.Replaced) > 0 && string(saved.Replaced) != "null" {
			out.Changed = true
			out.Said += " This verification changed it (the earlier one is in run_recipe_saved.replaced)."
		} else {
			out.Said += " This verification saved it."
		}
	}
	return out
}

// pyJSON spaces compact JSON the way a person reads it: "a": 1, "b": 2.
func pyJSON(s string) string {
	s = strings.ReplaceAll(s, `":`, `": `)
	return strings.ReplaceAll(s, `,"`, `, "`)
}

func (v *vt) appGuidance(r *Recipe, problem string) map[string]any {
	if r != nil {
		return map[string]any{"recipe": r, "said": describe(r) + " Your drivers do not start or stop it: they get its address as MACH_BASE_URL, " +
			"and mach verify do joins a path such as /cart to it."}
	}
	out := map[string]any{"recipe": nil}
	said := "The project's settings have no usable verify.run, so MACH does not yet know how to run this app. "
	if problem != "" {
		out["problem"] = problem
		said += problem + " "
	}
	out["said"] = said + "Work it out once from the project's own documentation (its README, package.json scripts, compose file or Makefile), then try it " +
		"with 'mach verify save-run " + v.t.ID + " --start \"<command>\" --ready <address, port or a line it prints>'. MACH starts it, " +
		"waits, stops it, and keeps the recipe that works in .factory/config.json, so no later ticket has to find it again."
	return out
}

func (v *vt) kitDir() string { return filepath.Join(v.t.Project, ".factory", "verify-kit") }

func (v *vt) kitListing() map[string]any {
	files := []string{}
	kit := v.kitDir()
	filepath.WalkDir(kit, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			rel, _ := filepath.Rel(kit, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(files)
	return map[string]any{"dir": kit, "files": files}
}

// driverTools is what a driver starts from: the helper commands it calls, and the project's verify kit.
func (v *vt) driverTools() (map[string]any, error) {
	kit := v.kitListing()
	note := "Start from these files: every driver finds them in $" + envKit + " (source a shell file with . \"$" + envKit + "/<name>.sh\"). " +
		"Add what works for later tickets with 'mach verify kit " + v.t.ID + " --add <file in evidence> --as <name>'."
	if len(kit["files"].([]string)) == 0 {
		note = "The project's verify kit is empty. When you write shared setup that works (seeding, a faked service, signing in), " +
			"add it with 'mach verify kit " + v.t.ID + " --add <file in evidence> --as <name>' so later tickets start from it."
	}
	out := map[string]any{"driver": "evidence/" + checksDir + "/<ID>/" + driverFile, "run_with": driverShell,
		"commands": []string{"mach verify do http METHOD PATH [--json-body JSON] [--expect-status N] [--expect-text TEXT] [--what TEXT]",
			"mach verify do screenshot PATH NAME [--selector CSS]", "mach verify do run [--expect-exit N] -- COMMAND ARG...",
			"mach verify do expect WHAT (--text TEXT | --file FILE) (--contains TEXT | --lacks TEXT | --equals TEXT | --matches RE) [--field PATH]",
			"mach verify do expect WHAT --held yes|no", "mach verify do wait-for WHAT (--url PATH | --port N | --file NAME | -- COMMAND...)",
			"mach verify do note TEXT", "mach verify do save NAME (--text TEXT | --file FILE)", "mach verify do discover [PATH]",
			"mach verify do port-open PORT", "mach verify do path NAME"},
		"environment": []string{envBaseURL, envCheck, envCheckDir, envEvidence, envWorkdir, envKit},
		"kit":         kit, "kit_note": note}
	if old := v.oldKitFiles(); len(old) > 0 {
		out["kit_earlier_version"] = oldKitNote(old)
	}
	return out, nil
}

func (v *vt) nextStep(mode *Mode, check *ScreenCheck) string {
	if !v.driven() {
		return "Nothing is driven: every check is proven by the builder's tests. For each check, read evidence/checks/<ID>/tests.log and the tests " +
			"it names, then record it (the check's folder is its evidence): pass only if the tests really exercise every Then line; a weak or " +
			"missing test is a failed check with a note saying what is missing."
	}
	words := "For each check to drive, write a few lines of shell in evidence/checks/<ID>/" + driverFile + " that call mach verify do (start from the entry " +
		"points), run 'mach verify capture " + v.t.ID + " <ID>' (or several IDs, or 'all'), read its folder, and record it. For each check proven by " +
		"tests, read evidence/checks/<ID>/tests.log and record it. Record all at once with 'record --from' and the records_file."
	if mode != nil && mode.Mode == "headless" {
		return words + " This run is verified without a screen: see capture_instead."
	}
	if check != nil {
		return words + " If the browser stops starting during the run, run 'mach verify browser-check " + v.t.ID + "' once; MACH then says what to capture instead."
	}
	return words
}
