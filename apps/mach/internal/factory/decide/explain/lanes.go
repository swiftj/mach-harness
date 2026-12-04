package explain

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/factory/decide/loose"
)

// A build in lanes (M22), in plain words: what the build station recorded, and nothing inferred. A number not
// recorded is said to be so.

var laneRE = regexp.MustCompile(`^L\d{1,3}$`)

// builderOverrides are the builder's own overrides: one made in a lane is an override like any other, said with the
// rest. A deviation of any other type recorded in a lane, or by the build station, is said here in its recorded words.
var builderOverrides = []string{"no-baseline", "test-amended", "files-outside-plan", "not-a-secret", "test-written-early",
	"test-passed-first-run", "red-not-attributed", "impl-already-done"}

// Lane is how far one lane has got.
type Lane struct {
	Lane       string   `json:"lane"`
	Tasks      []string `json:"tasks"`
	Status     *string  `json:"status"`
	Done       *int     `json:"done"`
	Of         *int     `json:"of"`
	LastStepAt *string  `json:"last_step_at"`
}

// SetAside is a lane set aside at the join.
type SetAside struct {
	Lane   string   `json:"lane"`
	Tasks  []string `json:"tasks"`
	Done   *int     `json:"done"`
	Text   string   `json:"text"`
	Detail *string  `json:"detail"`
}

// Interaction is lanes that passed alone and failed together, and the task added to make them pass.
type Interaction struct {
	Task    string   `json:"task"`
	Status  *string  `json:"status"`
	Failing []string `json:"failing"`
	Lanes   []string `json:"lanes"`
	Text    string   `json:"text"`
	Detail  *string  `json:"detail"`
}

// Recorded is another deviation the station or a lane recorded.
type Recorded struct {
	Task   *string `json:"task"`
	Lane   *string `json:"lane"`
	Type   *string `json:"type"`
	Detail *string `json:"detail"`
	Text   string  `json:"text"`
}

// Lanes is a build in lanes.
type Lanes struct {
	State             *string      `json:"state"`
	Count             int          `json:"count"`
	Lanes             []Lane       `json:"lanes"`
	SourceFile        string       `json:"source_file"`
	Waiting           string       `json:"waiting,omitzero"`
	JoinedAt          *string      `json:"joined_at,omitzero"`
	JoinedSuitePassed *bool        `json:"joined_suite_passed,omitzero"`
	SetAside          []SetAside   `json:"set_aside,omitzero"`
	Interaction       *Interaction `json:"interaction,omitzero"`
	Recorded          []Recorded   `json:"recorded,omitzero"`
	Summary           string       `json:"summary"`
}

func ids(values []string) []string {
	out := []string{}
	for _, v := range first(values, 50) {
		out = append(out, Clean(v, 20))
	}
	return out
}

func setAsideWords(because loose.Obj) string {
	other, file, why := Clean(loose.Text(because.Raw("other")), 10), Clean(loose.Text(because.Raw("file")), 200), because.S("why")
	switch why {
	case "same-file":
		return fmt.Sprintf("it and lane %s both changed %s", other, file)
	case "frozen-test":
		return fmt.Sprintf("one of it and lane %s changed %s, a test file the other holds", other, file)
	case "case-clash":
		return fmt.Sprintf("its file %s and a file of lane %s differ only by letter case", file, other)
	case "file-folder":
		return fmt.Sprintf("%s is a file in one of it and lane %s and a folder in the other", file, other)
	case "branch-moved":
		return fmt.Sprintf("a commit made on the ticket's branch while the lanes were open also changed %s", file)
	case "did-not-apply":
		return fmt.Sprintf("its commit %s did not apply on the landed work", Clean(loose.Text(because.Raw("commit")), 10))
	case "unrecorded-commits":
		return "its branch held commits no task recorded"
	case "lane-history":
		return "its recorded commits were not one chain from the fork point"
	}
	return fmt.Sprintf("%s: %s, with lane %s", Clean(why, 40), file, other)
}

