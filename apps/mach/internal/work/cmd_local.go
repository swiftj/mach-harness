package work

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Slice numbers, and an engineer's own local tickets.

var (
	pointerLineRE  = regexp.MustCompile(`^\s*[-*+]\s+(.*?)\s*\(Deferred to (SLICE-\d{3,})\)\.?\s*$`)
	productSliceRE = regexp.MustCompile(`^SLICE-(\d{3,})\.json$`)
	importRecordRE = regexp.MustCompile(`^[0-9a-f]{16}\.json$`)
)

// Reserved is a slice number a 'Deferred to' pointer reserves.
type Reserved struct {
	Feature    string `json:"feature"`
	ReservedBy string `json:"reserved_by"`
}

func scanIDs(folders []string) (map[int]string, map[int][]Reserved) {
	used, reserved := map[int]string{}, map[int][]Reserved{}
	seen := map[string]bool{}
	for _, folder := range folders {
		names, _ := filepath.Glob(filepath.Join(folder, "SLICE-*.md"))
		sort.Strings(names)
		for _, path := range names {
			name := filepath.Base(path)
			m := specFileRE.FindStringSubmatch(name)
			if m == nil || seen[name] {
				continue
			}
			seen[name] = true
			n, _ := strconv.Atoi(m[1])
			if was, ok := used[n]; ok && !contains(strings.Split(was, " and "), name) {
				used[n] = was + " and " + name // two specs under one number: both named, the number counted once
			} else if !ok {
				used[n] = name
			}
			text, err := readText(path)
			if err != nil {
				continue
			}
			for _, line := range strings.Split(text, "\n") {
				if p := pointerLineRE.FindStringSubmatch(strings.TrimRight(line, "\r")); p != nil {
					number, _ := strconv.Atoi(sliceNumberRE.FindStringSubmatch(p[2])[1])
					entry := Reserved{Feature: strings.TrimSpace(p[1]), ReservedBy: name}
					if !contains(reserved[number], entry) {
						reserved[number] = append(reserved[number], entry)
					}
				}
			}
		}
	}
	return used, reserved
}

// SliceIDs is every slice number taken in this project and every number reserved for a deferred feature: the one
// allocator for the whole factory (specs in the project's own folder, in every ticket and in the Product Studio draft
// workspace, product work orders, and the numbers a project being brought in holds).
func SliceIDs(project string) (map[int]string, map[int][]Reserved) {
	used, reserved := scanIDs(Registries(project))
	for _, folder := range []string{filepath.Join(project, "product", "slices"), filepath.Join(project, ".factory", "studio", "draft", "product", "slices")} {
		names, _ := filepath.Glob(filepath.Join(folder, "SLICE-*.json"))
		sort.Strings(names)
		for _, path := range names {
			if m := productSliceRE.FindStringSubmatch(filepath.Base(path)); m != nil {
				n, _ := strconv.Atoi(m[1])
				if _, ok := used[n]; !ok {
					used[n] = filepath.Base(path)
				}
			}
		}
	}
	for n, where := range heldByImports(project) {
		if _, ok := used[n]; !ok {
			used[n] = where
		}
	}
	return used, reserved
}

// heldByImports is the slice numbers a project being brought in holds while its import is unfinished.
func heldByImports(project string) map[int]string {
	held := map[int]string{}
	folder := filepath.Join(project, ".factory", "studio", "imports")
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
		return held
	}
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if !importRecordRE.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		var record struct {
			FinishedAt any            `json:"finished_at"`
			SetAsideAt any            `json:"set_aside_at"`
			Map        map[string]any `json:"map"`
		}
		if store.Read(filepath.Join(folder, e.Name()), &record) != nil || truthyAny(record.FinishedAt) || truthyAny(record.SetAsideAt) || record.Map == nil {
			continue
		}
		for _, v := range record.Map {
			if s, ok := v.(string); ok && sliceIDRE.MatchString(s) {
				n, _ := strconv.Atoi(s[len("SLICE-"):])
				if _, ok := held[n]; !ok {
					held[n] = ".factory/studio/imports/" + e.Name() + " (a project being brought in holds it)"
				}
			}
		}
	}
	return held
}

func truthyAny(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case bool:
		return x
	case float64:
		return x != 0
	}
	return true
}

