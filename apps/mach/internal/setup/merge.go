package setup

import (
	"context"
	"fmt"
	"io"
	"strings"

	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/team"
)

// How each approved ticket is merged: merge.method in .factory/config.json. "local" merges into main in the project's
// own folder and never pushes, which suits one person; "pr" gives each ticket its own pull request, which a team needs.
// A team that kept "local" piled tickets up on one machine's main and then sent them all in one pull request nobody
// could review, so a new project's install asks GitHub who can push and chooses from that.
const (
	mergeEnv     = "MACH_MERGE_METHOD"
	mergeDefault = "local"
)

var mergeKeys = []string{"local", "pr"}

var mergeChoices = map[string]string{
	"local": "Merge each ticket into main in the project's own folder; MACH never pushes (suits one person)",
	"pr":    "Open a pull request for each ticket, reviewed and merged on its own (suits a team on GitHub)",
}

// How a merge method was chosen, for `mach install --json`.
const (
	byPeople  = "people"  // GitHub said how many people can push
	byFlag    = "flag"    // --merge-method, or MACH_MERGE_METHOD
	byAsking  = "asked"   // the person's answer at a terminal
	byDefault = "default" // nothing said otherwise: no origin remote, or GitHub could not be asked and nobody was there
	byKeeping = "kept"    // the project's settings were already there and are never changed
)

// MergeChoice is the merge method an install chose, or kept, and why.
type MergeChoice struct {
	Value    string `json:"value"`
	ChosenBy string `json:"chosen_by"`
}

// mergeAsk is what choosing the merge method reads.
type mergeAsk struct {
	given   string              // --merge-method
	env     func(string) string // the command's environment
	environ []string            // the whole environment, for gh
	project string
	fresh   bool // no settings file yet: this install writes it
	dry     bool
	in      io.Reader
	out     io.Writer
}

// mergeTold is what install says about the merge method: a note among the others, and a line for its closing words.
type mergeTold struct {
	note, closing string
}

// chooseMerge is the merge method for this install. A new project's: --merge-method, else MACH_MERGE_METHOD, else
// "pr" when GitHub shows more than one person who can push and "local" when it shows one; when GitHub cannot be asked
// (no gh, not signed in, no network, an origin elsewhere), the person's answer at a terminal, else "local". An existing
// project's is never changed; when it is "local" and more than one person can push, the closing words say so. A
// lookup that fails never stops the install and, for an existing project, says nothing.
func chooseMerge(ctx context.Context, a mergeAsk) (MergeChoice, mergeTold, error) {
	given, from, err := namedMerge(a.given, a.env)
	if err != nil {
		return MergeChoice{}, mergeTold{}, err
	}
	const lead = "merge    "
	repo, origin := originRepo(ctx, a.project)
	if !a.fresh {
		value := mergeDefault
		if cfg, _, err := config.Read(a.project); err == nil && cfg.Merge.Method != "" {
			value = cfg.Merge.Method
		}
		var told mergeTold
		if given != "" && given != value {
			told.note = fmt.Sprintf("%skept merge.method %q, as .factory/config.json says; change it there to %q if you want that", lead, value, given)
		}
		if value != "pr" && repo != "" {
			if n, err := team.Pushers(ctx, lookPath("gh", a.environ), a.project, a.environ, repo); err == nil && n > 1 {
				told.closing = fmt.Sprintf("merge.method is \"local\", and %d people can push to %s: MACH merges each ticket into main on this "+
					"computer only and never pushes it. For a team, set \"merge.method\" to \"pr\" in .factory/config.json, so each ticket "+
					"gets its own pull request.", n, repo)
			}
		}
		return MergeChoice{Value: value, ChosenBy: byKeeping}, told, nil
	}
	is := "is"
	if a.dry {
		is = "would be"
	}
	if given != "" {
		return MergeChoice{Value: given, ChosenBy: byFlag},
			mergeTold{note: fmt.Sprintf("%smerge.method %s %q, as %s says", lead, is, given, from)}, nil
	}
	if !origin {
		return MergeChoice{Value: mergeDefault, ChosenBy: byDefault}, mergeTold{}, nil
	}
	if repo != "" {
		if n, err := team.Pushers(ctx, lookPath("gh", a.environ), a.project, a.environ, repo); err == nil {
			if n > 1 {
				return MergeChoice{Value: "pr", ChosenBy: byPeople}, mergeTold{note: fmt.Sprintf("%smerge.method %s \"pr\" because %d people can "+
					"push to %s: each ticket gets its own pull request instead of piling up on main on this computer; set it to \"local\" "+
					"in .factory/config.json to merge here instead", lead, is, n, repo)}, nil
			}
			return MergeChoice{Value: mergeDefault, ChosenBy: byPeople}, mergeTold{note: fmt.Sprintf("%smerge.method %s \"local\" because only "+
				"one person can push to %s: MACH merges each ticket into main on this computer; set it to \"pr\" in .factory/config.json "+
				"when others join", lead, is, repo)}, nil
		}
	}
	if !a.dry && terminal(a.in, a.out) {
		fmt.Fprintln(a.out, "MACH could not ask GitHub who can push to this repository.")
		if chosen := askOne(a.in, a.out, "How should MACH merge each approved ticket?", mergeKeys, mergeChoices); chosen != "" {
			return MergeChoice{Value: chosen, ChosenBy: byAsking}, mergeTold{note: fmt.Sprintf("%smerge.method is %q, as you chose", lead, chosen)}, nil
		}
	}
	return MergeChoice{Value: mergeDefault, ChosenBy: byDefault}, mergeTold{note: lead + "merge.method " + is + " \"local\", which suits one " +
		"person: MACH merges each ticket into main on this computer and never pushes; for a team, set it to \"pr\" in .factory/config.json " +
		"(or install with --merge-method pr) so each ticket gets its own pull request"}, nil
}

// namedMerge is the merge method a person named: --merge-method, else MACH_MERGE_METHOD, and which of them said it. ""
// when neither did.
func namedMerge(given string, env func(string) string) (value, from string, err error) {
	if given != "" {
		if _, ok := mergeChoices[given]; !ok {
			return "", "", refusal.Newf("bad-merge-method", "--merge-method is '%s'; it can be %s.", given, strings.Join(mergeKeys, " or ")).
				Then("Run this again with one of those.")
		}
		return given, "--merge-method", nil
	}
	if named := strings.ToLower(strings.TrimSpace(env(mergeEnv))); named != "" {
		if _, ok := mergeChoices[named]; !ok {
			return "", "", refusal.Newf("bad-merge-method", "%s is '%s'; it can be %s.", mergeEnv, named, strings.Join(mergeKeys, " or ")).
				Then("Set it to one of those, or unset it, and run this again.")
		}
		return named, mergeEnv, nil
	}
	return "", "", nil
}

// originRepo is OWNER/REPO when the project's origin remote is on GitHub, and whether it has an origin remote at all.
// The address as configured, never one rewritten by url.<base>.insteadOf, and never shown.
func originRepo(ctx context.Context, project string) (repo string, origin bool) {
	address, _ := gitSays(ctx, project, "config", "--get", "remote.origin.url")
	address = strings.TrimSpace(address)
	if m := githubRemote.FindStringSubmatch(address); m != nil {
		return m[1], true
	}
	return "", address != ""
}