// LanesOf is what the build station recorded of a build in lanes, or nil for a build without lanes, so a ticket built
// one task at a time is explained exactly as before. Reads build.json, each lanes/<L>/lane.json and build-report.json.
func LanesOf(ticketDir string) *Lanes {
	build := loose.Read(filepath.Join(ticketDir, "build.json"))
	report := loose.Read(filepath.Join(ticketDir, "build-report.json"))
	record := build.Obj("lanes")
	if !build.IsObj("lanes") && report.IsObj("lanes") {
		record = report.Obj("lanes")
	}
	if !record.IsList("lanes") {
		return nil
	}
	var state *string
	if s := record.S("state"); slices.Contains([]string{"planned", "open", "joined", "sequential"}, s) {
		state = &s
	}
	open := state != nil && *state == "open"
	tasks := map[string]loose.Obj{}
	for _, task := range build.Objs("tasks") {
		if id, ok := task.Str("id"); ok {
			tasks[id] = task
		}
	}
	deviations := build.Objs("deviations")
	if !build.IsList("deviations") {
		deviations = report.Objs("deviations")
	}
	f := &Lanes{State: state, Lanes: []Lane{}, SourceFile: "build.json"}
	for _, entry := range record.Objs("lanes") {
		name, ok := entry.Str("lane")
		if !ok || !laneRE.MatchString(name) {
			continue
		}
		item := Lane{Lane: name, Tasks: ids(entry.Strs("tasks")), Status: optStr(entry, "status", 20)}
		own := loose.Obj{}
		if open {
			own = loose.Read(filepath.Join(ticketDir, "lanes", name, "lane.json"))
		}
		if own.IsList("tasks") {
			if s := optStr(own, "status", 20); s != nil && *s != "" {
				item.Status = s
			}
			all := own.Objs("tasks")
			done := 0
			for _, t := range all {
				if t.S("status") == "done" {
					done++
				}
			}
			item.Of, item.Done = Ptr(len(own.List("tasks"))), &done
			item.LastStepAt = optStr(own, "last_step_at", 40)
		} else if open {
			item.Of = Ptr(len(item.Tasks))
		}
		f.Lanes = append(f.Lanes, item)
	}
	f.Count = len(f.Lanes)
	if open && record.IsObj("waiting") {
		f.Waiting = Clean(loose.Text(record.Obj("waiting").Raw("why")), Limit) // the build station's sentence on lanes waiting for a place
	}
	if state != nil && *state == "joined" {
		join := record.Obj("join")
		f.JoinedAt = optStr(join, "tip", 64)
		if b, ok := join.Obj("suite").Bool("passed"); ok && join.IsObj("suite") {
			f.JoinedSuitePassed = &b
		}
	}
	for _, item := range deviations {
		kind := item.S("type")
		switch {
		case kind == "lane-set-aside":
			name := Clean(item.S("lane"), 10)
			var held []string
			for _, l := range f.Lanes {
				if l.Lane == item.S("lane") {
					held = l.Tasks
				}
			}
			done := 0
			for _, id := range held {
				if tasks[id].S("status") == "done" {
					done++
				}
			}
			var because []string
			for _, b := range first(item.Objs("because"), 10) {
				because = append(because, setAsideWords(b))
			}
			text := "Lane " + name + " was set aside at the join: " + orWords(strings.Join(because, "; "), "why was not recorded") + ". Its commits were not landed"
			if kept := item.S("kept_as"); kept != "" {
				text += "; they are kept under " + Clean(kept, 120)
			}
			text += "; its tasks (" + orWords(strings.Join(held, ", "), "not recorded") + ") are built again on the ticket's branch, one at a time"
			if len(tasks) > 0 && len(held) > 0 {
				text += fmt.Sprintf(": %d of %d done.", done, len(held))
			} else {
				text += "."
			}
			s := SetAside{Lane: name, Tasks: held, Text: text, Detail: optStr(item, "detail", Limit)}
			if s.Tasks == nil {
				s.Tasks = []string{}
			}
			if len(tasks) > 0 {
				s.Done = &done
			}
			f.SetAside = append(f.SetAside, s)
		case kind == "lanes-interaction":
			fix := orWords(Clean(item.S("task"), 20), "J-T01")
			status := optStr(tasks[item.S("task")], "status", 20)
			var failing []string
			for _, name := range first(item.Strs("failing"), 10) {
				failing = append(failing, Clean(name, 200))
			}
			involved := ids(item.Strs("lanes"))
			text := "The lanes' work landed, but the whole suite failed on the joined result"
			if item.True("lanes_passed_alone") {
				text = "Every landed lane's own suite was passing at its end, but the whole suite failed on the joined result"
			}
			if len(failing) > 0 {
				text += " (" + strings.Join(failing, ", ") + ")"
			}
			if len(involved) > 0 {
				text += "; lanes involved: " + strings.Join(involved, ", ")
			}
			text += ". " + fix + " was added to make them pass together; "
			switch {
			case status != nil && *status == "done":
				text += "it is done."
			case status != nil && *status != "":
				text += "it is still to do."
			default:
				text += "its state is not recorded."
			}
			if failing == nil {
				failing = []string{}
			}
			f.Interaction = &Interaction{Task: fix, Status: status, Failing: failing, Lanes: involved, Text: text, Detail: optStr(item, "detail", Limit)}
		case item.S("by") == "build station" || (item.S("lane") != "" && !slices.Contains(builderOverrides, kind)):
			who := "Lane " + Clean(item.S("lane"), 10)
			if item.S("by") == "build station" {
				who = "The build station"
			}
			text := who + " recorded " + orWords(Clean(kind, 60), "a deviation")
			if task := item.S("task"); task != "" {
				text += " for " + Clean(task, 20)
			}
			text += ": " + orWords(Clean(item.S("detail"), Limit), "(no words recorded)")
			f.Recorded = append(f.Recorded, Recorded{Task: optStr(item, "task", 20), Lane: optStr(item, "lane", 10), Type: optStr(item, "type", 60),
				Detail: optStr(item, "detail", Limit), Text: text})
		}
	}
	f.Summary = lanesSummary(f, record)
	return f
}

