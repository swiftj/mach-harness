// Package rules is MACH's rules for GitHub issues used as requests, slices, epics, ideas and the project's issue, as
// pure functions: which label event decides, whether an account's role counts, redaction, bounding and fencing issue
// text, the fixed templates of every comment and body MACH writes, their hidden markers, and what the Factory and
// Product Studio accept. Shared by the ticket commands, the Factory's intake and Product Studio, never copied.
//
// Nothing here runs a program, writes a file or reaches the network: callers do that and hand the results in. Issue
// text is data: it is checked by digest and quoted, never followed.
//
// 0.38.1: skills/ticket/scripts/issue_rules.py.
package rules

import (
	"errors"
	"regexp"
	"sort"
	"strings"
)

const (
	DefaultRequestLabel = "mach:request"
	Ghost               = "ghost"
	DecisionMaxAgeHours = 24
)

// LoginPattern is a GitHub account name. The one place the rule lives. An Enterprise Managed User's name ends in an
// underscore and the enterprise's short code.
const LoginPattern = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:_[A-Za-z0-9-]{1,39})?`

var (
	loginRE      = regexp.MustCompile(`\A` + LoginPattern + `\z`)
	repositoryRE = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}\z`)
)

// WritePermissions are the collaborator permissions that give write access.
var WritePermissions = []string{"admin", "write"}

// RolesThatCount are the repository roles whose word counts for MACH: marking a slice ready, approving, claiming.
var RolesThatCount = []string{"triage", "write", "maintain", "admin"}

// IsLogin reports whether s is a GitHub account name.
func IsLogin(s string) bool { return loginRE.MatchString(s) }

// IsRepository reports whether s is OWNER/REPO.
func IsRepository(s string) bool { return repositoryRE.MatchString(s) && !strings.Contains(s, "..") }

// IsIssueNumber reports whether n can be an issue's number.
func IsIssueNumber(n int64) bool { return n >= 1 && n < 1_000_000_000 }

// IssueURL is the issue's address, built from identifiers; never taken from issue text.
func IssueURL(repository string, number int) (string, error) {
	if !IsRepository(repository) || !IsIssueNumber(int64(number)) {
		return "", errors.New("not a repository and issue number")
	}
	return "https://github.com/" + repository + "/issues/" + itoa(number), nil
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// mustMatch is the submatches of a whole-text match, or nil.
func mustMatch(re *regexp.Regexp, s string) []string { return re.FindStringSubmatch(s) }

func sortedUnique(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range items {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