// sharedSliceIDs is slice numbers taken where this computer's folders cannot see them: the specs on origin's main
// branch as last fetched (nothing is fetched), and with GitHub as the tracker, every slice issue's ID.
func (s *station) sharedSliceIDs(c *cli.Call, project string) (map[int]string, []string) {
	used := map[int]string{}
	var notes []string
	repo := gitx.At(project)
	cfg, _ := loadConfig(project)
	ref := SharedMainRef(c, project)
	if ref != "" {
		lines, _ := repo.Lines(c, "ls-tree", "--name-only", ref, "--", "specs/slices/")
		for _, path := range lines {
			if m := specFileRE.FindStringSubmatch(filepath.Base(path)); m != nil {
				n, _ := strconv.Atoi(m[1])
				if _, ok := used[n]; !ok {
					used[n] = strings.TrimPrefix(ref, "refs/remotes/") + ":" + path
				}
			}
		}
	}
	provider := c.Env("ISSUE_PROVIDER")
	if provider == "" && cfg != nil {
		provider = cfg.Tickets.Provider
	}
	if provider == "github" {
		failure := "the ticket station is not joined"
		var ids []string
		if s.n.Tracker != nil {
			if tracker, err := s.n.Tracker(c, "github"); err == nil {
				found := tracker.SliceIDs()
				ids, failure = found.SliceIDs, ""
				if found.Failure != nil {
					failure = found.Failure.KindOf()
				}
			} else {
				failure = err.Error()
			}
		}
		if failure == "" {
			for _, id := range ids {
				if m := sliceNumberRE.FindStringSubmatch(id); m != nil {
					n, _ := strconv.Atoi(m[1])
					if _, ok := used[n]; !ok {
						used[n] = fmt.Sprintf("a slice issue on GitHub (%s)", id)
					}
				}
			}
		} else {
			notes = append(notes, fmt.Sprintf("GitHub could not be read (%s), so slice IDs held only by issues on GitHub were not counted. Check the slice issues "+
				"before taking this number, or try again when GitHub can be reached.", failure))
		}
	}
	return used, notes
}

// SharedMainRef is origin's main branch as this checkout last fetched it (refs/remotes/origin/<main>), "" when there is
// none: merge.into when the settings name it, else origin's HEAD, else main or master. 0.38.1: cell.py shared_main_ref.
func SharedMainRef(ctx context.Context, project string) string {
	repo := gitx.At(project)
	cfg, _ := loadConfig(project)
	named := ""
	if cfg != nil {
		named = strings.TrimSpace(cfg.Merge.Into)
	}
	var branches []string
	if named != "" {
		branches = []string{named}
	} else if head, _ := repo.Out(ctx, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); head != "" {
		_, b, _ := strings.Cut(head, "/")
		branches = []string{b}
	} else {
		branches = []string{"main", "master"}
	}
	for _, b := range branches {
		if repo.Has(ctx, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+b) {
			return "refs/remotes/origin/" + b
		}
	}
	return ""
}

// SharedSliceIDs is 0.38.1 cell.py shared_slice_ids for another station (the merge station renumbering a person's
// slice): slice numbers taken where this computer's folders cannot see them, each with where, and notes on what could
// not be read. tracker opens the project's issue tracker (issues.Station.OpenCall); nil counts no GitHub issues.
func SharedSliceIDs(c *cli.Call, tracker func(c *cli.Call, provider string) (*issues.Tracker, error)) (map[int]string, []string) {
	return (&station{n: Needs{Tracker: tracker}}).sharedSliceIDs(c, c.Project)
}

