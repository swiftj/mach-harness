package lanes

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/station/build/plan"
	"mach/internal/store"
)

// Measure reads past builds: a ticket's plan.md and build-report.json from its live folder
// (.factory/worktrees/<ticket>/) or from cleanup's archive (.factory/archive/<ticket>.tar.gz, read in memory, never
// extracted). It reads only.

const (
	maxMemberBytes = 20 * 1024 * 1024
	maxMembers     = 100000
)

var (
	ticketRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	driveRE  = regexp.MustCompile(`^[A-Za-z]:`)
)

// NotKept is why a finished ticket whose archive cleanup did not keep (cleanup.archive) cannot be measured.
const NotKept = "finished, and its archive was not kept after cleanup (cleanup.archive), so its plan and build report cannot be read"

// Unreadable is a ticket folder or archive that cannot be read safely: reported for that ticket, never fatal to the
// others.
type Unreadable struct{ Why string }

func (e *Unreadable) Error() string { return e.Why }

func unreadable(format string, args ...any) error { return &Unreadable{fmt.Sprintf(format, args...)} }

// Files are what measure reads of one past build.
type Files struct {
	Ticket string
	Plan   *string // plan.md, nil when it is not there
	Report *string // build-report.json, nil when it is not there
}

// ReadArchive reads plan.md and build-report.json from a cleanup archive, in memory; nothing is written to disk. The
// whole archive is refused when any member's name is absolute or steps out of its folder, or any member is a link, a
// device or anything but a file or a folder: an archive cleanup wrote never holds one.
func ReadArchive(path string) (Files, error) {
	var found Files
	f, err := os.Open(path)
	if err != nil {
		return found, unreadable("The archive cannot be read: %v", err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return found, unreadable("The archive cannot be read: %v", err)
	}
	tr := tar.NewReader(zr)
	type member struct {
		name   string
		isFile bool
		data   []byte
	}
	var members []member
	for count := 1; ; count++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return found, unreadable("The archive cannot be read: %v", err)
		}
		if count > maxMembers {
			return found, unreadable("The archive holds too many members to be a ticket's archive.")
		}
		name := h.Name
		parts := strings.Split(strings.ReplaceAll(name, `\`, "/"), "/")
		if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || driveRE.MatchString(name) || slices.Contains(parts, "..") {
			return found, unreadable("The archive holds %q, which points outside its folder; it was not read.", name)
		}
		isFile := h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA
		if !isFile && h.Typeflag != tar.TypeDir {
			return found, unreadable("The archive holds %q, which is a link or a special file; it was not read.", name)
		}
		m := member{name: strings.TrimSuffix(name, "/"), isFile: isFile}
		if isFile && (strings.HasSuffix(name, "/plan.md") || strings.HasSuffix(name, "/build-report.json")) {
			if h.Size > maxMemberBytes {
				return found, unreadable("%s is larger than %d MB.", name, maxMemberBytes/(1024*1024))
			}
			if m.data, err = io.ReadAll(io.LimitReader(tr, maxMemberBytes+1)); err != nil {
				return found, unreadable("The archive cannot be read: %v", err)
			}
		}
		members = append(members, m)
	}
	tops := map[string]bool{}
	for _, m := range members {
		if m.name != "" {
			top, _, _ := strings.Cut(m.name, "/")
			tops[top] = true
		}
	}
	if len(tops) != 1 {
		return found, unreadable("The archive does not hold exactly one ticket folder.")
	}
	for top := range tops {
		found.Ticket = top
	}
	for _, m := range members {
		if !m.isFile {
			continue
		}
		text := strings.ToValidUTF8(string(m.data), "�")
		switch m.name {
		case found.Ticket + "/plan.md":
			found.Plan = &text
		case found.Ticket + "/build-report.json":
			found.Report = &text
		}
	}
	return found, nil
}

// ReadFolder reads plan.md and build-report.json from a live ticket folder. A file that is a link is not followed.
func ReadFolder(folder string) (Files, error) {
	found := Files{Ticket: filepath.Base(folder)}
	for _, wanted := range []string{"plan.md", "build-report.json"} {
		path := filepath.Join(folder, wanted)
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return found, unreadable("%s is a link; it was not followed.", path)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if info.Size() > maxMemberBytes {
			return found, unreadable("%s is larger than %d MB.", path, maxMemberBytes/(1024*1024))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return found, unreadable("%s cannot be read: %v", path, err)
		}
		text := strings.ToValidUTF8(string(data), "�")
		if wanted == "plan.md" {
			found.Plan = &text
		} else {
			found.Report = &text
		}
	}
	return found, nil
}

// archiveTicket is the ticket an archive holds: the folder its first member is in (cleanup writes every member under
// <ticket>/). "" when that cannot be read; ReadArchive says why when the archive is measured.
func archiveTicket(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return ""
	}
	h, err := tar.NewReader(zr).Next()
	if err != nil {
		return ""
	}
	top, _, _ := strings.Cut(strings.ReplaceAll(h.Name, `\`, "/"), "/")
	if !ticketRE.MatchString(top) {
		return ""
	}
	return top
}

// Source is where one ticket's past build is read from: a live folder or an archive, or why it cannot be.
type Source struct {
	Ticket  string
	Path    string // "" when there is nothing to read
	Problem string // why there is nothing to read
}

// Sources are the tickets asked for, or every ticket with a live folder or an archive, in ticket order. A live folder is
// read in preference to an archive. Archives are matched by the ticket folder inside them, not by their file name alone;
// of one ticket's archives, the newest (cleanup names repeats <ticket>-2, <ticket>-3, ...). 0.38.1: project_sources.
func Sources(project string, tickets []string) []Source {
	cells := filepath.Join(project, ".factory", "worktrees")
	archives := store.In(project).Archive()
	type held struct {
		number int
		name   string
		path   string
	}
	kept := map[string][]held{}
	var unreadablePaths []string
	entries, _ := os.ReadDir(archives)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".tar.gz") || !e.Type().IsRegular() {
			continue
		}
		path := filepath.Join(archives, name)
		ticket := archiveTicket(path)
		if ticket == "" {
			unreadablePaths = append(unreadablePaths, path)
			continue
		}
		number := 0
		if name == ticket+".tar.gz" {
			number = 1
		} else if rest, ok := strings.CutPrefix(name, ticket+"-"); ok {
			if n, err := strconv.Atoi(strings.TrimSuffix(rest, ".tar.gz")); err == nil && n >= 0 && strings.Trim(strings.TrimSuffix(rest, ".tar.gz"), "0123456789") == "" {
				number = n
			}
		}
		kept[ticket] = append(kept[ticket], held{number, name, path})
	}
	cellOf := func(ticket string) string {
		folder := filepath.Join(cells, ticket)
		info, err := os.Lstat(folder)
		if err != nil || !info.IsDir() {
			return ""
		}
		if _, err := os.Stat(filepath.Join(folder, "plan.md")); err != nil {
			return ""
		}
		return folder
	}
	archiveOf := func(ticket string) string {
		found := slices.Clone(kept[ticket])
		if len(found) == 0 {
			return ""
		}
		slices.SortFunc(found, func(a, b held) int {
			if a.number != b.number {
				return a.number - b.number
			}
			return strings.Compare(a.name, b.name)
		})
		return found[len(found)-1].path
	}
	// Finished tickets whose archive cleanup did not keep (cleanup.archive): their last run record names none.
	notKept := map[string]bool{}
	if data, err := os.ReadFile(filepath.Join(archives, "runs.jsonl")); err == nil {
		for _, line := range strings.Split(strings.ToValidUTF8(string(data), "�"), "\n") {
			var record map[string]any
			if json.Unmarshal([]byte(line), &record) != nil {
				continue
			}
			ticket, ok := record["ticket_id"].(string)
			if !ok || !ticketRE.MatchString(ticket) {
				continue
			}
			archive, named := record["archive"]
			notKept[ticket] = named && archive == nil
		}
	}

	var out []Source
	wanted := slices.Clone(tickets)
	if len(wanted) == 0 {
		names := map[string]bool{}
		for t := range kept {
			names[t] = true
		}
		for t, gone := range notKept {
			if gone {
				names[t] = true
			}
		}
		if folders, err := os.ReadDir(cells); err == nil {
			for _, e := range folders {
				if ticketRE.MatchString(e.Name()) && cellOf(e.Name()) != "" {
					names[e.Name()] = true
				}
			}
		}
		for t := range names {
			wanted = append(wanted, t)
		}
		slices.Sort(wanted)
		for _, path := range unreadablePaths {
			out = append(out, Source{Ticket: filepath.Base(path), Problem: "the archive cannot be read"})
		}
	}
	for _, ticket := range wanted {
		if !ticketRE.MatchString(ticket) {
			out = append(out, Source{Ticket: ticket, Problem: "not a ticket ID"})
			continue
		}
		s := Source{Ticket: ticket, Path: cellOf(ticket)}
		if s.Path == "" {
			s.Path = archiveOf(ticket)
		}
		switch {
		case s.Path != "":
		case notKept[ticket]:
			s.Problem = NotKept
		default:
			s.Problem = "no cell and no archive"
		}
		out = append(out, s)
	}
	return out
}

// Measured is everything measure says about one past build.
type Measured struct {
	Ticket               string    `json:"ticket"`
	Source               string    `json:"source"`
	From                 string    `json:"from"` // "cell" or "archive"
	RevisionTasksLeftOut []string  `json:"revision_tasks_left_out"`
	Plan                 Plan      `json:"plan"`
	Tasks                int       `json:"tasks"`
	Report               string    `json:"report"` // "read", "unreadable" or "none"
	Prediction           Predicted `json:"prediction"`
}

// MeasureOne measures one past build, from a live ticket folder or an archive. Revision tasks are left out: revisions
// never run in lanes. 0.38.1: lanes.py measure_one.
func MeasureOne(source string, costs Costs) (*Measured, error) {
	from := "cell"
	var files Files
	var err error
	if strings.HasSuffix(source, ".tar.gz") {
		from = "archive"
		files, err = ReadArchive(source)
	} else {
		files, err = ReadFolder(source)
	}
	if err != nil {
		return nil, err
	}
	if files.Plan == nil {
		return nil, unreadable("It has no plan.md.")
	}
	tasks, _ := plan.Parse(*files.Plan)
	var first []plan.Task
	out := &Measured{Ticket: files.Ticket, Source: source, From: from, RevisionTasksLeftOut: []string{}}
	for _, t := range tasks {
		if strings.HasPrefix(t.ID, "R") {
			out.RevisionTasksLeftOut = append(out.RevisionTasksLeftOut, t.ID)
		} else {
			first = append(first, t)
		}
	}
	out.Plan = Make(*files.Plan, first)
	out.Tasks = len(first)
	var report *Report
	problem := ""
	if files.Report == nil {
		out.Report = "none"
		problem = "There is no build report: the build has not finished, so its time is not recorded."
	} else if report = ReadReport([]byte(*files.Report)); report == nil {
		out.Report = "unreadable"
		problem = "The build report is not a JSON object, so the build's time is not recorded."
	} else {
		out.Report = "read"
	}
	out.Prediction = Predict(out.Plan, report, costs)
	if problem != "" {
		out.Prediction.NotRecorded = []string{problem}
	}
	return out, nil
}
