package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/adr"
	"mach/internal/store"
)

// DataDirs are the folders the installer makes, which --fix makes again when they are missing. The setup area makes
// the same ones (0.38.1: bin/mach DATA_DIRS).
var DataDirs = []string{".factory/tickets", ".factory/inbox", ".factory/worktrees", ".factory/archive", "specs/slices"}

// OwnPrefixes are MACH's own files in a project, which an install always brings to the installed version (0.38.1:
// bin/mach OWN_PREFIXES and OWN_FILES; .factory/bin holds only MACH's programs).
var OwnPrefixes = []string{".claude/skills/mach/", ".claude/skills/mach-", ".claude/agents/mach-", ".claude/workflows/mach-", ".factory/bin/", ".factory/mach.mk"}

// RuleFiles are the project's rules agents read.
var RuleFiles = []string{"CLAUDE.md", "AGENTS.md", "REVIEW.md"}

func own(dest string) bool {
	for _, p := range OwnPrefixes {
		if strings.HasPrefix(dest, p) {
			return true
		}
	}
	return false
}

// readManifest reads the install record once; problem says what is wrong with one that is there.
func (s *session) readManifest() (problem string, there bool) {
	path := filepath.Join(s.project, filepath.FromSlash(ManifestPath))
	if !isFile(path) {
		return "", false
	}
	var m Manifest
	if p := readJSON(path, &m); p != "" {
		return p, true
	}
	s.manifest = &m
	return "", true
}

const configName = ".factory/config.json"

