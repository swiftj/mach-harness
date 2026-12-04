package belt

import (
	"encoding/json/jsontext"
	"fmt"
	"path/filepath"
	"strings"

	"mach/internal/station/build"
	"mach/internal/station/build/core"
	"mach/internal/station/build/mainline"
	"mach/internal/store"
	"mach/internal/work"
)

// The few fields of the other stations' records the routing sheet reads, read leniently: a record of another shape is
// read as empty, as 0.38.1 read it with dict.get.

// decisionRead is review/decision.json.
type decisionRead struct {
	Outcome              string
	Head                 string
	Findings             *string
	RejectedBy           string
	HumanApprovalReasons []string
	Exceptions           []exceptionRead
}

type exceptionRead struct {
	Round   jsontext.Value `json:"round"`
	Seat    jsontext.Value `json:"seat"`
	Index   jsontext.Value `json:"index"`
	Expires jsontext.Value `json:"expires"`
}

func readDecision(t *work.Ticket) decisionRead {
	var raw struct {
		Outcome    jsontext.Value `json:"outcome"`
		Head       jsontext.Value `json:"head"`
		Findings   jsontext.Value `json:"findings"`
		RejectedBy jsontext.Value `json:"rejected_by"`
		Reasons    jsontext.Value `json:"human_approval_reasons"`
		Exceptions jsontext.Value `json:"exceptions"`
	}
	if store.Read(t.Path("review", "decision.json"), &raw) != nil {
		return decisionRead{}
	}
	d := decisionRead{Outcome: text(raw.Outcome), Head: text(raw.Head), RejectedBy: text(raw.RejectedBy)}
	var findings string
	if store.Unmarshal(raw.Findings, &findings) == nil {
		d.Findings = &findings
	}
	var reasons []jsontext.Value
	if store.Unmarshal(raw.Reasons, &reasons) == nil {
		for _, r := range reasons {
			if s := text(r); s != "" {
				d.HumanApprovalReasons = append(d.HumanApprovalReasons, s)
			}
		}
	}
	var items []jsontext.Value
	if store.Unmarshal(raw.Exceptions, &items) == nil {
		for _, item := range items {
			var e exceptionRead
			if store.Unmarshal(item, &e) == nil {
				d.Exceptions = append(d.Exceptions, e)
			}
		}
	}
	return d
}

// summaryRead is evidence/summary.json.
type summaryRead struct {
	Status     string
	Head       string
	ReviewLoop string // as written, "" for none
	SetAside   bool
}

func readSummary(t *work.Ticket) summaryRead {
	var raw struct {
		Status     jsontext.Value `json:"status"`
		Head       jsontext.Value `json:"head"`
		ReviewLoop jsontext.Value `json:"review_loop"`
		SetAside   jsontext.Value `json:"set_aside"`
	}
	if store.Read(t.Path("evidence", "summary.json"), &raw) != nil {
		return summaryRead{}
	}
	return summaryRead{Status: text(raw.Status), Head: text(raw.Head), ReviewLoop: loopText(raw.ReviewLoop),
		SetAside: strings.HasPrefix(strings.TrimSpace(string(raw.SetAside)), "{")}
}

// readReportLoop is build-report.json's review_loop as written; "" for none.
func readReportLoop(t *work.Ticket) string {
	var raw struct {
		ReviewLoop jsontext.Value `json:"review_loop"`
	}
	if store.Read(t.Path("build-report.json"), &raw) != nil {
		return ""
	}
	return loopText(raw.ReviewLoop)
}

func loopText(v jsontext.Value) string {
	s := strings.TrimSpace(string(v))
	if s == "" || s == "null" {
		return ""
	}
	return s
}

// lanesRead is build.json's lanes record and tasks, and each lane's own lane.json.
type lanesRead struct {
	Loop  int
	State string
	Lanes []laneEntry
	Next  string // the first task not done
}

type laneEntry struct {
	Lane   string
	Tasks  []string
	Status string
}