func (s *station) nextID() verb {
	return verb{name: "next-id", summary: "list the next free slice IDs and the IDs earlier specs reserved",
		flags: flagSet("count#", "how many IDs to list (default 6)"),
		run: func(c *cli.Call) (any, error) {
			count := fl(c).int("count")
			if count <= 0 {
				count = 6
			}
			used, reserved := SliceIDs(c.Project)
			shared, notes := s.sharedSliceIDs(c, c.Project)
			for n, where := range shared {
				if _, ok := used[n]; !ok {
					used[n] = where
				}
			}
			highest := 0
			for n := range used {
				highest = max(highest, n)
			}
			for n := range reserved {
				highest = max(highest, n)
			}
			next := []string{}
			for i := 1; i <= count; i++ {
				next = append(next, fmt.Sprintf("SLICE-%03d", highest+i))
			}
			var reservedNumbers, usedNumbers []int
			for n := range reserved {
				reservedNumbers = append(reservedNumbers, n)
			}
			for n := range used {
				usedNumbers = append(usedNumbers, n)
			}
			sort.Ints(reservedNumbers)
			sort.Ints(usedNumbers)
			without := []map[string]any{}
			for _, n := range reservedNumbers {
				if _, ok := used[n]; ok {
					continue
				}
				for _, r := range reserved[n] {
					without = append(without, map[string]any{"id": fmt.Sprintf("SLICE-%03d", n), "feature": r.Feature, "reserved_by": r.ReservedBy})
				}
			}
			existing := []map[string]any{}
			for _, n := range usedNumbers {
				existing = append(existing, map[string]any{"id": fmt.Sprintf("SLICE-%03d", n), "file": used[n]})
			}
			out := map[string]any{"next": next, "reserved_without_spec": without, "existing": existing}
			if len(notes) > 0 {
				out["not_counted"] = notes
			}
			return answer(out, "Next free: "+strings.Join(next, ", ")), nil
		}}
}

func (s *station) ticketNew() verb {
	return verb{name: "ticket-new", summary: "make a ticket where tickets.provider says (a local Markdown ticket in .factory/tickets/ by default)",
		flags: flagSet("title", "the ticket's title", "body", "what it is about", "label*", "a label (repeatable)"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "title"); err != nil {
				return nil, err
			}
			f := fl(c)
			if s.n.Tracker == nil {
				return nil, NotJoinedIn("the ticket station")
			}
			tracker, err := s.n.Tracker(c, "") // ISSUE_PROVIDER, else tickets.provider, else local
			if err != nil {
				return nil, err
			}
			// A ticket the tracker cannot take is kept on this computer, and the answer says so (its note).
			made, err := tracker.Create(f.str("title"), f.str("body"), f.list("label"), "")
			if err != nil {
				if _, ok := refusal.As(err); ok {
					return nil, err
				}
				return nil, refusal.New("ticket-not-filed", "The ticket could not be filed: "+err.Error())
			}
			out := map[string]any{"ticket_id": made.TicketID, "provider": made.Provider}
			for key, value := range map[string]string{"path": made.Path, "url": made.URL, "note": made.Note} {
				if value != "" {
					out[key] = value
				}
			}
			say := "Made " + made.TicketID
			if made.Path != "" {
				say += ": " + made.Path
			}
			if made.Note != "" {
				say = made.Note
			}
			return answer(out, say), nil
		}}
}

func (s *station) ticketNote() verb {
	return verb{name: "ticket-note", args: "<ticket>", summary: "change a local Markdown ticket's state, labels or activity log",
		flags: flagSet("state", "the new state", "label*", "a label to add (repeatable)", "remove-label*", "a label to remove (repeatable)", "comment", "a line for the activity log"),
		run: func(c *cli.Call) (any, error) {
			if err := CheckID(c.Arg(0)); err != nil {
				return nil, err
			}
			f := fl(c)
			path := issues.LocalPath(c.Project, c.Arg(0))
			if !isFile(path) {
				return nil, refusal.Newf("ticket-missing", "%s does not exist. This command only updates local Markdown tickets; use the ticket skill for other trackers.", path)
			}
			change := issues.Change{State: f.str("state"), Add: f.list("label"), Remove: f.list("remove-label"), Comment: strings.TrimSpace(f.str("comment"))}
			if change.State == "" && len(change.Add) == 0 && len(change.Remove) == 0 && change.Comment == "" {
				return nil, refusal.New("nothing-to-record", "Nothing to record.").Then("Pass --state, --label, --remove-label or --comment.")
			}
			if s.n.Tracker == nil {
				return nil, NotJoinedIn("the ticket station")
			}
			tracker, err := s.n.Tracker(c, "local")
			if err != nil {
				return nil, err
			}
			updated, err := tracker.Update(c.Arg(0), change)
			if err != nil {
				return nil, err
			}
			return answer(map[string]any{"ticket_id": c.Arg(0), "path": path, "changes": updated.Changes}, "Updated "+path), nil
		}}
}
