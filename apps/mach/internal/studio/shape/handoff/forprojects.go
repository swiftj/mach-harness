package handoff

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"mach/internal/studio/product"
)

// What moving a project (internal/studio/projects: project import, export and join) reads and writes of the hand-off
// record. 0.38.1: handoff.py and the parts of project_import.py and join.py that wrote issues.json.

// PlaceOrder writes each epic's order an import brought where that epic has none yet, or has exactly before (the
// order an earlier run of the same import placed, before a resume renumbered one of its slices). It returns how many
// epics already had an order of their own, and how many were written. 0.38.1: project_import.place_order.
func (h *Handoff) PlaceOrder(orders, before map[string][]string) (there, placed int, err error) {
	err = h.Exclusive(func() error {
		l := h.Load()
		changed := false
		ids := make([]string, 0, len(orders))
		for id := range orders {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, epicID := range ids {
			want := orders[epicID]
			var have []string
			if o := l.Order[epicID]; o != nil {
				have = o.Slices
			}
			if len(have) > 0 && slices.Equal(have, before[epicID]) && !slices.Equal(have, want) {
				have = nil
			}
			if len(have) > 0 {
				there++
				continue
			}
			o := EmptyOrder()
			o.Slices = append([]string{}, want...)
			l.Order[epicID] = o
			placed++
			changed = true
		}
		if changed {
			return h.Save(l)
		}
		return nil
	})
	return there, placed, err
}

// KeepFailed keeps a read of GitHub that did not finish, so status can say what may be out of date. Another command
// holding the record loses nothing: the caller still says what went wrong. 0.38.1: Handoff.failed's record.
func (h *Handoff) KeepFailed(problem string) {
	_ = h.Exclusive(func() error {
		l := h.Load()
		l.Seen.Problem, l.Seen.ProblemAt = product.KeepValue(problem), product.KeepValue(h.utcNow())
		return h.Save(l)
	})
}

var stampRE = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)

// clock is a recorded UTC time as a person reads it, such as 2026-11-24 13:06 UTC.
func clock(moment string) string {
	if !stampRE.MatchString(moment) {
		return "an unrecorded time"
	}
	return moment[:10] + " " + moment[11:16] + " UTC"
}

// CheckFailed is, when the last check of GitHub failed, what happened and when and how old what is shown is; "" while
// it worked (or none was made). A failed read loses nothing a person did. 0.38.1: studio.py github_check's text.
func (l *Ledger) CheckFailed() string {
	if l.Seen.Problem.Value() == "" {
		return ""
	}
	shown := "MACH has not yet read this project from GitHub on this computer."
	if l.Seen.RefreshedAt != "" {
		shown = "What you see is from the last check that worked, at " + clock(l.Seen.RefreshedAt) + "."
	}
	return fmt.Sprintf("MACH could not check GitHub at %s: %s %s Nothing of yours is lost; MACH checks again when you refresh.",
		clock(l.Seen.ProblemAt.Value()), l.Seen.Problem.Value(), shown)
}

// NeverSaved reports whether this workspace never saved anything to GitHub: no project issue, and no epic or slice
// with an issue number. 0.38.1: join.never_saved.
func (l *Ledger) NeverSaved() bool {
	if l.Project != nil && l.Project.Number != 0 {
		return false
	}
	for _, e := range l.Epics {
		if e != nil && e.Number != 0 {
			return false
		}
	}
	for _, e := range l.Slices {
		if e != nil && (e.Number != nil || e.Saved != nil) {
			return false
		}
	}
	return true
}

// LinkEpic links an epic here to its issue on GitHub. 0.38.1: join.link_epic.
func (h *Handoff) LinkEpic(epicID string, number int) error {
	return h.Exclusive(func() error {
		l := h.Load()
		link := l.Epics[epicID]
		if link == nil {
			link = &EpicLink{}
			l.Epics[epicID] = link
		}
		link.Number = number
		return h.Save(l)
	})
}

// ReadSections is the principles and needs sections of the project issue, read now with the reader refresh uses, on
// a copy of the record that is never saved: each set's reading by name ("principles", "needs"; nil when the issue
// holds none). read is false when GitHub, or a section's approval, could not be read. 0.38.1:
// project_import.read_sections.
func (h *Handoff) ReadSections(ctx context.Context) (sets map[string]*SeenSet, read bool) {
	repository, _ := h.Reachable(ctx)
	if repository == "" {
		return nil, false
	}
	s, f := h.Read(ctx, repository)
	if f != nil || s == nil {
		return nil, false
	}
	l := h.Load()
	l.ForRepository(repository)
	sets, read = map[string]*SeenSet{}, true
	for _, k := range Sets {
		*k.seen(l) = nil
		number := 0
		if l.Project != nil && productItem(s.Projects, l.Project.Number) != nil {
			number = l.Project.Number
		} else {
			for _, p := range s.Projects {
				if p.State == "open" && (number == 0 || p.Number < number) {
					number = p.Number
				}
			}
		}
		h.readSet(ctx, k, l, repository, s)
		if *k.seen(l) == nil && k.parse(projectBody(s, number)) != nil {
			read = false // the section is there, and its approval could not be read: it counts nothing
			continue
		}
		sets[k.Name] = *k.seen(l)
	}
	return sets, read
}