func (s *session) checkInstall() []Row {
	if !s.factory {
		return []Row{row("install", "MACH install", Fail, fmt.Sprintf("MACH is not installed here: %s has no .factory/ folder.", s.project),
			"Install MACH in this project with install.sh, then run this check again.")}
	}
	var rows []Row
	switch {
	case !isFile(s.layout().Config()):
		rows = append(rows, row("install.config", "Settings file", Fail, configName+" is missing.",
			"Run "+machPath+" install in this project again; it writes the settings file without touching anything else."))
	case !s.cfgOK:
		rows = append(rows, row("install.config", "Settings file", Fail, configName+" "+configProblem(s.project)+".",
			"Correct "+configName+" by hand so it is one JSON object."))
	default:
		rows = append(rows, row("install.config", "Settings file", OK, configName+" reads as a JSON object.", ""))
	}
	problem, there := s.readManifest()
	switch {
	case !there:
		rows = append(rows, row("install.manifest", "Install record", Warn,
			ManifestPath+" is missing, so MACH cannot tell what was installed, upgrade it or uninstall it cleanly.",
			"Run "+machPath+" install in this project again; it writes the record and changes nothing you made."))
	case problem != "":
		rows = append(rows, row("install.manifest", "Install record", Warn, ManifestPath+" "+problem+".",
			"Run "+machPath+" install in this project again to rewrite its record."))
	default:
		version := s.manifest.Version
		if version == "" {
			version = "(version not recorded)"
		}
		rows = append(rows, row("install.manifest", "Install record", OK, fmt.Sprintf("MACH %s recorded in %s.", version, ManifestPath), ""))
		rows = append(rows, s.checkOwnFiles())
		if kept := s.checkKeptOut(); kept != nil {
			rows = append(rows, *kept)
		}
	}
	var missing []string
	for _, f := range DataDirs {
		if !isDir(filepath.Join(s.project, filepath.FromSlash(f))) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 && s.opts.Fix {
		for _, f := range missing {
			target := filepath.Join(s.project, filepath.FromSlash(f))
			if _, err := os.Lstat(target); err == nil {
				continue // something in the way: never replaced
			}
			if os.MkdirAll(target, 0o755) == nil {
				s.created = append(s.created, f)
			}
		}
		missing = missing[:0]
		for _, f := range DataDirs {
			if !isDir(filepath.Join(s.project, filepath.FromSlash(f))) {
				missing = append(missing, f)
			}
		}
	}
	if len(missing) > 0 {
		var shown []string
		for _, m := range missing {
			shown = append(shown, m+"/")
		}
		rows = append(rows, row("install.folders", "Standard folders", Warn, "Missing: "+strings.Join(shown, ", ")+".",
			"Run /mach doctor --fix to create the missing folders."))
	} else {
		done := ""
		if len(s.created) > 0 {
			var shown []string
			for _, c := range s.created {
				shown = append(shown, c+"/")
			}
			done = " Created: " + strings.Join(shown, ", ") + "."
		}
		rows = append(rows, row("install.folders", "Standard folders", OK, "All standard folders exist."+done, ""))
	}
	return rows
}

// configProblem is what is wrong with a settings file that cannot be used, as the end of a sentence.
func configProblem(project string) string {
	data, err := os.ReadFile(store.In(project).Config())
	if err != nil {
		return "cannot be read"
	}
	var v any
	if store.Unmarshal(data, &v) != nil {
		return "is not valid JSON"
	}
	if _, ok := v.(map[string]any); !ok {
		return "is valid JSON but not an object"
	}
	return "cannot be read as MACH's settings"
}

// checkOwnFiles: MACH's own files must match the install record, or files from two versions may disagree.
func (s *session) checkOwnFiles() Row {
	var names []string
	for dest := range s.manifest.Files {
		if own(dest) {
			names = append(names, dest)
		}
	}
	sort.Strings(names)
	var changed, missing []string
	for _, dest := range names {
		data, err := os.ReadFile(filepath.Join(s.project, filepath.FromSlash(dest)))
		if err != nil {
			missing = append(missing, dest)
			continue
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != s.manifest.Files[dest] {
			changed = append(changed, dest)
		}
	}
	version := s.manifest.Version
	if version == "" {
		version = "(version not recorded)"
	}
	if len(changed)+len(missing) == 0 {
		detail := fmt.Sprintf("All %d of MACH's own installed files match the record for MACH %s.", len(names), version)
		// The same counts as `mach installed`: every file the record lists, of which these are MACH's own.
		if others := len(s.manifest.Files) - len(names); others > 0 {
			detail += fmt.Sprintf(" The record lists %d more, the project's own settings and rules, which are the project's to change: %d in all, as  mach installed  counts them.", others, len(s.manifest.Files))
		}
		return row("install.files", "MACH's files", OK, detail, "")
	}
	var counts []string
	if len(changed) > 0 {
		counts = append(counts, fmt.Sprintf("%d changed", len(changed)))
	}
	if len(missing) > 0 {
		counts = append(counts, fmt.Sprintf("%d missing", len(missing)))
	}
	first := append(changed, missing...)[0]
	return row("install.files", "MACH's files", Warn,
		fmt.Sprintf("MACH's files here do not all match the record for MACH %s (%s; first: %s), so they may come from different "+
			"versions and MACH may not run as it should.", version, strings.Join(counts, ", "), first),
		"Run "+machPath+" install in this project again: it brings every MACH file to its own version and saves any you changed in "+
			".factory/mach-backup-<time>/ first.")
}

// checkKeptOut: MACH is installed for one person, and Git is told to leave its files alone in this clone. nil outside a
// repository.
func (s *session) checkKeptOut() *Row {
	listed := s.git("ls-files", "-z", "--", ".claude", ".factory")
	if !listed.ok() {
		return nil
	}
	var tracked int
	for _, name := range strings.Split(listed.Out, "\x00") {
		if name != "" && (own(name) || name == ManifestPath) {
			tracked++
		}
	}
	if tracked > 0 {
		r := row("install.git", "Kept out of Git", Warn,
			fmt.Sprintf("%d of MACH's files are tracked by Git on this branch, so an update to MACH shows as a change to the project.", tracked),
			"Run "+machPath+" install in this project again: it takes them out of Git's index, keeps them on this computer and leaves "+
				"the removal for you to commit.")
		return &r
	}
	if !s.git("check-ignore", "-q", "--", ".factory/local/x").ok() {
		r := row("install.git", "Kept out of Git", Warn, "Nothing keeps MACH's files out of Git in this clone.",
			"Run "+machPath+" install in this project again: it adds MACH's lines to this clone's .git/info/exclude.")
		return &r
	}
	r := row("install.git", "Kept out of Git", OK, "MACH's files are kept out of Git on this computer, so updating MACH changes nothing a teammate sees.", "")
	return &r
}

func (s *session) checkRules() []Row {
	var rows []Row
	for _, name := range RuleFiles {
		// MACH's own guidance is in CLAUDE.local.md, kept out of Git; a project's CLAUDE.md is its own.
		candidates := []string{name}
		if name == "CLAUDE.md" {
			candidates = append(candidates, "CLAUDE.local.md")
		}
		found := ""
		for _, c := range candidates {
			if isFile(filepath.Join(s.project, c)) {
				found = c
				break
			}
		}
		if found != "" {
			rows = append(rows, row("rules."+name, name, OK, found+" exists.", ""))
		} else {
			rows = append(rows, row("rules."+name, name, Warn, name+" is missing; agents work without the project's rules.",
				"Run "+machPath+" install in this project again; it seeds REVIEW.md and AGENTS.md and puts MACH's section in CLAUDE.local.md."))
		}
	}
	return rows
}

func (s *session) checkADR(ctx context.Context) []Row {
	const id, title = "adr.baseline", "Architecture decision baseline"
	found, err := adr.CoverageAt(ctx, s.project, s.cfg.ADR, "")
	if err != nil {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("It could not be checked (%v).", err), "Check that Git works in this folder.")}
	}
	if len(found.Required) == 0 {
		return []Row{row(id, title, OK, "This project requires no topic (adr.required_topics is empty).", "")}
	}
	if len(found.Missing) > 0 {
		return []Row{row(id, title, Warn, fmt.Sprintf("No accepted ADR on the main branch covers: %s. No ticket is planned until each is covered.",
			strings.Join(found.Missing, ", ")),
			fmt.Sprintf("Draft them with %s, from the repository and any technical documents you already have, then accept and commit "+
				"them by pull request.", adr.BaselineCommand))}
	}
	return []Row{row(id, title, OK, fmt.Sprintf("Every required topic has an accepted ADR (%s).", strings.Join(found.Required, ", ")), "")}
}

