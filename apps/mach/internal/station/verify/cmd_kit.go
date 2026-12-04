package verify

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/scan"
	"mach/internal/store"
)

// ---- the project's verify kit, .factory/verify-kit ----

var (
	kitNameRE   = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*\.[A-Za-z0-9]+$`)
	kitSuffixes = []string{".py", ".json", ".sql", ".txt", ".md", ".yaml", ".yml", ".csv", ".toml", ".js", ".ts", ".http"}
	envNameRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

const kitReadme = `# Verify kit

MACH keeps this folder beside the project's settings. Every verification driver can import the Python files here, so a
ticket starts from what earlier tickets found works: seeding test data, faked outside services, signing in.

The verifier adds a file with ` + "`mach verify kit <ticket> --add <file in the evidence folder> --as <name>`" + `. A person may edit or
remove anything here. It never holds secrets: use synthetic data and test-only values.
`

func kitNameOK(name string) bool {
	return kitNameRE.MatchString(name) && contains(kitSuffixes, strings.ToLower(filepath.Ext(name))) && strings.ToLower(name) != "readme.md"
}

type kitFlags struct{ add, rename, as *string }

func (s *station) kit() verb {
	return verb{name: "kit", args: "<ticket>", summary: "list the project's verify kit (.factory/verify-kit), or add a file from the evidence folder to it",
		flags: func(fs *flag.FlagSet) any {
			return &kitFlags{add: fs.String("add", "", "a file in the evidence folder to add to the kit"),
				rename: fs.String("rename", "", "a file already in the kit to give another name (with --as)"),
				as:     fs.String("as", "", "its name in the kit, such as seed.py or fakes/mail.py")}
		},
		run: func(v *vt, f any) (any, error) { return v.kit(f.(*kitFlags)) }}
}

func (v *vt) kit(f *kitFlags) (any, error) {
	kit := v.kitDir()
	var added *KitAdded
	switch {
	case *f.add != "":
		if err := v.requireStarted(); err != nil {
			return nil, err
		}
		source, err := v.evidencePath(*f.add, "The file to add")
		if err != nil {
			return nil, err
		}
		if !isFile(source) {
			return nil, refused("kit-missing", "'%s' does not exist in the evidence folder. Write it there first.", *f.add)
		}
		name := *f.as
		if name == "" {
			name = filepath.Base(source)
		}
		if !kitNameOK(name) {
			return nil, refused("kit-name", "'%s' is not a usable name in the kit: plain letters, numbers, '-' and '_', folders with '/', ending in one of %s.",
				name, strings.Join(kitSuffixes, ", "))
		}
		data, _ := os.ReadFile(source)
		if kinds := scan.InText(string(data)); len(kinds) > 0 {
			return nil, refused("secret-in-kit", "Not added: '%s' looks like it holds a secret (%s). The kit is kept with the project's settings, "+
				"so it holds synthetic data and test-only values only. Take the secret out, then add it again.", *f.add, strings.Join(kinds, ", "))
		}
		target := filepath.Join(kit, filepath.FromSlash(name))
		if !isFile(filepath.Join(kit, "README.md")) {
			if err := store.WriteFile(filepath.Join(kit, "README.md"), []byte(kitReadme), 0o644); err != nil {
				return nil, err
			}
		}
		replaced := isFile(target)
		if err := store.WriteFile(target, data, 0o644); err != nil {
			return nil, err
		}
		added = &KitAdded{Name: name, From: "evidence/" + v.relEvidence(source), Replaced: &replaced, At: v.now(), SHA256: sha(target)}
	case *f.rename != "":
		if err := v.requireStarted(); err != nil {
			return nil, err
		}
		old := filepath.Join(kit, filepath.FromSlash(*f.rename))
		if rel, err := filepath.Rel(kit, old); err != nil || strings.HasPrefix(rel, "..") || !isFile(old) {
			return nil, refused("kit-missing", "'%s' is not a file in the verify kit (%s).", *f.rename, kit)
		}
		name := *f.as
		if !kitNameRE.MatchString(name) || !contains(kitSuffixes, strings.ToLower(filepath.Ext(name))) || isFile(filepath.Join(kit, name)) || isDir(filepath.Join(kit, name)) {
			return nil, refused("kit-name", "Give a new, unused name with --as, such as kit_%s.", filepath.Base(*f.rename))
		}
		target := filepath.Join(kit, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(target), 0o755)
		if err := os.Rename(old, target); err != nil {
			return nil, err
		}
		added = &KitAdded{Name: name, RenamedFrom: *f.rename, At: v.now(), SHA256: sha(target)}
	}
	listing := v.kitListing()
	out := fields{"status": "KIT", "dir": listing["dir"], "files": listing["files"], "note": "Every driver can import these files. A person can change or remove them."}
	if added != nil {
		v.res.KitAdded = append(v.res.KitAdded, *added)
		if err := v.save(); err != nil {
			return nil, err
		}
		out["status"], out["added"] = "ADDED", added
	}
	return answer(out, fmt.Sprintf("The verify kit (%s): %s.", kit, listOrNone(listing["files"].([]string)))), nil
}

// ---- trying a way to run the app, and keeping it as verify.run ----

type saveRunFlags struct {
	start, ready, stop, seed, baseURL *string
	env                               *cli.List
	detached                          *bool
	timeout                           *int
}

func (s *station) saveRun() verb {
	return verb{name: "save-run", args: "<ticket> --start CMD --ready URL|PORT|LINE", summary: "try a way to run the app and keep it as verify.run in .factory/config.json when it works",
		flags: func(fs *flag.FlagSet) any {
			return &saveRunFlags{start: fs.String("start", "", "the command that starts the app"),
				ready:    fs.String("ready", "", "how MACH knows it is ready: an address that answers, a port that opens, or a line it prints"),
				stop:     fs.String("stop", "", "a command that stops it, such as 'docker compose down' (MACH also ends the process group)"),
				seed:     fs.String("seed", "", "a command run once the app is ready"),
				baseURL:  fs.String("base-url", "", "the app's base address, when it is not the ready address's"),
				env:      list(fs, "env", "NAME=VALUE for the app, synthetic values only (repeatable)"),
				detached: fs.Bool("detached", false, "the start command starts the app in the background and ends; needs --stop"),
				timeout:  fs.Int("timeout", 0, "seconds to wait for ready (default 120)")}
		},
		run: func(v *vt, f any) (any, error) { return v.saveRun(f.(*saveRunFlags)) }}
}

func (v *vt) saveRun(f *saveRunFlags) (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	if *f.start == "" || *f.ready == "" {
		return nil, cli.Usagef("save-run needs --start and --ready")
	}
	env := map[string]string{}
	for _, item := range *f.env {
		name, value, ok := strings.Cut(item, "=")
		if !ok || !envNameRE.MatchString(name) {
			return nil, refused("recipe-invalid", "--env takes NAME=VALUE; '%s' is not that.", item)
		}
		env[name] = value
	}
	secret := secretNames(env)
	for name, value := range env {
		if len(scan.InText(value)) > 0 {
			secret = append(secret, name+" (its value)")
		}
	}
	for _, text := range []string{*f.start, *f.stop, *f.seed} {
		if len(scan.InText(text)) > 0 {
			secret = append(secret, "the commands")
			break
		}
	}
	if len(secret) > 0 {
		return nil, refused("secret-in-recipe", "Not kept: %s looks like a secret, and verify.run is kept in the project's settings. Give the app "+
			"synthetic values only (a test-only key or a fake service), then try again.", strings.Join(secret, ", "))
	}
	raw := map[string]any{"start": *f.start, "ready": *f.ready}
	if *f.detached {
		raw["detached"] = true
	}
	for k, val := range map[string]string{"stop": *f.stop, "seed": *f.seed, "base_url": *f.baseURL} {
		if val != "" {
			raw[k] = val
		}
	}
	if *f.timeout != 0 {
		raw["timeout"] = *f.timeout
	}
	if len(env) > 0 {
		raw["env"] = env
	}
	data, _ := json.Marshal(raw)
	recipe, err := normalise(data)
	if err != nil {
		return nil, refused("recipe-invalid", "%s", err.Error())
	}
	a, err := v.newApp(recipe)
	if err != nil {
		return nil, err
	}
	ready := a.start(v.c)
	a.stop(v.c)
	if !ready && a.needsStop != nil { // a background start: it needs its stop command before MACH keeps it
		likely := *a.needsStop
		var shown any = likely
		if likely == "" {
			shown, likely = nil, "<the command that stops it>"
		}
		return answer(fields{"status": "NEEDS_STOP", "problem": a.problem, "likely_stop": shown, "stopped": a.stoppedHow,
			"next": fmt.Sprintf("Nothing was saved. Try again with --stop \"%s\": MACH runs it after every capture, also when one fails or the run is stopped.", likely)}, a.problem), nil
	}
	if !ready { // a guess that did not work: never counted toward any cap, and nothing is saved
		return answer(fields{"status": "NOT_READY", "problem": a.problem, "app_log": "evidence/" + appLog, "log_tail": a.tail(30),
			"next": "Nothing was saved. Read the app's log, find another way in the project's own documentation, and try save-run again."}, a.problem), nil
	}
	kept := map[string]any{"start": recipe.Start, "ready": recipe.Ready}
	if a.detached || recipe.Detached {
		kept["detached"] = true
	}
	for k, val := range map[string]string{"stop": recipe.Stop, "seed": recipe.Seed, "base_url": recipe.BaseURL} {
		if val != "" {
			kept[k] = val
		}
	}
	if len(recipe.Env) > 0 {
		kept["env"] = recipe.Env
	}
	if recipe.Timeout != readyTimeout {
		kept["timeout"] = recipe.Timeout
	}
	keptJSON, err := json.Marshal(kept, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	replaced, err := saveRecipe(v.t.Project, v.appType(), keptJSON)
	if err != nil {
		return nil, err
	}
	if v.cfg, err = config.Load(v.t.Project); err != nil {
		return nil, err
	}
	v.set = readSettings(v.cfg)
	said := "MACH saved how to run this app as verify.run in .factory/config.json, so later tickets start it the same way. A person can change it there. " + describe(recipe)
	v.res.RunRecipe = recipe
	v.res.RecipeSaved = &RecipeSaved{Recipe: keptJSON, At: v.now(), Said: said, Replaced: replaced}
	if v.res.Proof.Source == "fallback" { // a recipe that works overrides the fallback at once
		v.res.Proof = v.decideProof()
		v.res.RunTries = []RunTry{}
		v.forget()
		said += " The app runs again, so this verification drives it again."
	}
	if err := v.save(); err != nil {
		return nil, err
	}
	out := fields{"status": "SAVED", "where": store.In(v.t.Project).Config(), "setting": "verify.run", "recipe": kept, "seconds_to_ready": a.seconds,
		"stopped": a.stoppedHow, "said": said, "next": "Capture your checks: mach verify capture " + v.t.ID + " <ID> (MACH starts and stops the app each time)."}
	if len(replaced) > 0 {
		var was any
		json.Unmarshal(replaced, &was)
		out["replaced"] = was
	}
	return answer(out, said), nil
}

// saveRecipe writes verify.run (or verify.run.<app type>, where the project keeps one recipe per app type) into
// .factory/config.json, changing nothing else in the file: every other member keeps its place and its text. It
// returns the recipe it replaced, or nil.
func saveRecipe(project, appType string, recipe jsontext.Value) (jsontext.Value, error) {
	path := store.In(project).Config()
	unlock, err := store.Lock(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	top, ok := members(data)
	if !ok {
		return nil, refused("config-unreadable", ".factory/config.json is not a JSON object, so MACH cannot add verify.run to it. A person fixes the file, then try again.")
	}
	section, ok := members(get(top, "verify"))
	if !ok {
		section = nil
	}
	var replaced jsontext.Value
	current, perType := members(get(section, "run"))
	_, hasStart := find(current, "start")
	if perType && !hasStart && len(current) > 0 {
		replaced = get(current, appType)
		current = put(current, appType, recipe)
		section = put(section, "run", object(current))
	} else {
		replaced = get(section, "run")
		section = put(section, "run", recipe)
	}
	top = put(top, "verify", object(section))
	out := jsontext.Value(object(top))
	if err := out.Indent(jsontext.WithIndent("  ")); err != nil {
		return nil, err
	}
	if err := store.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return nil, err
	}
	return replaced, nil
}

// members is a JSON object's members in their order; false when it is not an object.
func members(data []byte) ([]member, bool) {
	if len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		return nil, false
	}
	if !jsontext.Value(data).IsValid() {
		return nil, false
	}
	return orderedObject(jsontext.Value(data)), true
}

func find(ms []member, name string) (int, bool) {
	for i, m := range ms {
		if m.name == name {
			return i, true
		}
	}
	return -1, false
}

func get(ms []member, name string) jsontext.Value {
	if i, ok := find(ms, name); ok {
		return ms[i].value
	}
	return nil
}

func put(ms []member, name string, value jsontext.Value) []member {
	if i, ok := find(ms, name); ok {
		ms[i].value = value
		return ms
	}
	return append(ms, member{name, value})
}

func object(ms []member) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		name, _ := json.Marshal(m.name)
		b.Write(name)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}
