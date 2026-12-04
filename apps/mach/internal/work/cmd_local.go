package work

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/gitx"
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
	used, reserved := scanIDs(registries(project))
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
	named := ""
	if cfg != nil {
		named = strings.TrimSpace(restString(cfg.Merge.Rest, "into"))
	}
	var branches []string
	if named != "" {
		branches = []string{named}
	} else if head, _ := repo.Out(c, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); head != "" {
		_, b, _ := strings.Cut(head, "/")
		branches = []string{b}
	} else {
		branches = []string{"main", "master"}
	}
	ref := ""
	for _, b := range branches {
		if repo.Has(c, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+b) {
			ref = "refs/remotes/origin/" + b
			break
		}
	}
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
		failure := "the ticket station could not read it"
		var ids []string
		if s.n.SliceIDsOnTracker != nil {
			ids, failure = s.n.SliceIDsOnTracker(c, project)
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
			cfg, err := loadConfig(c.Project)
			if err != nil {
				return nil, err
			}
			provider := c.Env("ISSUE_PROVIDER")
			if provider == "" {
				provider = cfg.Tickets.Provider
			}
			if provider == "" {
				provider = "local"
			}
			if provider != "local" && s.n.FileTicket != nil {
				filed, ok, err := s.n.FileTicket(c, c.Project, provider, f.str("title"), f.str("body"), f.list("label"))
				if err != nil {
					return nil, refusal.New("ticket-not-filed", "The ticket could not be filed: "+err.Error())
				}
				if ok {
					out := map[string]any{}
					for k, v := range filed {
						if v != "" {
							out[k] = v
						}
					}
					return answer(out), nil
				}
			}
			return newLocalTicket(c, cfg.Tickets.LocalPrefix, f.str("title"), f.str("body"), f.list("label"))
		}}
}