func (s *session) checkAudit() []Row {
	const id, title = "audit", "Readiness audit"
	path := s.layout().AuditReport()
	if !isFile(path) {
		return []Row{row(id, title, Warn, "No readiness audit has been run, so no station will build yet.",
			"Run the audit station (/mach audit) when you are ready.")}
	}
	var report struct {
		Tier  string     `json:"readiness_tier"`
		Score *float64   `json:"readiness_score"`
		Rest  store.Rest `json:"-"`
	}
	if p := readJSON(path, &report); p != "" {
		return []Row{row(id, title, Warn, ".factory/audit-report.json "+p+".", "Run the audit station (/mach audit) again.")}
	}
	score := "no"
	if report.Score != nil {
		score = fmt.Sprintf("%g", *report.Score)
	}
	switch report.Tier {
	case "Gold", "Silver":
		return []Row{row(id, title, OK, fmt.Sprintf("Last audit: %s (%s points). Whether it is current is decided by the audit gate.", report.Tier, score), "")}
	case "":
		return []Row{row(id, title, Warn, ".factory/audit-report.json records no tier.", "Run the audit station (/mach audit) again.")}
	}
	return []Row{row(id, title, Warn, fmt.Sprintf("Last audit: %s (%s points); autonomous building is blocked.", report.Tier, score),
		"Work through the repository-hardening ticket, then run the audit station again.")}
}
