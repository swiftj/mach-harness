package verify

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/proc"
	"mach/internal/scan"
)

type captureFlags struct {
	out, input, note *string
	noApp            *bool
	timeout          *int
}

func (s *station) capture() verb {
	return verb{name: "capture", args: "<ticket> <ID>... | all | <driver.sh> --out FILE [-- ARG...]",
		summary: "run checks' own drivers against the app MACH starts, or one driver named by its file",
		flags: func(fs *flag.FlagSet) any {
			return &captureFlags{out: fs.String("out", "", "for a driver named by its file: the transcript to write, relative to the evidence folder"),
				input:   fs.String("input", "", "for a driver named by its file: a file in the evidence folder to feed it as its standard input"),
				note:    fs.String("note", "", "what you tried in this capture; kept with the try"),
				noApp:   fs.Bool("no-app", false, "do not start the app from verify.run for this capture"),
				timeout: fs.Int("timeout", 600, "seconds before a driver is stopped")}
		},
		run: func(v *vt, f any) (any, error) { return v.capture(f.(*captureFlags)) }}
}

var ownDriverRE = regexp.MustCompile(`(?:^|/)` + checksDir + `/([^/]+)/` + regexp.QuoteMeta(driverFile) + `$`)

func (v *vt) capture(f *captureFlags) (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	if *f.timeout < 1 || *f.timeout > 3600 {
		return nil, refused("refused", "--timeout is in seconds, from 1 to 3600.")
	}
	items := v.c.Args[1:]
	if len(items) == 0 {
		return nil, refused("no-driver", "Name the checks to capture (AC-01 R2 ..., or all), or one driver with --out.")
	}
	// A check's own driver named by its file (checks/AC-01/driver.sh) is that check: it runs as the check's capture
	// and files what it writes under the check, whatever --out says. Run as a loose driver it knew no check, and its
	// output went to a folder named "check".
	if m := ownDriverRE.FindStringSubmatch(filepath.ToSlash(items[0])); m != nil && len(items) == 1 {
		if _, ok := v.targetByID()[m[1]]; ok {
			return v.captureChecks(f, []string{m[1]})
		}
	}
	// A driver named by its file: everything after it (written after "--") is its arguments.
	if strings.HasSuffix(items[0], ".sh") || strings.HasSuffix(items[0], ".py") || *f.out != "" {
		if *f.out == "" {
			return nil, refused("refused", "A driver named by its file needs --out, the transcript to write. To run a check's own driver "+
				"(evidence/%s/<ID>/%s), name the check instead: mach verify capture %s <ID>.", checksDir, driverFile, v.t.ID)
		}
		return v.captureDriver(f, items[0], items[1:])
	}
	if *f.input != "" {
		return nil, refused("refused", "--out, --input and driver arguments are for a driver named by its file. A check's capture runs "+
			"evidence/%s/<ID>/%s and writes evidence/%s/<ID>/%s.", checksDir, driverFile, checksDir, runLog)
	}
	return v.captureChecks(f, items)
}

// driverEnv is the environment a driver runs in: the project's command environment, this program first on PATH as
// mach (so the helper commands are this version's, whatever else is installed), the context the helper commands read
// under 0.38.1's names, and, when MACH started the app, its base address.
func (v *vt) driverEnv(check, base string) ([]string, error) {
	dir, err := machDir(v.t.Project, v.n.System)
	if err != nil {
		return nil, err
	}
	env, _ := v.env.For(v.work, nil)
	env = withPath(env, dir)
	env = setEnv(env, envWorkdir, v.work)
	env = setEnv(env, envEvidence, v.evidence())
	if kit := v.kitDir(); isDir(kit) {
		env = setEnv(env, envKit, kit)
	}
	if check != "" {
		env = setEnv(env, envCheck, check)
		env = setEnv(env, envCheckDir, v.checkDir(check))
	}
	if base != "" {
		env = setEnv(env, envBaseURL, base)
	}
	return env, nil
}

// oldDriver is what is said of a check whose only driver was written for MACH 0.38.1 (driver.py): it is not run, and
// the check is one with no driver yet. "" when the check has no such file.
func (v *vt) oldDriver(id string) string {
	if !isFile(filepath.Join(v.checkDir(id), oldDriverFile)) {
		return ""
	}
	return fmt.Sprintf("evidence/%s/%s/%s was written for an earlier version of MACH, whose drivers were Python, so it is not run. "+
		"Write the check's driver again as a shell script, evidence/%s/%s/%s, that calls mach verify do, then capture it.",
		checksDir, id, oldDriverFile, checksDir, id, driverFile)
}

