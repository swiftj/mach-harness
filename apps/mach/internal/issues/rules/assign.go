package rules

import (
	"errors"
	"strconv"
)

// AssignArgs is the gh argument list that sets who an issue is assigned to (0.53.0): the logins to add and to remove,
// each a GitHub login in GitHub's form, never a name MACH made up. It runs nothing: Product Studio's tracker runs it for
// slice assign, and the ticket station's Tracker.Assign for the Factory's side.
func AssignArgs(repository string, number int, add, remove []string) ([]string, error) {
	if !IsRepository(repository) || !IsIssueNumber(int64(number)) {
		return nil, errors.New("an assignment names the repository as OWNER/REPO and an issue number")
	}
	if len(add) == 0 && len(remove) == 0 {
		return nil, errors.New("an assignment adds or removes at least one login")
	}
	args := []string{"issue", "edit", strconv.Itoa(number), "--repo", repository}
	for _, login := range add {
		if !IsLogin(login) {
			return nil, errors.New("an assignee is a GitHub login")
		}
		args = append(args, "--add-assignee", login)
	}
	for _, login := range remove {
		if !IsLogin(login) {
			return nil, errors.New("an assignee is a GitHub login")
		}
		args = append(args, "--remove-assignee", login)
	}
	return args, nil
}