func lanesSummary(f *Lanes, record loose.Obj) string {
	state := Val(f.State)
	switch state {
	case "open":
		var each []string
		for _, l := range f.Lanes {
			done := "not recorded"
			if l.Done != nil {
				done = fmt.Sprint(*l.Done)
			}
			of := "None"
			if l.Of != nil {
				of = fmt.Sprint(*l.Of)
			}
			s := fmt.Sprintf("%s %s of %s done", l.Lane, done, of)
			if Val(l.Status) == "done" {
				s += " (finished)"
			}
			each = append(each, s)
		}
		return fmt.Sprintf("The build is at its lanes: %d lanes, built at the same time (%s). When every lane is done the line joins them.", f.Count, strings.Join(each, ", "))
	case "planned":
		var each []string
		for _, l := range f.Lanes {
			each = append(each, l.Lane+": "+strings.Join(l.Tasks, ", "))
		}
		return fmt.Sprintf("The build is planned in %d lanes (%s). The line opens them once the tasks before the lanes are done.", f.Count, strings.Join(each, "; "))
	case "sequential":
		return "Lanes were planned for this build but did not run: " + orWords(Clean(loose.Text(record.Raw("why")), Limit), "why was not recorded")
	case "joined":
		s := fmt.Sprintf("The build ran in %d lanes, joined at commit %s", f.Count, orWords(Val(f.JoinedAt), "(not recorded)"))
		if n := len(f.SetAside); n > 0 {
			s += fmt.Sprintf("; %d %s set aside", n, Plural(n, "lane", "lanes"))
		}
		switch {
		case f.JoinedSuitePassed != nil && *f.JoinedSuitePassed:
			return s + "; the whole suite passed on the joined result."
		case f.JoinedSuitePassed != nil:
			return s + "; the whole suite failed on the joined result."
		}
		return s + "; whether the whole suite passed on the joined result is not recorded."
	}
	return fmt.Sprintf("The build has %d lanes; their state is not recorded.", f.Count)
}

// LanesLine is the one sentence about a ticket's lanes for its digest, or "" for a build without lanes.
func LanesLine(ticketDir string) string {
	if f := LanesOf(ticketDir); f != nil {
		return f.Summary
	}
	return ""
}
