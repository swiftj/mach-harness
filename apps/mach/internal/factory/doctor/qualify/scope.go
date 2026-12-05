package qualify

import (
	"strconv"
	"strings"

	"mach/internal/issues"
)

// scope is which slices a release holds.
type scope struct {
	epic         *EpicScope
	slices       []string
	listedIssues []int64           // issues the epic lists that this Factory never took in and no spec names
	github       *issues.EpicCheck // the epic's issue as read, nil for a list of slices or an issue that could not be read
	asked        bool              // the epic's issue was asked for
}

// scope is an epic's slices (every spec at the commit whose header names it, every slice this Factory took in for it,
// and, when its issue can be read, every slice the issue lists), or a named list of slices.
func (q *run) scope(epic string, sliceIDs []string, specs map[string]*spec, entries map[string]Slice) (*scope, error) {
	if epic == "" {
		seen := map[string]bool{}
		names := []string{}
		for _, id := range sliceIDs {
			if !seen[id] {
				seen[id] = true
				names = append(names, id)
			}
		}
		sortByNumber(names)
		ok := len(names) > 0
		for _, n := range names {
			ok = ok && sliceRE.MatchString(n)
		}
		if !ok {
			return nil, refuse("no-scope", "Name an epic (--epic EPIC-001, or its issue number) or one or more slices, such as SLICE-001.").
				Then("Run release qualify --epic <EPIC-ID>, or release qualify SLICE-001 SLICE-002.")
		}
		return &scope{slices: names, listedIssues: []int64{}}, nil
	}
	if len(sliceIDs) > 0 {
		return nil, refuse("epic-and-slices", "Name an epic or a list of slices, not both.").Then("Run release qualify again with one of them.")
	}
	epicID, issue := "", int64(0)
	bare := strings.TrimPrefix(epic, "#")
	if epicRE.MatchString(epic) {
		epicID = epic
	} else if n, err := strconv.ParseInt(bare, 10, 64); err == nil && n > 0 && bare != "" && strings.Trim(bare, "0123456789") == "" {
		issue = n
	} else {
		return nil, refuse("not-an-epic", "'%s' is not an epic: give its ID (EPIC-001) or its issue number.", epic).
			Then("Run release qualify --epic EPIC-001, or --epic with the epic's issue number.")
	}
	for _, e := range entries {
		if e.Epic == nil {
			continue
		}
		if epicID != "" && e.Epic.EpicID != nil && *e.Epic.EpicID == epicID && e.Epic.Issue != nil && issue == 0 {
			issue = *e.Epic.Issue
		}
		if issue != 0 && e.Epic.Issue != nil && *e.Epic.Issue == issue && e.Epic.EpicID != nil && epicID == "" {
			epicID = *e.Epic.EpicID
		}
	}
	for _, s := range specs {
		if epicID != "" && s.epicID == epicID && s.epicIssue != nil && issue == 0 {
			issue = *s.epicIssue
		}
		if issue != 0 && s.epicIssue != nil && *s.epicIssue == issue && epicID == "" {
			epicID = s.epicID
		}
	}
	sc := &scope{listedIssues: []int64{}}
	if issue != 0 {
		sc.asked = true
		if q.needs.EpicCheck == nil {
			return nil, notJoined("the ticket station's reading of an epic's issue")
		}
		sc.github = q.needs.EpicCheck(q.ctx, q.project, q.env, q.now, issue, "", "")
		if sc.github != nil && sc.github.Epic != nil && sc.github.Epic.EpicID != nil && *sc.github.Epic.EpicID != "" {
			listed := *sc.github.Epic.EpicID
			if epicID != "" && listed != epicID {
				return nil, refuse("epic-mismatch", "Issue #%d is %s, not %s.", issue, listed, epicID).
					Then("Name the epic by its ID or by its own issue number.")
			}
			epicID = listed
		}
	}
	if epicID == "" {
		return nil, refuse("unknown-epic", "Epic %s is not known here: no slice taken in or merged names it, and its issue could not be read.", epic).
			Then("Check the epic's ID or issue number, and that its slices were taken in or merged.")
	}
	names := map[string]bool{}
	for key, e := range entries {
		if e.Epic != nil && e.Epic.EpicID != nil && *e.Epic.EpicID == epicID {
			names[key] = true
		}
	}
	for key, s := range specs {
		if s.epicID == epicID {
			names[key] = true
		}
	}
	var listed []int64
	if sc.github != nil && sc.github.Epic != nil {
		listed = sc.github.Epic.Order
	}
	byIssue := map[int64]string{}
	for key, e := range entries {
		if e.Issue != nil {
			byIssue[*e.Issue] = key
		}
	}
	for key, e := range entries {
		for _, h := range e.History {
			if h.Issue != nil {
				byIssue[*h.Issue] = key
			}
		}
	}
	for key, s := range specs {
		if s.issue != nil {
			byIssue[*s.issue] = key
		}
	}
	for _, n := range listed {
		if key, ok := byIssue[n]; ok {
			names[key] = true
		}
	}
	if len(names) == 0 && len(listed) == 0 {
		end := ", and it has no issue to read."
		if issue != 0 {
			end = "."
		}
		return nil, refuse("unknown-epic", "Epic %s is not known here: no slice taken in or merged names it%s", epic, end).
			Then("Check the epic's ID or issue number, and that its slices were taken in or merged.")
	}
	for key := range names {
		sc.slices = append(sc.slices, key)
	}
	sortByNumber(sc.slices)
	for _, n := range listed {
		if _, ok := byIssue[n]; !ok {
			sc.listedIssues = append(sc.listedIssues, n)
		}
	}
	sortInts(sc.listedIssues)
	var issuePtr *int64
	if issue != 0 {
		issuePtr = ptr(issue)
	}
	sc.epic = &EpicScope{EpicID: epicID, Issue: issuePtr}
	return sc, nil
}

func sortInts(a []int64) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// resolveDep is a dependency's name for a person, and the slice it is in the ledger ("" when this Factory does not have
// it). 0.38.1 intake.Factory.resolve_dep.
func resolveDep(dep Dep, entries map[string]Slice) (string, string) {
	if dep.SliceID != "" {
		if _, ok := entries[dep.SliceID]; ok {
			return dep.SliceID, dep.SliceID
		}
		return dep.SliceID, ""
	}
	label := "#?"
	if dep.Issue != nil {
		label = "#" + strconv.FormatInt(*dep.Issue, 10)
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sortByNumber(keys)
	for _, key := range keys {
		e := entries[key]
		match := dep.Issue != nil && e.Issue != nil && *e.Issue == *dep.Issue
		for _, h := range e.History {
			match = match || (dep.Issue != nil && h.Issue != nil && *h.Issue == *dep.Issue)
		}
		if match {
			return label + " (" + key + ")", key
		}
	}
	return label, ""
}
