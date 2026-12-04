package record

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
)

// Version is the record's version: 2 ends the record with the facts release qualification reads.
const Version = 2

// DefaultDir is where records go when records.dir is unusable (the merge then refuses, and says so).
const (
	DefaultDir    = "docs/changes"
	defaultADRDir = "docs/adr"
)

var (
	partRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	// PathRE is a record's path: plain relative folders, then a ticket ID and .md. Nothing that needs quoting,
	// linking or escaping.
	PathRE     = regexp.MustCompile(`^(?:[A-Za-z0-9_][A-Za-z0-9._-]{0,99}/){1,8}[A-Za-z0-9][A-Za-z0-9._-]{0,120}\.md$`)
	ticketIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
)

// Settings is records in .factory/config.json, checked.
type Settings struct {
	Enabled bool
	Dir     string // a folder relative to the repository root, without a trailing /
	// Problem is a sentence when the settings cannot be used: the merge refuses rather than guess.
	Problem string
}

// folder is a folder relative to the repository root, and whether the setting was usable.
func folder(value, fallback string) (string, bool) {
	text := strings.Trim(strings.TrimSpace(value), "/")
	trimmed := strings.TrimSpace(value)
	if text == "" || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~") || strings.ContainsAny(text, `\:`) {
		return fallback, false
	}
	parts := strings.Split(text, "/")
	if len(parts) > 7 || parts[0] == ".factory" || parts[0] == ".git" || parts[0] == ".claude" {
		return fallback, false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || !partRE.MatchString(p) {
			return fallback, false
		}
	}
	return strings.Join(parts, "/"), true
}

func within(inner, outer string) bool {
	return inner == outer || strings.HasPrefix(inner, strings.TrimRight(outer, "/")+"/")
}

// SettingsOf is the project's records settings. A change record is never written among the decision records, which
// only people change.
func SettingsOf(cfg *config.Config) Settings {
	dir, usable := folder(cfg.Records.Dir, DefaultDir)
	adrDir, _ := folder(cfg.ADR.Dir, defaultADRDir)
	s := Settings{Enabled: cfg.Records.Enabled, Dir: dir}
	switch {
	case s.Enabled && !usable:
		shown := cfg.Records.Dir
		if len(shown) > 80 {
			shown = shown[:80]
		}
		s.Problem = fmt.Sprintf("records.dir in .factory/config.json (%q) is not a folder inside the repository, such as %s. Fix it, or set "+
			"records.enabled to false; nothing is merged until then.", shown, DefaultDir)
	case s.Enabled && (within(dir, adrDir) || within(adrDir, dir)):
		s.Problem = fmt.Sprintf("records.dir (%s) and the ADR folder (%s) overlap. A change record is never written among architecture "+
			"decisions, which only people change. Choose another records.dir; nothing is merged until then.", dir, adrDir)
	}
	return s
}

// PathFor is <dir>/<ticket>.md, or <ticket>-2.md and so on when that file is already there for an earlier life of the
// ticket. A path this station recorded for the ticket before (a landing that was sent back) is used again.
func PathFor(dir, ticket string, taken func(string) bool, earlier string) (string, error) {
	if !ticketIDRE.MatchString(ticket) {
		return "", fmt.Errorf("'%s' is not a usable ticket ID", ticket)
	}
	if rest, ok := strings.CutPrefix(earlier, dir+"/"); ok && strings.HasSuffix(earlier, ".md") && !strings.Contains(rest, "/") {
		return earlier, nil
	}
	path := dir + "/" + ticket + ".md"
	for n := 2; taken(path); n++ {
		path = fmt.Sprintf("%s/%s-%d.md", dir, ticket, n)
	}
	return path, nil
}

// Entry is cell.json's "change_record": where the record is and the commit that added it.
type Entry struct {
	Version int     `json:"version,omitzero"`
	Path    string  `json:"path"`
	SHA256  string  `json:"sha256"`
	Parent  string  `json:"parent"`
	At      string  `json:"at,omitzero"`
	Commit  *string `json:"commit"` // null when the same text was already on the branch
}

// Holds is the one rule for the record commit: head is the station's record commit on top of one of bases (the
// approved commit, or the brought-up-to-date one), a commit whose only parent is that base and which adds or changes
// exactly the record file. Checked in Git each time; the entry only says where to look.
func Holds(ctx context.Context, work string, e *Entry, head string, bases ...string) bool {
	if e == nil || !IsCommit(head) || e.Commit == nil || *e.Commit != head {
		return false
	}
	known := false
	for _, b := range bases {
		known = known || (b != "" && b == e.Parent)
	}
	if !known || !PathRE.MatchString(e.Path) {
		return false
	}
	repo := gitx.At(work)
	parents, err := repo.Out(ctx, "rev-list", "--parents", "-n", "1", head)
	if err != nil || strings.Join(strings.Fields(parents), " ") != head+" "+e.Parent {
		return false
	}
	changed, err := repo.Lines(ctx, "-c", "core.quotePath=false", "diff-tree", "--no-commit-id", "--no-renames", "--name-status", "-r", e.Parent, head)
	return err == nil && len(changed) == 1 && (changed[0] == "A\t"+e.Path || changed[0] == "M\t"+e.Path)
}