// newLocalTicket makes .factory/tickets/<PREFIX>-NNN.md, never reusing a number: open and closed tickets, tickets'
// folders, inbox records, finished tickets in the run log, and ticket branches here or on a remote all count.
func newLocalTicket(c *cli.Call, prefix, title, body string, labels []string) (any, error) {
	if prefix == "" {
		prefix = "LOCAL"
	}
	factory := store.In(c.Project).Factory()
	folder := filepath.Join(factory, "tickets")
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-(\d+)$`)
	var names []string
	for _, glob := range []string{filepath.Join(folder, prefix+"-*.md"), filepath.Join(factory, "inbox", prefix+"-*.json"), filepath.Join(factory, "worktrees", prefix+"-*")} {
		found, _ := filepath.Glob(glob)
		for _, p := range found {
			base := filepath.Base(p)
			names = append(names, strings.TrimSuffix(strings.TrimSuffix(base, ".md"), ".json"))
		}
	}
	if file, err := os.Open(filepath.Join(factory, "archive", "runs.jsonl")); err == nil {
		scan := bufio.NewScanner(file)
		scan.Buffer(nil, 16<<20)
		for scan.Scan() {
			var run struct {
				TicketID any `json:"ticket_id"`
			}
			if json.Unmarshal(scan.Bytes(), &run) == nil && run.TicketID != nil {
				names = append(names, fmt.Sprint(run.TicketID))
			}
		}
		file.Close()
	}
	refs, _ := gitx.At(c.Project).Lines(c, "for-each-ref", "--format=%(refname)", "refs/heads/feature", "refs/remotes")
	for _, r := range refs {
		if i := strings.LastIndex(r, "/feature/"); i >= 0 {
			names = append(names, r[i+len("/feature/"):])
		}
	}
	highest := 0
	for _, n := range names {
		if m := pattern.FindStringSubmatch(n); m != nil {
			v, _ := strconv.Atoi(m[1])
			highest = max(highest, v)
		}
	}
	id := fmt.Sprintf("%s-%03d", prefix, highest+1)
	title = words(title)
	var quoted []string
	for _, l := range labels {
		q, _ := json.Marshal(l)
		quoted = append(quoted, string(q))
	}
	titleJSON, _ := json.Marshal(title)
	now := store.Stamp(c.Now())
	body = strings.TrimSpace(body)
	if body != "" {
		body += "\n\n"
	}
	text := fmt.Sprintf("---\nid: %s\ntitle: %s\nstate: open\nlabels: [%s]\ncreated: %s\n---\n\n# %s\n\n%s## Activity Log\n\n- %s Created.\n",
		id, titleJSON, strings.Join(quoted, ", "), now, title, body, now)
	path := filepath.Join(folder, id+".md")
	if err := store.WriteFile(path, []byte(text), 0o644); err != nil {
		return nil, err
	}
	return answer(map[string]any{"ticket_id": id, "path": path}, "Made "+id+": "+path), nil
}

func (s *station) ticketNote() verb {
	return verb{name: "ticket-note", args: "<ticket>", summary: "change a local Markdown ticket's state, labels or activity log",
		flags: flagSet("state", "the new state", "label*", "a label to add (repeatable)", "remove-label*", "a label to remove (repeatable)", "comment", "a line for the activity log"),
		run: func(c *cli.Call) (any, error) {
			if err := CheckID(c.Arg(0)); err != nil {
				return nil, err
			}
			f := fl(c)
			path := filepath.Join(store.In(c.Project).Factory(), "tickets", c.Arg(0)+".md")
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil, refusal.Newf("ticket-missing", "%s does not exist. This command only updates local Markdown tickets; use the ticket skill for other trackers.", path)
			}
			text := string(raw)
			m := regexp.MustCompile(`(?s)^---\n(.*?)\n---\n`).FindStringSubmatchIndex(text)
			if m == nil {
				return nil, refusal.Newf("ticket-unreadable", "%s has no YAML front matter.", path)
			}
			front, rest := strings.Split(text[m[2]:m[3]], "\n"), text[m[1]:]
			var changes []string
			if state := f.str("state"); state != "" {
				set := false
				for i, line := range front {
					if strings.HasPrefix(line, "state:") {
						front[i], set = "state: "+state, true
					}
				}
				if !set {
					front = append(front, "state: "+state)
				}
				changes = append(changes, "State set to "+state+".")
			}
			labelsAt := func() (int, []string) {
				for i, line := range front {
					if strings.HasPrefix(line, "labels:") {
						_, value, _ := strings.Cut(line, ":")
						return i, labelWords(value)
					}
				}
				return -1, nil
			}
			labelLine := func(labels []string) string {
				var q []string
				for _, l := range labels {
					b, _ := json.Marshal(l)
					q = append(q, string(b))
				}
				return "labels: [" + strings.Join(q, ", ") + "]"
			}
			for _, label := range f.list("label") {
				i, labels := labelsAt()
				if contains(labels, label) {
					continue
				}
				labels = append(labels, label)
				if i < 0 {
					front = append(front, labelLine(labels))
				} else {
					front[i] = labelLine(labels)
				}
				changes = append(changes, "Label added: "+label+".")
			}
			for _, label := range f.list("remove-label") {
				i, labels := labelsAt()
				if i < 0 || !contains(labels, label) {
					continue
				}
				var kept []string
				removed := false
				for _, l := range labels {
					if l == label && !removed {
						removed = true
						continue
					}
					kept = append(kept, l)
				}
				front[i] = labelLine(kept)
				changes = append(changes, "Label removed: "+label+".")
			}
			if comment := strings.TrimSpace(f.str("comment")); comment != "" {
				changes = append(changes, comment)
			}
			if len(changes) == 0 {
				return nil, refusal.New("nothing-to-record", "Nothing to record.").Then("Pass --state, --label, --remove-label or --comment.")
			}
			if !strings.Contains(rest, "## Activity Log") {
				rest = strings.TrimRight(rest, "\n") + "\n\n## Activity Log\n"
			}
			var entry []string
			for i, line := range strings.Split(strings.Join(changes, " "), "\n") {
				if i == 0 {
					entry = append(entry, "- "+store.Stamp(c.Now())+" "+line)
				} else {
					entry = append(entry, "  "+line)
				}
			}
			rest = strings.TrimRight(rest, "\n") + "\n" + strings.Join(entry, "\n") + "\n"
			if err := store.WriteFile(path, []byte("---\n"+strings.Join(front, "\n")+"\n---\n"+rest), 0o644); err != nil {
				return nil, err
			}
			return answer(map[string]any{"ticket_id": c.Arg(0), "path": path}, "Updated "+path), nil
		}}
}
