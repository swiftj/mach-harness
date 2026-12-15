package setup

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
)

func refuseGit() error { return refusal.New("no-git", gitMissing) }

// How each ticket's work is kept apart: workspace.isolation in .factory/config.json.
const (
	isolationEnv     = "MACH_ISOLATION"
	isolationDefault = "auto"
)

var isolationKeys = []string{"auto", "worktree", "clone"}

var isolationChoices = map[string]string{
	"auto":     "Automatic (recommended): Git worktrees, or a clone for each ticket where a sandbox stops Git making worktrees",
	"worktree": "Always Git worktrees",
	"clone":    "Always a clone for each ticket",
}

// isolationIn is workspace.isolation as the project's existing settings say it; "" when they do not.
func isolationIn(project string) string {
	var c struct {
		Workspace struct {
			Isolation string `json:"isolation"`
		} `json:"workspace"`
	}
	data, err := os.ReadFile(store.In(project).Config())
	if err != nil || store.Unmarshal(data, &c) != nil {
		return ""
	}
	return c.Workspace.Isolation
}

// terminal reports whether a person is at a terminal to answer: never when install.sh is piped from curl, in CI, or in a
// test.
func terminal(in io.Reader, out io.Writer) bool {
	fi, ok1 := in.(*os.File)
	fo, ok2 := out.(*os.File)
	if !ok1 || !ok2 {
		return false
	}
	si, err1 := fi.Stat()
	so, err2 := fo.Stat()
	return err1 == nil && err2 == nil && si.Mode()&os.ModeCharDevice != 0 && so.Mode()&os.ModeCharDevice != 0
}

// chooseIsolation is the person's choice: --isolation, else MACH_ISOLATION, else their answer when a person is at a
// terminal and the settings do not say yet. "" when nobody chose (auto holds then).
func chooseIsolation(given string, env func(string) string, ask bool, in io.Reader, out io.Writer) (string, error) {
	if given != "" {
		if _, ok := isolationChoices[given]; !ok {
			return "", refusal.Newf("bad-isolation", "--isolation is '%s'; it can be %s.", given, strings.Join(isolationKeys, ", ")).
				Then("Run this again with one of those.")
		}
		return given, nil
	}
	if named := strings.ToLower(strings.TrimSpace(env(isolationEnv))); named != "" {
		if _, ok := isolationChoices[named]; !ok {
			return "", refusal.Newf("bad-isolation", "%s is '%s'; it can be %s.", isolationEnv, named, strings.Join(isolationKeys, ", ")).
				Then("Set it to one of those, or unset it, and run this again.")
		}
		return named, nil
	}
	if !ask || !terminal(in, out) {
		return "", nil
	}
	return askOne(in, out, "How should MACH keep each ticket's work apart?", isolationKeys, isolationChoices), nil
}

// askOne asks a person at a terminal to choose one of keys, the first by default: the question, a numbered line for each
// choice, then the prompt again until the answer is a number shown or Return. "" when the input ends on anything else.
func askOne(in io.Reader, out io.Writer, question string, keys []string, choices map[string]string) string {
	fmt.Fprintln(out, question)
	numbers := make([]string, len(keys))
	for i, k := range keys {
		numbers[i] = strconv.Itoa(i + 1)
		fmt.Fprintf(out, "  %d. %s\n", i+1, choices[k])
	}
	listed := strings.Join(numbers[:len(numbers)-1], ", ") + " or " + numbers[len(numbers)-1]
	reader := bufio.NewReader(in)
	for {
		fmt.Fprintf(out, "Choose %s [1]: ", listed)
		line, err := reader.ReadString('\n')
		answer := strings.TrimSpace(line)
		if answer == "" {
			return keys[0]
		}
		if i := slices.Index(numbers, answer); i >= 0 {
			return keys[i]
		}
		if err != nil {
			return ""
		}
		fmt.Fprintf(out, "Type %s, or press Return for 1.\n", listed)
	}
}

// isolationNote says how each ticket's work is kept apart, and sets a choice in settings that were already there and do
// not say. A value a person set is never changed.
func isolationNote(project, chosen string, fresh bool, had string, dry bool) string {
	const lead = "checkout "
	if fresh {
		value := chosen
		if value == "" {
			value = isolationDefault
		}
		verb := "is"
		if dry {
			verb = "would be"
		}
		return fmt.Sprintf("%seach ticket's work %s kept apart: %s (workspace.isolation %q)", lead, verb,
			strings.Replace(isolationChoices[value], " (recommended)", "", 1), value)
	}
	if had != "" {
		if chosen != "" && chosen != had {
			return fmt.Sprintf("%skept workspace.isolation %q, as .factory/config.json says; change it there to %q if you want that", lead, had, chosen)
		}
		return ""
	}
	if chosen == "" || chosen == isolationDefault {
		return ""
	}
	if dry {
		return fmt.Sprintf("%swould set workspace.isolation %q in .factory/config.json", lead, chosen)
	}
	if _, err := config.Set(project, "workspace.isolation", chosen); err != nil {
		return fmt.Sprintf("%scould not set workspace.isolation (%v); set it to %q in .factory/config.json yourself", lead, err, chosen)
	}
	return fmt.Sprintf("%sset workspace.isolation %q in .factory/config.json: %s", lead, chosen, isolationChoices[chosen])
}

