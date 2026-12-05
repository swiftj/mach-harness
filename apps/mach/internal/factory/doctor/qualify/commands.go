package qualify

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Commands is `mach release`: status, qualify, show and except. It reads and measures; it lands, publishes and starts
// nothing.
func Commands(n Needs) []*cli.Command {
	type qualifyFlags struct{ epic, release, commit *string }
	type exceptFlags struct{ release, check, by, reason *string }
	return []*cli.Command{{Name: "release", Summary: "release qualification: is the integrated work ready to release, at one commit", Sub: []*cli.Command{
		{Name: "status", Summary: "readiness snapshots so far, and what a new one would evaluate; changes nothing",
			Run: func(c *cli.Call) (any, error) {
				cfg, err := settings(c.Project)
				if err != nil {
					return nil, err
				}
				return Status(c, c.Project, cfg, n)
			}},
		{Name: "qualify", Summary: "evaluate an epic, or a named list of slices, at one commit of the integration branch", Args: "[<SLICE-ID>...]",
			Flags: func(fs *flag.FlagSet) any {
				return &qualifyFlags{fs.String("epic", "", "an epic: its ID (EPIC-001) or its issue number"),
					fs.String("release", "", "the release ID (default: the epic or the slices, and the commit)"),
					fs.String("commit", "", "a commit on the integration branch (default: its local head)")}
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*qualifyFlags)
				cfg, err := settings(c.Project)
				if err != nil {
					return nil, err
				}
				return Qualify(c, c.Project, cfg, n, Request{Slices: c.Args, Epic: *f.epic, Release: *f.release, Commit: *f.commit, Environ: c.Environ, Env: c.Env}, c.Now())
			}},
		{Name: "show", Summary: "one readiness snapshot, its exceptions and when it was taken; changes nothing", Args: "<release-id>",
			Run: func(c *cli.Call) (any, error) {
				if len(c.Args) != 1 {
					return nil, cli.Usagef("name one release: mach release show <release-id>")
				}
				return Show(c.Project, c.Arg(0))
			}},
		{Name: "except", Summary: "record a person's exception for one check, at the snapshot's commit; only on their explicit word",
			Flags: func(fs *flag.FlagSet) any {
				return &exceptFlags{fs.String("release", "", "the release ID"), fs.String("check", "", "the check ID, as the snapshot lists it"),
					fs.String("by", "", "the role of the person who decided, such as release-manager"), fs.String("reason", "", "why the exception is acceptable")}
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*exceptFlags)
				for name, v := range map[string]string{"--release": *f.release, "--check": *f.check, "--by": *f.by, "--reason": *f.reason} {
					if v == "" {
						return nil, cli.Usagef("%s is required", name)
					}
				}
				return RecordException(c.Project, *f.release, *f.check, *f.by, *f.reason, c.Now())
			}},
	}}}
}

func settings(project string) (*config.Config, error) {
	cfg, _, err := config.Read(project)
	if err != nil {
		return nil, refusal.New("settings-unreadable", err.Error()).Then("Correct .factory/config.json so it is a JSON object, then run this again.")
	}
	return cfg, nil
}

// Snapshot is one release qualified so far.
type Snapshot struct {
	ReleaseID         string       `json:"release_id"`
	Commit            *string      `json:"commit"`
	Outcome           *string      `json:"outcome"`
	Scope             *ScopeRecord `json:"scope"`
	ProductAcceptance *string      `json:"product_acceptance"`
	EvaluatedAt       *string      `json:"evaluated_at"`
}

// EpicStatus is an epic this Factory knows, its slices and those integrated.
type EpicStatus struct {
	EpicID     string   `json:"epic_id"`
	Issue      *int64   `json:"issue"`
	Slices     []string `json:"slices"`
	Integrated []string `json:"integrated"`
}