// newApp is the app for one capture from a recipe, logging to evidence/app-run.log.
func (v *vt) newApp(r *Recipe) (*app, error) {
	return newApp(r, v.work, v.ev(appLog), func(argv []string) ([]string, []string) { return v.env.For(v.work, argv) })
}

func (v *vt) captureChecks(f *captureFlags, items []string) (any, error) {
	known := v.targetByID()
	if v.res.Unproven == nil {
		v.res.Unproven = map[string]Unproven{}
	}
	if v.testsOnly() {
		return answer(fields{"status": "NOT_DRIVEN", "proof": "tests", "why": v.proof().Why,
			"next": fmt.Sprintf("Nothing is driven for this ticket. Read evidence/%s/<ID>/%s for each check, audit the tests it names against the spec, "+
				"and record each check.", checksDir, testsLog)}), nil
	}
	var ids []string
	if len(items) == 1 && items[0] == "all" {
		for _, t := range v.targets() {
			if isFile(filepath.Join(v.checkDir(t.ID), driverFile)) {
				ids = append(ids, t.ID)
			}
		}
		if len(ids) == 0 {
			var old []string
			for _, t := range v.targets() {
				if v.oldDriver(t.ID) != "" {
					old = append(old, t.ID)
				}
			}
			if len(old) > 0 {
				return nil, refused("no-driver", "No check has a driver yet. The drivers of %s were written for an earlier version of MACH, whose "+
					"drivers were Python, so they are not run. Write evidence/%s/<ID>/%s for each check to drive, a shell script that calls "+
					"mach verify do, then capture again.", strings.Join(old, ", "), checksDir, driverFile)
			}
			return nil, refused("no-driver", "No check has a driver yet. Write evidence/%s/<ID>/%s for each check to drive, then capture again.", checksDir, driverFile)
		}
	} else {
		var unknown []string
		for _, id := range items {
			if _, ok := known[id]; !ok {
				unknown = append(unknown, id)
			} else if !contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(unknown) > 0 {
			return nil, refused("unknown-item", "%s is not something this verification must prove. Expected one of: %s.",
				strings.Join(unknown, ", "), strings.Join(targetIDs(v.targets()), ", "))
		}
	}
	var outcomes []map[string]any
	var runnable []string
	for _, id := range ids {
		if u, ok := v.res.Unproven[id]; ok {
			said := fmt.Sprintf("%s is marked unproven after %d tries. MACH does not run it again; carry on with the other checks. finish says "+
				"what happens to it.", id, u.Tries)
			if u.Tries == 0 {
				said = fmt.Sprintf("%s was marked as not drivable here before its driver ran, so there is nothing to run and nothing more to capture "+
					"for it: it needs no exit code. Record the other checks and run finish, which stops for a person over it. To drive it after "+
					"all, a person has the build verified again (/mach decide), or run verify start again.", id)
			}
			outcomes = append(outcomes, map[string]any{"id": id, "status": "UNPROVEN", "said": said})
		} else if nd, ok := v.res.NotDriven[id]; ok {
			outcomes = append(outcomes, map[string]any{"id": id, "status": "PROVEN_BY_TESTS", "said": fmt.Sprintf("%s is no longer driven (%s). "+
				"Read evidence/%s/%s/%s and record it.", id, nd.Reason, checksDir, id, testsLog)})
		} else if !isFile(filepath.Join(v.checkDir(id), driverFile)) {
			said := fmt.Sprintf("Write evidence/%s/%s/%s first.", checksDir, id, driverFile)
			if old := v.oldDriver(id); old != "" {
				said = old
			}
			outcomes = append(outcomes, map[string]any{"id": id, "status": "NO_DRIVER", "said": said})
		} else {
			runnable = append(runnable, id)
		}
	}
	if len(runnable) == 0 {
		allMissing := true
		for _, o := range outcomes {
			if o["status"] != "NO_DRIVER" {
				allMissing = false
			}
		}
		if allMissing {
			msg := fmt.Sprintf("No driver for %s. Write evidence/%s/<ID>/%s first, a shell script that calls mach verify do.",
				strings.Join(ids, ", "), checksDir, driverFile)
			for _, id := range ids {
				if old := v.oldDriver(id); old != "" {
					msg += " " + old
				}
			}
			return nil, refused("no-driver", "%s", msg)
		}
	}
	recipe, problem := v.recipe()
	// A check may carry its own overrides (evidence/checks/<ID>/run.json: env, seed), applied only when it is captured:
	// the app is started again just for it, and nothing is saved to the project's settings.
	type group struct {
		own  *Recipe
		keys []string
	}
	var groups []group
	var shared []string
	for _, id := range runnable {
		if !isFile(filepath.Join(v.checkDir(id), checkRunFile)) {
			shared = append(shared, id)
		}
	}
	if len(shared) > 0 {
		groups = append(groups, group{nil, shared})
	}
	for _, id := range runnable {
		if !contains(shared, id) {
			own, err := v.checkOverrides(id, recipe)
			if err != nil {
				return nil, err
			}
			groups = append(groups, group{own, []string{id}})
		}
	}
	var saidApp []string
	sayOnce := func(s string) {
		if !contains(saidApp, s) {
			saidApp = append(saidApp, s)
		}
	}
	for _, g := range groups {
		used := recipe
		if g.own != nil {
			used = g.own
		}
		if used == nil || *f.noApp {
			for _, id := range g.keys {
				o, err := v.captureOne(id, nil, f)
				if err != nil {
					return nil, err
				}
				outcomes = append(outcomes, o)
			}
			if contains(needsRun, v.res.AppType) && recipe == nil && !*f.noApp {
				sayOnce(fmt.Sprint(v.appGuidance(nil, problem)["said"]))
			}
			continue
		}
		a, err := v.newApp(used)
		if err != nil {
			return nil, err
		}
		ready := a.start(v.c)
		if !ready {
			a.stop(v.c)
			return v.appNotReady(a, g.keys)
		}
		for _, id := range g.keys {
			o, err := v.captureOne(id, a, f)
			if err != nil {
				a.stop(v.c)
				return nil, err
			}
			outcomes = append(outcomes, o)
		}
		a.stop(v.c)
		with := ""
		if g.own != nil {
			with = " with " + g.keys[0] + "'s own overrides"
		}
		sayOnce(fmt.Sprintf("MACH started the app%s (%v seconds to ready) and stopped it: %s.", with, a.seconds, strings.Join(a.stoppedHow, ", ")))
	}
	if err := v.save(); err != nil {
		return nil, err
	}
	var remaining []string
	for _, t := range v.targets() {
		_, rec := v.res.Records[t.ID]
		_, un := v.res.Unproven[t.ID]
		if !rec && !un {
			remaining = append(remaining, t.ID)
		}
	}
	if remaining == nil {
		remaining = []string{}
	}
	status := "CAPTURED"
	if len(outcomes) == 1 {
		status = outcomes[0]["status"].(string)
	}
	out := fields{"status": status, "checks": outcomes, "not_recorded_yet": remaining,
		"next": fmt.Sprintf("Read each check's folder, then record it; a check's folder is its evidence. A driver that failed: fix it and capture that "+
			"check again (at most %d failed tries per check).", v.set.maxTries)}
	var say []string
	for _, o := range outcomes {
		line := fmt.Sprintf("%s: %s.", o["id"], o["status"])
		if s, ok := o["said"].(string); ok {
			line += " " + s
		}
		say = append(say, line)
	}
	if len(saidApp) > 0 {
		out["app"] = strings.Join(saidApp, " ")
		say = append(say, out["app"].(string))
	}
	return answer(out, say...), nil
}

// checkOverrides is the recipe in force with one check's own env and seed, for that check's capture only.
func (v *vt) checkOverrides(id string, r *Recipe) (*Recipe, error) {
	data, err := os.ReadFile(filepath.Join(v.checkDir(id), checkRunFile))
	shape := fmt.Sprintf("evidence/%s/%s/%s must be a JSON object with 'env' (names to plain values) and or 'seed' (a command), such as "+
		"{\"env\": {\"MAIL_URL\": \"http://127.0.0.1:9/\"}}.", checksDir, id, checkRunFile)
	var m map[string]jsontext.Value
	if err != nil || json.Unmarshal(data, &m) != nil || m == nil {
		return nil, refused("overrides-invalid", "%s", shape)
	}
	for k := range m {
		if k != "env" && k != "seed" {
			return nil, refused("overrides-invalid", "%s", shape)
		}
	}
	if r == nil {
		return nil, refused("overrides-without-recipe", "%s has its own overrides (%s), which change how MACH starts the app, but the project has no verify.run yet. "+
			"Find how the app runs and keep it with 'mach verify save-run %s ...', then capture %s again.", id, checkRunFile, v.t.ID, id)
	}
	env := map[string]string{}
	if raw, ok := m["env"]; ok && string(raw) != "null" {
		var obj map[string]any
		if json.Unmarshal(raw, &obj) != nil {
			return nil, refused("overrides-invalid", "'env' in evidence/%s/%s/%s must map names to plain values.", checksDir, id, checkRunFile)
		}
		for k, val := range obj {
			text, ok := plainValue(val)
			if !ok {
				return nil, refused("overrides-invalid", "'env' in evidence/%s/%s/%s must map names to plain values.", checksDir, id, checkRunFile)
			}
			env[k] = text
		}
	}
	secret := secretNames(env)
	for k, val := range env {
		if len(scan.InText(val)) > 0 && !contains(secret, k) {
			secret = append(secret, k)
		}
	}
	if len(secret) > 0 {
		return nil, refused("secret-in-overrides", "%s in %s's %s looks like a secret. Evidence holds synthetic values only.", strings.Join(secret, ", "), id, checkRunFile)
	}
	merged := *r
	merged.Env = map[string]string{}
	for k, val := range r.Env {
		merged.Env[k] = val
	}
	for k, val := range env {
		merged.Env[k] = val
	}
	var seed string
	if raw, ok := m["seed"]; ok && json.Unmarshal(raw, &seed) == nil && strings.TrimSpace(seed) != "" {
		merged.Seed = strings.TrimSpace(seed)
	}
	return &merged, nil
}

// captureOne runs one check's driver, against the running app when MACH started one, into that check's own folder.
func (v *vt) captureOne(id string, a *app, f *captureFlags) (map[string]any, error) {
	folder := v.checkDir(id)
	if v.res.CapturedFiles == nil {
		v.res.CapturedFiles = map[string][]string{}
	}
	for _, name := range v.res.CapturedFiles[id] { // what the last try produced; the driver and the verifier's own files stay
		if path := v.ev(name); isFile(path) && filepath.Base(path) != driverFile {
			os.Remove(path)
		}
	}
	before := map[string]time.Time{}
	filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if st, err := os.Stat(path); err == nil {
				before[path] = st.ModTime()
			}
		}
		return nil
	})
	base := ""
	if a != nil {
		base = a.recipe.BaseURL
	}
	argv := []string{driverShell, filepath.Join(folder, driverFile)}
	shownArgv := []string{driverShell, "evidence/" + checksDir + "/" + id + "/" + driverFile}
	var offset int64
	if a != nil {
		if st, err := os.Stat(v.ev(appLog)); err == nil {
			offset = st.Size()
		}
	}
	env, err := v.driverEnv(id, base)
	if err != nil {
		return nil, err
	}
	run, err := runDriver(v.c, argv, v.work, env, time.Duration(*f.timeout)*time.Second, "")
	if err != nil {
		return nil, fmt.Errorf("running the driver of %s: %w", id, err)
	}
	transcript := fmt.Sprintf("$ %s\n(in %s, at %s)\n\n--- standard output ---\n%s\n\n--- standard error ---\n%s\n\nexit code: %d\nseconds: %v\n",
		strings.Join(shownArgv, " "), v.work, v.now(), strings.TrimRight(run.Stdout, " \t\n"), strings.TrimRight(run.Stderr, " \t\n"), run.Code, run.Seconds)
	os.MkdirAll(folder, 0o755)
	os.WriteFile(filepath.Join(folder, runLog), []byte(transcript), 0o644)
	if a != nil {
		if data, err := os.ReadFile(v.ev(appLog)); err == nil && int64(len(data)) > offset {
			if during := string(data[offset:]); strings.TrimSpace(during) != "" {
				os.WriteFile(filepath.Join(folder, "app.log"), []byte(during), 0o644)
			}
		}
	}
	produced := []string{}
	filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == driverFile {
			return nil
		}
		st, err := os.Stat(path)
		if err != nil {
			return nil
		}
		was, existed := before[path]
		if !existed || !st.ModTime().Equal(was) || d.Name() == runLog || d.Name() == "app.log" {
			produced = append(produced, v.relEvidence(resolve(path)))
		}
		return nil
	})
	sort.Strings(produced)
	v.res.CapturedFiles[id] = produced
	_, dropped := v.res.Records[id]
	delete(v.res.Records, id)
	if v.res.Tries == nil {
		v.res.Tries = map[string][]Try{}
	}
	note := strings.Join(strings.Fields(*f.note), " ")
	v.res.Tries[id] = append(v.res.Tries[id], Try{At: v.now(), ExitCode: run.Code, Seconds: run.Seconds, Note: note})
	tries := v.res.Tries[id]
	failed := 0
	for _, t := range tries {
		if t.ExitCode != 0 {
			failed++
		}
	}
	status := "CAPTURED"
	seen := v.notSeen(id)
	switch {
	case run.Code != 0 && len(seen) > 0:
		status = "NOT_SEEN" // the driver stopped at an expectation that did not hold: what the app did, not a broken driver
	case run.Code != 0:
		status = "DRIVER_FAILED"
	}
	out := map[string]any{"id": id, "status": status, "exit_code": run.Code, "seconds": run.Seconds, "folder": "evidence/" + checksDir + "/" + id + "/",
		"files": produced, "failed_tries": failed}
	if dropped {
		out["record_dropped"] = fmt.Sprintf("The earlier record of %s was dropped: its evidence was captured again. Record it again.", id)
	}
	if run.Code != 0 && failed >= v.set.maxTries {
		for k, val := range v.atTheCap(id, a, tries, failed, run.Code) {
			out[k] = val
		}
	} else if status == "NOT_SEEN" {
		out["said"] = fmt.Sprintf("The driver stopped where the app did not do what the spec says (%s). Record %s as failed with its folder as "+
			"the evidence. If the driver looked in the wrong place, fix it and capture again (try %d of %d).", seen[0], id, failed, v.set.maxTries)
	} else if run.Code != 0 {
		out["said"] = fmt.Sprintf("The driver did not finish its work (exit code %d); try %d of %d. Read %s, fix the driver (not the app), and capture again. "+
			"Give --note to say what you tried.", run.Code, failed, v.set.maxTries, runLog)
	}
	return out, nil
}