// defaultSettings writes, on an update, every setting the configuration does not say yet at its default, so the file
// shows each one. Nothing a person set changes, and MACH behaves the same: an absent setting already meant its default.
func defaultSettings(project string, fsys fs.FS, dry bool) string {
	const lead = "settings "
	path := store.In(project).Config()
	template, err := fs.ReadFile(fsys, "templates/config.json")
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return lead + "could not add the missing settings to .factory/config.json (it cannot be read); MACH uses their defaults"
	}
	merged, added, err := mergeMissing(jsontext.Value(data), jsontext.Value(template), "")
	if err != nil || len(added) == 0 {
		return "" // a file that is not one object is the doctor's to report
	}
	shown := strings.Join(added[:min(8, len(added))], ", ")
	if len(added) > 8 {
		shown += fmt.Sprintf(" and %d more", len(added)-8)
	}
	if dry {
		return fmt.Sprintf("%swould add %d setting(s) at their defaults to .factory/config.json: %s", lead, len(added), shown)
	}
	out, err := indented(merged)
	if err == nil {
		err = store.WriteFile(path, out, 0o644)
	}
	if err != nil {
		return fmt.Sprintf("%scould not add the missing settings to .factory/config.json (%v); MACH uses their defaults", lead, err)
	}
	return fmt.Sprintf("%sadded %d setting(s) at their defaults to .factory/config.json, so each can be seen and changed there: %s. "+
		"Nothing you set was changed.", lead, len(added), shown)
}

// The shared remote on GitHub, read as Product Studio reads it: the address as configured, never one rewritten by
// url.<base>.insteadOf. Only OWNER/REPO is ever said, never the address.
var githubRemote = regexp.MustCompile(`^(?:https://(?:[^/@\s]+@)?github\.com/|ssh://git@github\.com/|git@github\.com:)` +
	`([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)

const (
	toLocal  = `To keep them on this computer instead, set "tickets.provider" to "local" in .factory/config.json.`
	toGitHub = `To file them as GitHub issues in %s, set "tickets.provider" to "github" in .factory/config.json.`
)

// ticketHome is where MACH's own tickets go by default, from the repository alone, with no network: ("github",
// "OWNER/REPO") when the project is the top of a repository whose origin remote is on GitHub, else ("local", why).
func ticketHome(ctx context.Context, project string) (where, detail string) {
	top := topOf(ctx, project)
	if top == "" {
		return "local", ""
	}
	if !samePath(top, project) {
		return "local", "this folder is inside a Git repository but is not its top folder"
	}
	address, _ := gitSays(ctx, project, "config", "--get", "remote.origin.url")
	address = strings.TrimSpace(address)
	if m := githubRemote.FindStringSubmatch(address); m != nil {
		return "github", m[1]
	}
	if address != "" {
		return "local", "this Git repository's origin remote is not on GitHub"
	}
	return "local", "this Git repository has no origin remote"
}

// ticketNotes say where MACH's own tickets will be kept. Settings that were already there are never changed; when they
// still keep tickets here although the project is on GitHub, one line says how to switch, once in the project's life.
func ticketNotes(project, where, detail string, fresh, dry bool) []string {
	will := "will be"
	if dry {
		will = "would be"
	}
	if fresh {
		if where == "github" {
			return []string{fmt.Sprintf("tickets  MACH's own tickets %s GitHub issues in %s, the repository's origin remote", will, detail),
				"         " + toLocal}
		}
		line := fmt.Sprintf("tickets  MACH's own tickets %s kept in .factory/tickets/", will)
		if detail != "" {
			line += " (" + detail + ")"
		}
		return []string{line}
	}
	if where != "github" {
		return nil
	}
	cfg, _, err := config.Read(project)
	if err != nil || (cfg.Tickets.Provider != "" && cfg.Tickets.Provider != "local") {
		return nil
	}
	m, found, err := readManifest(project)
	if err != nil {
		return nil
	}
	for _, s := range m.Said {
		if s == "tickets.provider" {
			return nil
		}
	}
	if !dry && found {
		m.Said = append(m.Said, "tickets.provider")
		_ = writeManifest(project, m)
	}
	return []string{"tickets  MACH's own tickets stay in .factory/tickets/, as .factory/config.json says. " + fmt.Sprintf(toGitHub, detail)}
}

var faultName = regexp.MustCompile(`^[0-9a-f]{12}\.json$`)

// clearOldErrors removes the internal errors this machine recorded while it ran another version of MACH
// (.factory/local/faults/): the update may have fixed them, and one that has not is recorded again the next time it
// happens. A record made by this version is kept. Nothing else in .factory/local is touched.
func clearOldErrors(project, version string, dry bool) string {
	where := store.In(project).Local("faults")
	if info, err := os.Lstat(where); err != nil || !info.IsDir() {
		return ""
	}
	entries, err := os.ReadDir(where)
	if err != nil {
		return ""
	}
	var old []string
	for _, e := range entries {
		if !faultName.MatchString(e.Name()) || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		var r struct {
			Mach *struct {
				Version string `json:"version"`
			} `json:"mach"`
		}
		data, err := os.ReadFile(filepath.Join(where, e.Name()))
		if err != nil || store.Unmarshal(data, &r) != nil {
			continue
		}
		if r.Mach == nil || r.Mach.Version != version {
			old = append(old, filepath.Join(where, e.Name()))
		}
	}
	if len(old) == 0 {
		return ""
	}
	count := fmt.Sprintf("%d internal error", len(old))
	if len(old) != 1 {
		count += "s"
	}
	if dry {
		return "errors   would clear " + count + " recorded on this machine by another version of MACH"
	}
	gone := 0
	for _, p := range old {
		if os.Remove(p) == nil {
			gone++
		}
	}
	if gone != len(old) {
		return fmt.Sprintf("errors   cleared %d of %s recorded on this machine by another version of MACH; one that still happens is recorded again", gone, count)
	}
	return "errors   cleared " + count + " recorded on this machine by another version of MACH; one that still happens is recorded again"
}