// StatusAnswer is `mach release status`.
type StatusAnswer struct {
	Releases    []Snapshot `json:"releases"`
	Integration struct {
		Branch   *string  `json:"branch"`
		Commit   *string  `json:"commit"`
		Problems []string `json:"problems"`
	} `json:"integration"`
	Epics    []EpicStatus `json:"epics"`
	Released bool         `json:"released"`
}

// Words is the status for a person.
func (s *StatusAnswer) Words() string {
	var lines []string
	if len(s.Releases) == 0 {
		lines = append(lines, "No release has been qualified here yet.")
	}
	for _, r := range s.Releases {
		lines = append(lines, fmt.Sprintf("%s at %s: %s.", r.ReleaseID, short(derefOr(r.Commit, "?")), derefOr(r.Outcome, "unknown")))
	}
	for _, e := range s.Epics {
		lines = append(lines, fmt.Sprintf("%s: %d of %d slices integrated.", e.EpicID, len(e.Integrated), len(e.Slices)))
	}
	return strings.Join(lines, "\n")
}

// Status is every release qualified so far, the integration branch, and the epics a new run could evaluate.
func Status(ctx context.Context, project string, cfg *config.Config, n Needs) (*StatusAnswer, error) {
	answer := &StatusAnswer{Releases: []Snapshot{}, Epics: []EpicStatus{}}
	paths, _ := filepath.Glob(filepath.Join(home(project), "*", "readiness.json"))
	sort.Strings(paths)
	for _, path := range paths {
		var data Readiness
		_ = store.Read(path, &data)
		var ran Run
		_, _ = store.ReadOr(filepath.Join(filepath.Dir(path), "run.json"), &ran)
		snap := Snapshot{ReleaseID: filepath.Base(filepath.Dir(path))}
		if data.Release.Commit != "" {
			snap.Commit = ptr(data.Release.Commit)
		}
		if data.Outcome != "" {
			snap.Outcome = ptr(data.Outcome)
		}
		if data.Schema != "" {
			scope := data.Scope
			snap.Scope = &scope
		}
		if data.ProductAcceptance.Decision != "" {
			snap.ProductAcceptance = ptr(data.ProductAcceptance.Decision)
		}
		if ran.EvaluatedAt != "" {
			snap.EvaluatedAt = ptr(ran.EvaluatedAt)
		}
		answer.Releases = append(answer.Releases, snap)
	}
	if n.Integration == nil || n.Ledger == nil {
		return nil, notJoined("intake's reading of the integration branch and its ledger")
	}
	source, err := n.Integration(ctx, project, cfg)
	if err != nil {
		return nil, err
	}
	if source.Branch != "" {
		answer.Integration.Branch = ptr(source.Branch)
	}
	if source.Commit != "" {
		answer.Integration.Commit = ptr(source.Commit)
	}
	answer.Integration.Problems = append([]string{}, source.Problems...)
	entries, err := n.Ledger(project)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sortByNumber(keys)
	epics := map[string]*EpicStatus{}
	for _, key := range keys {
		e := entries[key]
		if e.Epic == nil || e.Epic.EpicID == nil || *e.Epic.EpicID == "" {
			continue
		}
		id := *e.Epic.EpicID
		if epics[id] == nil {
			epics[id] = &EpicStatus{EpicID: id, Issue: e.Epic.Issue, Slices: []string{}, Integrated: []string{}}
		}
		epics[id].Slices = append(epics[id].Slices, key)
		if e.Integrated != nil {
			epics[id].Integrated = append(epics[id].Integrated, key)
		}
	}
	ids := make([]string, 0, len(epics))
	for id := range epics {
		ids = append(ids, id)
	}
	sortByNumber(ids)
	for _, id := range ids {
		answer.Epics = append(answer.Epics, *epics[id])
	}
	return answer, nil
}

// Shown is `mach release show`: the snapshot, the run's metadata and every exception recorded.
type Shown struct {
	Readiness          *Readiness  `json:"readiness"`
	Run                *Run        `json:"run"`
	ExceptionsRecorded []Exception `json:"exceptions_recorded"`
}

