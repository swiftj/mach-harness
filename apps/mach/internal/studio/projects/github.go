package projects

import (
	"sort"
	"strings"

	"mach/internal/refusal"
)

// The pure readings of the project as GitHub holds it (from_github.py): which project issue to take, which issue
// stands for each epic and slice, and this project's issue. GitHubRead is filled by Hand.Read.

func refuseCode(code, sentence string) error { return refusal.New(code, sentence) }

// openProjects is the open project issues, oldest first.
func openProjects(read GitHubRead) []ProjectIssue {
	var out []ProjectIssue
	for _, item := range read.Projects {
		if item.State == "open" {
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

// readable: a project issue whose name, vision and outcomes MACH can read, under a project ID MACH can use.
func readable(item ProjectIssue) bool { return item.Text != nil && projectIDRE.MatchString(item.ID) }

// projectToTake is, for a workspace with no project, the project issue to take (the one this workspace follows,
// else the oldest MACH can read, else the oldest), and the numbers of every open project issue.
func projectToTake(read GitHubRead, following int) (*ProjectIssue, []int) {
	open := openProjects(read)
	if len(open) == 0 {
		return nil, nil
	}
	var numbers []int
	for _, item := range open {
		numbers = append(numbers, item.Number)
	}
	for _, item := range open {
		if following != 0 && item.Number == following {
			return &item, numbers
		}
	}
	for _, item := range open {
		if readable(item) {
			return &item, numbers
		}
	}
	return &open[0], numbers
}

// projectRecordOf is the workspace's project record, as `project init` takes it from its issue.
func projectRecordOf(item ProjectIssue) obj {
	record := obj{"schema_version": 1, "project_id": item.ID, "name": nil, "revision": 1, "status": "draft", "vision": nil, "outcomes": []any{}}
	if item.Text != nil {
		record["name"] = item.Text.Name
		record["vision"] = item.Text.Vision
		outcomes := []any{}
		for _, o := range item.Text.Outcomes {
			outcomes = append(outcomes, o)
		}
		record["outcomes"] = outcomes
	}
	return clone(record)
}

// chosenEpics is each epic ID's issue: the lowest-numbered open one, else the lowest-numbered.
func chosenEpics(read GitHubRead) map[string]EpicIssue {
	out := map[string]EpicIssue{}
	for _, item := range read.Epics {
		if !epicIDRE.MatchString(item.ID) {
			continue
		}
		have, ok := out[item.ID]
		better := !ok || (item.State == "open") != (have.State == "open") && item.State == "open" ||
			(item.State == "open") == (have.State == "open") && item.Number < have.Number
		if better {
			out[item.ID] = item
		}
	}
	return out
}

// chosenSlices is each slice ID's issue: the newest one still waiting (open, not shipped), else the newest.
func chosenSlices(read GitHubRead) map[string]SliceIssue {
	byID := map[string][]SliceIssue{}
	for _, item := range read.Slices {
		byID[item.SliceID] = append(byID[item.SliceID], item)
	}
	out := map[string]SliceIssue{}
	for id, items := range byID {
		var waiting []SliceIssue
		for _, item := range items {
			if item.State == "open" && !containsString(item.Labels, "mach:shipped") {
				waiting = append(waiting, item)
			}
		}
		pool := waiting
		if len(pool) == 0 {
			pool = items
		}
		best := pool[0]
		for _, item := range pool[1:] {
			if item.Number > best.Number {
				best = item
			}
		}
		out[id] = best
	}
	return out
}

// projectIssueOf is this project's issue on GitHub, as handoff.find_project finds it, without refusing: its number,
// or why GitHub's epics and slices are not this project's.
func projectIssueOf(read GitHubRead, ledger Ledger, projectID string) (*int, string) {
	var several, same []int
	numbers := map[int]bool{}
	for _, item := range read.Projects {
		numbers[item.Number] = true
		if item.State == "open" {
			several = append(several, item.Number)
			if item.ID == projectID {
				same = append(same, item.Number)
			}
		}
	}
	sort.Ints(several)
	sort.Ints(same)
	linked := 0
	if ledger.Repository == read.Repository {
		linked = ledger.ProjectIssue
	}
	if len(several) > 1 {
		for _, n := range several {
			if n == linked && linked != 0 {
				return &linked, ""
			}
		}
		if len(same) > 0 {
			return &same[0], ""
		}
		var named []string
		for _, n := range several {
			named = append(named, sprintf("#%d", n))
		}
		return nil, "This repository has more than one project issue on GitHub (" + strings.Join(named, ", ") + "), and none of them is " +
			projectID + ", so nothing was taken from GitHub."
	}
	if linked != 0 && numbers[linked] {
		return &linked, ""
	}
	for _, item := range sortedProjects(read.Projects) {
		if item.ID != projectID && item.State == "open" && len(same) == 0 {
			return nil, sprintf("This repository's project on GitHub is a different one (%s, #%d), so nothing was taken from GitHub.", item.ID, item.Number)
		}
	}
	if len(same) > 0 {
		return &same[0], ""
	}
	return nil, ""
}

func sortedProjects(items []ProjectIssue) []ProjectIssue { return items }