func resolve(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// atTheCap decides by rule once a check's driver failed verify.max_tries times. A broken driver never costs the builder
// a round: a contradiction the driver saw with the app answering is a failed check, with that evidence; otherwise the
// check is proven by its tests instead; when no test names it either, it is unproven, and finish stops for a person.
func (v *vt) atTheCap(id string, a *app, tries []Try, failed, code int) map[string]any {
	lastNote := ""
	for i := len(tries) - 1; i >= 0; i-- {
		if tries[i].Note != "" {
			lastNote = tries[i].Note
			break
		}
	}
	seen := v.notSeen(id)
	target := v.targetByID()[id]
	answered := a == nil || a.ready
	if len(seen) > 0 && answered {
		var files []EvidenceFile
		for _, name := range v.checkFolderFiles(id) {
			st, _ := os.Stat(v.ev(name))
			var size int64
			if st != nil {
				size = st.Size()
			}
			files = append(files, EvidenceFile{File: name, SHA256: sha(v.ev(name)), Bytes: size})
		}
		shownSeen := seen
		if len(shownSeen) > 3 {
			shownSeen = shownSeen[:3]
		}
		note := fmt.Sprintf("The driver's own expectations saw the app not do what the spec says (%s). MACH recorded this after %d failed tries.",
			strings.Join(shownSeen, "; "), failed)
		if lastNote != "" {
			note += " The verifier's note: " + lastNote
		}
		v.res.Records[id] = Record{Kind: target.Kind, Result: "fail", At: v.now(), By: "MACH", Evidence: files, Note: note}
		return map[string]any{"status": "FAILED", "said": fmt.Sprintf("%s is recorded as failed: the driver saw the app contradict the spec (%s). It goes back to the "+
			"builder with that evidence. Carry on with the other checks.", id, seen[0])}
	}
	reason := fmt.Sprintf("its driver failed %d times without a verdict (last exit code %d)", failed, code)
	if lastNote != "" {
		reason += "; the verifier's note: " + lastNote
	}
	if v.res.NotDriven == nil {
		v.res.NotDriven = map[string]NotDriven{}
	}
	v.res.NotDriven[id] = NotDriven{Reason: reason, At: v.now(), LastOutput: checksDir + "/" + id + "/" + runLog}
	v.forget()
	target = v.targetByID()[id]
	if prepared := v.prepareTestEvidence(v.c, []Target{target}, v.res.Suite); prepared != nil {
		merged := map[string]TestsCheck{}
		if v.res.TestsProof != nil {
			for k, c := range v.res.TestsProof.Checks {
				merged[k] = c
			}
		}
		for k, c := range prepared.Checks {
			merged[k] = c
		}
		v.res.TestsProof = &TestsProof{Run: prepared.Run, Checks: merged}
	}
	if v.res.TestsProof != nil && len(v.res.TestsProof.Checks[id].Files) > 0 {
		return map[string]any{"status": "PROVEN_BY_TESTS", "said": fmt.Sprintf("%s is not driven: %s. It is proven by the builder's tests instead: read "+
			"evidence/%s/%s/%s, audit them, and record it. Carry on with the other checks.", id, reason, checksDir, id, testsLog)}
	}
	exit, last := code, checksDir+"/"+id+"/"+runLog
	v.res.Unproven[id] = Unproven{Tries: len(tries), FailedTries: failed, ExitCode: &exit, At: v.now(), LastOutput: &last, Note: &lastNote, Reason: reason}
	return map[string]any{"status": "UNPROVEN", "said": fmt.Sprintf("%s is not driven (%s), and no test names it, so it is unproven. MACH does not run it again. "+
		"Carry on with the other checks; finish stops the ticket for a person, who carries it on with guidance.", id, reason)}
}

// appNotReady is one try of running the app that did not get ready. At verify.max_tries this verification run is
// proven by the tests; the next start tries the app again.
func (v *vt) appNotReady(a *app, ids []string) (any, error) {
	v.res.RunTries = append(v.res.RunTries, RunTry{At: v.now(), Start: a.recipe.Start, Problem: a.problem, Seconds: a.seconds})
	out := fields{"status": "APP_NOT_READY", "problem": a.problem, "app_log": "evidence/" + appLog, "log_tail": a.tail(30),
		"tries": len(v.res.RunTries), "checks": ids}
	if a.needsStop != nil {
		// A background start with no stop command: MACH never drives what it cannot stop. Not a refusal: this run is
		// proven by the tests, and the recipe is completed with save-run.
		said, err := v.fallToTests(a.problem + " (verify.run in .factory/config.json)")
		if err != nil {
			return nil, err
		}
		likely := *a.needsStop
		out["status"], out["said"] = "PROVEN_BY_TESTS", said
		if likely != "" {
			out["recipe_needs_stop"] = likely
		} else {
			out["recipe_needs_stop"] = nil
			likely = "<the command that stops it>"
		}
		out["next"] = fmt.Sprintf("Complete the recipe: mach verify save-run %s --start \"%s\" --ready <as before> --stop \"%s\". Meanwhile read "+
			"evidence/%s/<ID>/%s for each check and record it.", v.t.ID, a.recipe.Start, likely, checksDir, testsLog)
		return answer(out, said), v.save()
	}
	if len(v.res.RunTries) >= v.set.maxTries {
		said, err := v.fallToTests(fmt.Sprintf("The app did not start after %d tries (%s).", len(v.res.RunTries), a.problem))
		if err != nil {
			return nil, err
		}
		out["status"], out["said"] = "PROVEN_BY_TESTS", said
		out["next"] = fmt.Sprintf("Read evidence/%s/<ID>/%s for each check not yet recorded, audit the tests it names, and record each check.", checksDir, testsLog)
	} else {
		out["next"] = fmt.Sprintf("Read the app's log. If MACH starts the app the wrong way, find the right way in the project's own documentation and try it with "+
			"'mach verify save-run %s --start \"<command>\" --ready <address, port or line>'; MACH keeps it once it works. Then capture again. Try %d of %d.",
			v.t.ID, len(v.res.RunTries), v.set.maxTries)
	}
	return answer(out, a.problem), v.save()
}

// fallToTests proves this verification run by the tests, with the choice said. The next start tries the app again,
// and a recipe that works (save-run) overrides it at once.
func (v *vt) fallToTests(why string) (string, error) {
	said := why + " MACH proves this verification by the builder's tests instead; the next start tries to run the app again."
	v.res.Proof = Proof{Proof: "tests", Source: "fallback", Why: why, Said: said, At: v.now()}
	v.res.EvidenceMode = nil
	v.forget()
	if prepared := v.prepareTestEvidence(v.c, v.targets(), v.res.Suite); prepared != nil {
		v.res.TestsProof = prepared
	}
	return said, v.save()
}

// captureDriver runs the verifier's own driver from the evidence folder and saves what it printed as evidence. It
// replaces a shell redirect; it runs nothing the tool list did not already allow.
func (v *vt) captureDriver(f *captureFlags, name string, args []string) (any, error) {
	driver, err := v.evidencePath(name, "The driver")
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(driver, ".py") && isFile(driver) {
		return nil, refused("old-driver", "'%s' is a Python driver, written for an earlier version of MACH; drivers are shell scripts now, so it is not run. "+
			"Write it again as %s.sh in the evidence folder, calling mach verify do, and capture that.", name, strings.TrimSuffix(name, ".py"))
	}
	if !strings.HasSuffix(driver, ".sh") || !isFile(driver) {
		return nil, refused("no-driver", "'%s' is not a shell script (.sh) in the evidence folder. Write the driver there with your file tools first.", name)
	}
	out, err := v.evidencePath(*f.out, "The output file")
	if err != nil {
		return nil, err
	}
	rel := v.relEvidence(out)
	if contains(autoFiles, rel) || strings.HasPrefix(strings.Split(rel, "/")[0], "previous-") || out == driver || strings.HasSuffix(out, ".sh") || strings.HasSuffix(out, ".py") ||
		(len(v.res.Mocks) > 0 && strings.Split(rel, "/")[0] == mocksDir) {
		return nil, refused("reserved-file", "'%s' cannot be written by capture: it is the driver, a script, an earlier run's evidence, or a file this station writes itself.", rel)
	}
	stdin := ""
	if *f.input != "" {
		if stdin, err = v.evidencePath(*f.input, "The input file"); err != nil {
			return nil, err
		}
		if !isFile(stdin) {
			return nil, refused("no-input", "Input file '%s' does not exist in the evidence folder.", *f.input)
		}
	}
	recipe, _ := v.recipe()
	var a *app
	if recipe != nil && !*f.noApp && !v.testsOnly() {
		if a, err = v.newApp(recipe); err != nil {
			return nil, err
		}
		if !a.start(v.c) {
			a.stop(v.c)
			return v.appNotReady(a, []string{name})
		}
		defer a.stop(v.c)
	}
	base := ""
	if a != nil {
		base = a.recipe.BaseURL
	}
	passed := append([]string{}, args...)
	shown := []string{driverShell, "evidence/" + v.relEvidence(driver)}
	for _, p := range passed {
		shown = append(shown, proc.Quote(p))
	}
	env, err := v.driverEnv("", base)
	if err != nil {
		return nil, err
	}
	run, err := runDriver(v.c, append([]string{driverShell, driver}, passed...), v.work, env, time.Duration(*f.timeout)*time.Second, stdin)
	if err != nil {
		return nil, err
	}
	line := "$ " + strings.Join(shown, " ")
	if *f.input != "" {
		line += " < evidence/" + *f.input
	}
	text := fmt.Sprintf("%s\n(in %s, at %s)\n\n--- standard output ---\n%s\n\n--- standard error ---\n%s\n\nexit code: %d\nseconds: %v\n",
		line, v.work, v.now(), strings.TrimRight(run.Stdout, " \t\n"), strings.TrimRight(run.Stderr, " \t\n"), run.Code, run.Seconds)
	os.MkdirAll(filepath.Dir(out), 0o755)
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		return nil, err
	}
	return answer(fields{"status": "CAPTURED", "file": rel, "exit_code": run.Code, "seconds": run.Seconds, "bytes": len(text),
		"next": "Read evidence/" + rel + ", then record what it shows."}), nil
}