// Words is the snapshot's outcome and every check not shown to pass, for a person.
func (s *Shown) Words() string {
	r := s.Readiness
	lines := []string{fmt.Sprintf("Release %s at %s: %s.", r.Release.ReleaseID, short(r.Release.Commit), r.OutcomeSummary)}
	for _, c := range r.Checks {
		if c.Status != "pass" {
			lines = append(lines, fmt.Sprintf("  %s (%s): %s", c.ID, c.Status, c.Detail))
		}
	}
	return strings.Join(lines, "\n")
}

// Show is one release's snapshot.
func Show(project, releaseID string) (*Shown, error) {
	if !releaseRE.MatchString(releaseID) {
		return nil, refuse("not-a-release-id", "'%s' is not a usable release ID.", releaseID).Then("Run mach release status for the releases here.")
	}
	folder := filepath.Join(home(project), releaseID)
	var data Readiness
	if err := store.Read(filepath.Join(folder, "readiness.json"), &data); err != nil {
		return nil, refuse("no-snapshot", "No readiness snapshot for release %s.", releaseID).
			Then("Run: mach release qualify --epic <EPIC-ID> --release " + releaseID)
	}
	shown := &Shown{Readiness: &data, ExceptionsRecorded: readExceptions(project, releaseID)}
	if shown.ExceptionsRecorded == nil {
		shown.ExceptionsRecorded = []Exception{}
	}
	var ran Run
	if found, err := store.ReadOr(filepath.Join(folder, "run.json"), &ran); err == nil && found {
		shown.Run = &ran
	}
	return shown, nil
}

// Recorded is `mach release except`.
type Recorded struct {
	Recorded Exception `json:"recorded"`
	Next     string    `json:"next"`
	Released bool      `json:"released"`
}

// Words is what was recorded and what to do next.
func (r *Recorded) Words() string {
	return fmt.Sprintf("Recorded %s's exception for %s on release %s. %s", r.Recorded.By, r.Recorded.Check, r.Recorded.ReleaseID, r.Next)
}

// RecordException records a person's exception for one check at the snapshot's commit. Only on their explicit word in
// conversation; --by is their role, never their name.
func RecordException(project, releaseID, checkID, by, reason string, now time.Time) (*Recorded, error) {
	shown, err := Show(project, releaseID)
	if err != nil {
		return nil, err
	}
	if !roleRE.MatchString(by) {
		return nil, refusal.New("bad-role", "--by names a role, such as release-manager or security-lead: lowercase letters, digits and '-', never a person's name or address.").
			Then("Run it again with the person's role after --by.")
	}
	reason = strings.Join(strings.Fields(reason), " ")
	if len(reason) < 10 {
		return nil, refusal.New("no-reason", "--reason must say why this exception is acceptable.").Then("Run it again with the person's reason, in their words.")
	}
	var target *Check
	for _, c := range shown.Readiness.Checks {
		if c.ID == checkID {
			target = c
		}
	}
	if target == nil {
		return nil, refuse("no-such-check", "Release %s has no check '%s'.", releaseID, checkID).
			Then("Run mach release show " + releaseID + " for its checks.")
	}
	if target.Status == "pass" {
		return nil, refuse("check-passes", "'%s' passes; there is nothing to except.", checkID).Then("Choose a check that did not pass.")
	}
	item := Exception{ReleaseID: releaseID, Check: checkID, Commit: shown.Readiness.Release.Commit, By: by, Reason: reason, RecordedAt: stamp(now),
		RecordedBy: "an agent, on a person's explicit instruction in conversation"}
	path := filepath.Join(home(project), releaseID, "exceptions.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := store.Append(path, item); err != nil {
		return nil, fmt.Errorf("recording the exception for %s: %w", releaseID, err)
	}
	return &Recorded{Recorded: item, Next: fmt.Sprintf("Run release qualify again for %s; the exception applies only at commit %s.", releaseID,
		short(item.Commit))}, nil
}