func readLanes(t *work.Ticket) (lanesRead, bool) {
	var raw struct {
		Loop  jsontext.Value `json:"loop"`
		Lanes *struct {
			State jsontext.Value   `json:"state"`
			Lanes []jsontext.Value `json:"lanes"`
		} `json:"lanes"`
		Tasks []jsontext.Value `json:"tasks"`
	}
	if store.Read(t.Path("build.json"), &raw) != nil || raw.Lanes == nil || raw.Lanes.Lanes == nil {
		return lanesRead{}, false
	}
	l := lanesRead{State: text(raw.Lanes.State)}
	if s := loopText(raw.Loop); s != "" && s != "0" {
		l.Loop = 1
	}
	for _, item := range raw.Lanes.Lanes {
		var e struct {
			Lane   jsontext.Value   `json:"lane"`
			Tasks  []jsontext.Value `json:"tasks"`
			Status jsontext.Value   `json:"status"`
		}
		if store.Unmarshal(item, &e) != nil || text(e.Lane) == "" {
			continue
		}
		entry := laneEntry{Lane: text(e.Lane), Status: text(e.Status)}
		for _, task := range e.Tasks {
			entry.Tasks = append(entry.Tasks, text(task))
		}
		l.Lanes = append(l.Lanes, entry)
	}
	for _, item := range raw.Tasks {
		var task struct {
			ID     jsontext.Value `json:"id"`
			Status jsontext.Value `json:"status"`
		}
		if store.Unmarshal(item, &task) == nil && text(task.Status) != "done" {
			l.Next = text(task.ID)
			break
		}
	}
	return l, true
}

// view is one lane as the routing sheet shows it: its tasks, its status and how many are done, from its own lane.json.
func laneView(t *work.Ticket, e laneEntry) LaneView {
	var own struct {
		Status jsontext.Value `json:"status"`
		Tasks  []struct {
			Status jsontext.Value `json:"status"`
		} `json:"tasks"`
	}
	_ = store.Read(t.Path("lanes", e.Lane, "lane.json"), &own)
	status := e.Status
	if mine := text(own.Status); e.Status == "open" && (mine == "open" || mine == "done") {
		status = mine
	}
	done := 0
	for _, task := range own.Tasks {
		if text(task.Status) == "done" {
			done++
		}
	}
	return LaneView{Lane: e.Lane, Tasks: nonNil(e.Tasks), Status: status, Done: done, Of: len(e.Tasks)}
}

// lanesStep is the build-lanes step when the build station's own records put a building ticket's build at its lanes:
// lanes open, or planned and the next task a lane's (exactly when `mach build next` answers LANES). Never in a revision
// round. nil: the build goes on in the ticket's own working copy.
func lanesStep(t *work.Ticket, at *string) *Step {
	l, ok := readLanes(t)
	if !ok || l.Loop != 0 {
		return nil
	}
	views := make([]LaneView, len(l.Lanes))
	var plan []string
	for i, e := range l.Lanes {
		views[i] = laneView(t, e)
		plan = append(plan, e.Lane+": "+strings.Join(e.Tasks, ", "))
	}
	var reason string
	switch l.State {
	case "planned":
		inLane := false
		for _, e := range l.Lanes {
			inLane = inLane || l.Next != "" && contains(e.Tasks, l.Next)
		}
		if !inLane {
			return nil
		}
		reason = fmt.Sprintf("The tasks before the lanes are done. The next tasks are built in %d lanes at the same time, each by its own builder "+
			"(%s); then the lanes are joined and the build continues on the ticket's branch.", len(views), strings.Join(plan, "; "))
	case "open":
		var left, back []string
		for _, v := range views {
			switch v.Status {
			case "done", "joined", "set-aside":
			case "handed-back":
				back = append(back, v.Lane)
			default:
				left = append(left, v.Lane)
			}
		}
		later := ""
		if len(back) > 0 {
			later = " Handed back to the ticket's builder, to be built one task at a time after the join: " + strings.Join(back, ", ") + "."
		}
		if len(left) == 0 {
			built := "Every lane is built"
			if len(back) > 0 {
				built += " or handed back"
			}
			reason = built + "; the lanes are joined next, then the build continues on the ticket's branch." + later
		} else {
			reason = fmt.Sprintf("%d of %d lanes are built; %s still to build, each from where it stopped. Then the lanes are joined.%s",
				len(views)-len(left), len(views), strings.Join(left, ", "), later)
		}
	default:
		return nil
	}
	s := workStep(t.ID, at, "build-lanes", reason)
	s.Lanes = views
	return s
}

// freshestMain is the commit of the main branch's upstream when the local main is behind it, as the build station sees
// it (build.FreshestMain, paced by the record kept beside the ledger); "" otherwise.
func freshestMain(r *run, t *work.Ticket) string {
	path := filepath.Join(store.In(r.project).Factory(), "intake", "main-fetch.json")
	pace := &core.MainFetch{}
	if _, err := store.ReadOr(path, pace); err != nil {
		pace = &core.MainFetch{}
	}
	fresh, kept, err := build.FreshestMain(r.c, r.project, t.ID, mainline.BetweenTasks, pace, core.Options{Now: r.c.Now, Getenv: r.c.Env, Environ: r.c.Environ})
	if err != nil {
		return ""
	}
	if kept != nil && kept.At != "" && kept.At != pace.At {
		_ = store.Write(path, kept)
	}
	if fresh.Source == nil {
		return ""
	}
	return fresh.Commit
}
