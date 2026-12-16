package shape

import (
	"flag"
	"path/filepath"
	"strings"

	"mach/internal/cli"
	briefside "mach/internal/studio/brief"
	"mach/internal/studio/shape/tracker"
)

// Commands are this package's verbs of `mach studio`, not wrapped in a group: the lead puts them under `mach studio`
// beside the product memory's and the projects' verbs. gh is the GitHub to use; nil for the real one (gh).
//
//	idea add|list|faults|show|stage|lookups|publish|renumber|size   brief check|show   case check|show
//	verdict record   lookback record
//	slice ready|reopen|take|move|renumber   epic renumber|split   acceptance record
//	reconcile   refresh   project close-issue   request list|show|pick|link|met   replaced list|restore
//
// Each group holds only this package's verbs; internal/studio merges groups of the same name (slice, epic, project)
// with the other packages' verbs. Jira links and publishing the principles are the brief side's verbs.
func Commands(needs Needs, gh tracker.GitHub) []*cli.Command {
	type appFlag struct{ app *bool }
	withApp := func(more func(fs *flag.FlagSet) any) func(fs *flag.FlagSet) any {
		return func(fs *flag.FlagSet) any {
			app := fs.Bool("app", false, "word the answer for the local web app: no terminal commands")
			var extra any
			if more != nil {
				extra = more(fs)
			}
			return [2]any{appFlag{app}, extra}
		}
	}
	open := func(c *cli.Call) *Studio {
		pair, _ := c.Flags.([2]any)
		app := false
		if a, ok := pair[0].(appFlag); ok && a.app != nil {
			app = *a.app
		}
		return Open(c, needs, gh, app)
	}
	extra := func(c *cli.Call) any {
		pair, _ := c.Flags.([2]any)
		return pair[1]
	}
	str := func(fs *flag.FlagSet, name, usage string) *string { return fs.String(name, "", usage) }
	need := func(c *cli.Call, n int) error {
		if len(c.Args) < n {
			return cli.Usagef("this command takes %d argument(s)", n)
		}
		return nil
	}
	cmd := func(name, args, summary string, flags func(fs *flag.FlagSet) any, run func(c *cli.Call) (any, error)) *cli.Command {
		return &cli.Command{Name: name, Args: args, Summary: summary, Flags: withApp(flags), Run: run}
	}
	byID := func(name, summary string, do func(s *Studio, c *cli.Call, id string) (any, error)) *cli.Command {
		return cmd(name, "<IDEA-NNN>", summary, nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return do(open(c), c, c.Arg(0))
		})
	}

	type ideaAdd struct{ request, issue, fault *string }
	type lookupsFrom struct{ from *string }
	type verdictFlags struct{ decision, reason *string }
	type lookbackFlags struct{ outcome, assumption, result, note *string }
	type readyFlags struct{ withoutMocks *bool }
	type moveFlags struct {
		before, after *string
		first, last   *bool
		toEpic        *string
	}
	type splitFlags struct {
		title, forWho, demo *string
		criteria, slices    *cli.List
	}
	type acceptFlags struct{ release, commit, decision, readiness *string }
	type assignFlags struct{ to *string }
	type placeholderFlags struct{ fromReserved, confirm *bool }
	type adoptFlags struct{ epic *string }
	type shareFlags struct {
		epic            *string
		dryRun, confirm *bool
	}
	type takeFlags struct{ take *string }
	type pickFlags struct {
		epic, title, id, change, rule *string
		also, small                   *bool
	}

	idea := &cli.Command{Name: "idea", Summary: "Shape: ideas before any epic, explored, briefed, argued and decided by a person", Sub: []*cli.Command{
		cmd("add", "<title>", "add an idea; from a request, an idea-template issue or a fault, its source kept as identifiers only",
			func(fs *flag.FlagSet) any {
				return ideaAdd{str(fs, "from-request", "a request issue the request cache holds"), str(fs, "from-issue", "a request issue filed in the idea template"),
					str(fs, "from-fault", "a self-healing fault ticket's ID")}
			},
			func(c *cli.Call) (any, error) {
				if err := need(c, 1); err != nil {
					return nil, err
				}
				f := extra(c).(ideaAdd)
				set := 0
				for _, v := range []string{*f.request, *f.issue, *f.fault} {
					if v != "" {
						set++
					}
				}
				if set > 1 {
					return nil, cli.Usagef("give at most one of --from-request, --from-issue and --from-fault")
				}
				return open(c).IdeaAdd(c, c.Arg(0), *f.request, *f.issue, *f.fault)
			}),
		cmd("list", "", "the ideas by stage, with the next step for each; changes nothing", nil, func(c *cli.Call) (any, error) {
			b, err := open(c).Board(c)
			if err == nil {
				b["factory_authorized"] = false
			}
			return b, err
		}),
		cmd("faults", "", "the open fault tickets on this computer an idea may start from; changes nothing", nil, func(c *cli.Call) (any, error) { return open(c).Faults() }),
		byID("show", "one idea: its source and lookups fenced as data, the brief's and case's checks, the verdict; changes nothing",
			func(s *Studio, c *cli.Call, id string) (any, error) { return s.IdeaShow(c, id) }),
		cmd("stage", "<IDEA-NNN> exploring", "set a new idea to exploring (the only stage set by hand)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 2); err != nil {
				return nil, err
			}
			if c.Arg(1) != "exploring" {
				return nil, cli.Usagef("the only stage set by hand is exploring")
			}
			return open(c).IdeaStage(c.Arg(0))
		}),
		cmd("lookups", "<IDEA-NNN>", "record what the conversation looked up: shipped rules, similar ideas, principles, policies",
			func(fs *flag.FlagSet) any { return lookupsFrom{str(fs, "from", "a JSON file holding the lookups")} },
			func(c *cli.Call) (any, error) {
				f := extra(c).(lookupsFrom)
				if err := need(c, 1); err != nil || *f.from == "" {
					return nil, cli.Usagef("idea lookups <IDEA-NNN> --from <file>")
				}
				return open(c).IdeaLookups(c, c.Arg(0), *f.from)
			}),
		byID("publish", "save the idea as one GitHub issue, or to the ready folder (only on the product manager's word)",
			func(s *Studio, c *cli.Call, id string) (any, error) { return s.IdeaPublish(c, id) }),
		byID("renumber", "give an idea never saved the next free number", func(s *Studio, c *cli.Call, id string) (any, error) {
			ideas, err := s.Ideas()
			if err != nil {
				return nil, err
			}
			to, also, err := s.RenumberIdea(ideas, id)
			if err != nil {
				return nil, err
			}
			out := Answer{"renumbered": map[string]string{"from": id, "to": to}, "factory_authorized": false}
			if len(also) > 0 {
				out["also_changed"] = also
			}
			return out, nil
		}),
		byID("size", "count what the brief and lookups touch and name the route by the fixed rule (needs a Go for the brief as it is)",
			func(s *Studio, c *cli.Call, id string) (any, error) { return s.IdeaSize(c, id) }),
	}}
	idea.Sub = append(idea.Sub, routeCommands(verbKit{cmd, open, extra})...)
	brief := &cli.Command{Name: "brief", Summary: "Shape: an idea's brief, checked against its grammar", Sub: []*cli.Command{
		byID("check", "check the brief; a text not checked before is its next revision", func(s *Studio, c *cli.Call, id string) (any, error) { return s.BriefCheckCmd(c, id) }),
		byID("show", "the brief, its model and its check; changes nothing", func(s *Studio, c *cli.Call, id string) (any, error) { return s.BriefShow(c, id) }),
	}}
	caseCmd := &cli.Command{Name: "case", Summary: "Shape: the case for an idea and the hard questions", Sub: []*cli.Command{
		byID("show", "the case and its check; changes nothing", func(s *Studio, c *cli.Call, id string) (any, error) { return s.CaseReport(c, id, true) }),
		byID("check", "the case has its sentences, and every hard question is answered or marked not answered; changes nothing",
			func(s *Studio, c *cli.Call, id string) (any, error) { return s.CaseReport(c, id, false) }),
	}}
	verdict := &cli.Command{Name: "verdict", Summary: "Shape: one person's verdict on an idea", Sub: []*cli.Command{
		cmd("record", "<IDEA-NNN>", "record Go, Not now or No with the person's reason (only on their word; MACH never recommends one)",
			func(fs *flag.FlagSet) any {
				return verdictFlags{str(fs, "decision", "go, not-now or no"), str(fs, "reason", "their reason, in their own words")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(verdictFlags)
				if err := need(c, 1); err != nil {
					return nil, err
				}
				if *f.decision != "go" && *f.decision != "not-now" && *f.decision != "no" {
					return nil, cli.Usagef("--decision is go, not-now or no")
				}
				return open(c).VerdictRecord(c, c.Arg(0), *f.decision, *f.reason)
			}),
	}}
	lookback := &cli.Command{Name: "lookback", Summary: "Shape: the product manager's look-back on an idea's outcomes and assumptions", Sub: []*cli.Command{
		cmd("record", "<IDEA-NNN>", "record a result for an outcome or an assumption (only on their word)",
			func(fs *flag.FlagSet) any {
				return lookbackFlags{str(fs, "outcome", "an outcome of the brief, such as O-1"), str(fs, "assumption", "an assumption of the brief, such as A-2"),
					str(fs, "result", "met, not-met, too-early, confirmed, wrong or unknown"), str(fs, "note", "what they saw, in their own words")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(lookbackFlags)
				if err := need(c, 1); err != nil {
					return nil, err
				}
				return open(c).LookbackRecord(c, c.Arg(0), *f.outcome, *f.assumption, *f.result, *f.note)
			}),
	}}
	slice := &cli.Command{Name: "slice", Summary: "handing slices to engineering", Sub: []*cli.Command{
		cmd("ready", "<SLICE-NNN>", "approve the slice and hand it to the builders (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return readyFlags{fs.Bool("without-mocks", false, "mark ready a slice brought in without its design mock pictures, leaving them out")}
			},
			func(c *cli.Call) (any, error) {
				if err := need(c, 1); err != nil {
					return nil, err
				}
				return open(c).SliceReady(c, c.Arg(0), *extra(c).(readyFlags).withoutMocks)
			}),
		cmd("reopen", "<SLICE-NNN>", "take a ready slice back to change it (only on the product manager's word)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).SliceReopen(c, c.Arg(0))
		}),
		cmd("take", "<issue|SLICE-NNN>", "open another product manager's slice from GitHub here (only on the product manager's word)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).TakeSlice(c, c.Arg(0), nil, "", nil, false, false)
		}),
		cmd("move", "<SLICE-NNN>", "set a slice's place in its epic's order, which the builders follow, or move it to another epic with --to-epic (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return moveFlags{str(fs, "before", "the slice it goes before"), str(fs, "after", "the slice it goes after"), fs.Bool("first", false, "first"), fs.Bool("last", false, "last"),
					str(fs, "to-epic", "move it to this epic, in any state (last there, or --before or --after one of its slices)")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(moveFlags)
				n := 0
				for _, set := range []bool{*f.before != "", *f.after != "", *f.first, *f.last} {
					if set {
						n++
					}
				}
				if *f.toEpic != "" {
					if err := need(c, 1); err != nil || n > 1 || *f.first {
						return nil, cli.Usagef("slice move <SLICE-NNN> --to-epic <EPIC-NNN> with at most one of --before, --after, --last")
					}
					return open(c).SliceMoveToEpic(c, c.Arg(0), *f.toEpic, *f.before, *f.after)
				}
				if err := need(c, 1); err != nil || n != 1 {
					return nil, cli.Usagef("slice move <SLICE-NNN> with one of --before, --after, --first, --last, or --to-epic <EPIC-NNN>")
				}
				return open(c).SliceMove(c, c.Arg(0), *f.before, *f.after, *f.first, *f.last)
			}),
		cmd("renumber", "<SLICE-NNN>", "give a draft slice never saved the next free number, moving every reference to it", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).Renumber(c, "slice", c.Arg(0))
		}),
		cmd("assign", "<SLICE-NNN>", "assign a slice to a person by their GitHub login, or to yourself with --to me; one only on this computer is shared first (only on the product manager's word)",
			func(fs *flag.FlagSet) any { return assignFlags{str(fs, "to", "the person's GitHub login, or me")} },
			func(c *cli.Call) (any, error) {
				f := extra(c).(assignFlags)
				if err := need(c, 1); err != nil || strings.TrimSpace(*f.to) == "" {
					return nil, cli.Usagef("slice assign <SLICE-NNN> --to <github login|me>")
				}
				return open(c).SliceAssign(c, c.Arg(0), *f.to)
			}),
		cmd("unassign", "<SLICE-NNN>", "assign a slice to nobody (only on the product manager's word)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).SliceAssign(c, c.Arg(0), "")
		}),
		cmd("placeholder", "", "list the IDs earlier specs reserved that have no slice; with --confirm, make a placeholder slice for each in the epic of the spec that reserved it (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return placeholderFlags{fs.Bool("from-reserved", false, "from the IDs earlier specs reserved"), fs.Bool("confirm", false, "make them")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(placeholderFlags)
				if !*f.fromReserved {
					return nil, cli.Usagef("slice placeholder --from-reserved [--confirm]")
				}
				return open(c).PlaceholdersFromReserved(c, *f.confirm)
			}),
		cmd("adopt", "<SLICE-NNN>", "bring a slice written before Product Studio into the workspace from its spec in the repository, under an epic (only on the product manager's word)",
			func(fs *flag.FlagSet) any { return adoptFlags{str(fs, "epic", "the epic it belongs under")} },
			func(c *cli.Call) (any, error) {
				f := extra(c).(adoptFlags)
				if err := need(c, 1); err != nil || *f.epic == "" {
					return nil, cli.Usagef("slice adopt <SLICE-NNN> --epic <EPIC-NNN>")
				}
				return open(c).SliceAdopt(c, c.Arg(0), *f.epic)
			}),
	}}
	epic := &cli.Command{Name: "epic", Summary: "epics", Sub: []*cli.Command{
		cmd("renumber", "<EPIC-NNN>", "give a draft epic never saved the next free number, moving every reference to it", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).Renumber(c, "epic", c.Arg(0))
		}),
		cmd("split", "<EPIC-NNN>", "add a narrower epic and move the named slices of this one to it, in one act (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				f := splitFlags{title: str(fs, "title", "the new epic's title"), forWho: str(fs, "for", "who sees a difference when the new epic is done, in the product manager's words"),
					demo: str(fs, "demo", "what the product manager would demonstrate when it is done, in their words"), criteria: &cli.List{}, slices: &cli.List{}}
				fs.Var(f.criteria, "criterion", "an acceptance criterion of the new epic; repeat for each")
				fs.Var(f.slices, "slice", "a slice of this epic to move to the new one; repeat for each")
				return f
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(splitFlags)
				if err := need(c, 1); err != nil || strings.TrimSpace(*f.title) == "" || len(*f.slices) == 0 {
					return nil, cli.Usagef("epic split <EPIC-NNN> --title \"...\" --slice <SLICE-NNN> [--slice ...] [--criterion ...] [--for ...] [--demo ...]")
				}
				return open(c).EpicSplit(c, c.Arg(0), briefside.EpicWords{Title: *f.title, Criteria: *f.criteria, For: *f.forWho, Demo: *f.demo}, *f.slices)
			}),
	}}
	acceptance := &cli.Command{Name: "acceptance", Summary: "product's decision on one release of an epic", Sub: []*cli.Command{
		cmd("record", "<EPIC-NNN>", "record accepted or rejected for one release of an epic, on its issue (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return acceptFlags{str(fs, "release", "the release ID engineering qualified"), str(fs, "commit", "the full commit the release was qualified at"),
					str(fs, "decision", "accepted or rejected"), str(fs, "readiness", "the readiness snapshot engineering shared")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(acceptFlags)
				if err := need(c, 1); err != nil || (*f.decision != "accepted" && *f.decision != "rejected") || *f.release == "" || *f.commit == "" {
					return nil, cli.Usagef("acceptance record <EPIC-NNN> --release ID --commit SHA --decision accepted|rejected --readiness FILE")
				}
				return open(c).AcceptanceRecord(c, c.Arg(0), *f.release, *f.commit, *f.decision, *f.readiness)
			}),
	}}
	project := &cli.Command{Name: "project", Summary: "the project", Sub: []*cli.Command{
		cmd("close-issue", "<number>", "close one of this repository's project issues on GitHub, when it has more than one (only on the product manager's word)", nil,
			func(c *cli.Call) (any, error) {
				if err := need(c, 1); err != nil {
					return nil, err
				}
				return open(c).ProjectCloseIssue(c, c.Arg(0))
			}),
	}}
	request := &cli.Command{Name: "request", Summary: "GitHub issues labelled as requests", Sub: []*cli.Command{
		cmd("list", "", "the requests found at the last refresh; changes nothing", nil, func(c *cli.Call) (any, error) { return open(c).RequestList() }),
		cmd("show", "<number>", "one request, its text fenced as data; changes nothing", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).RequestShow(c.Arg(0))
		}),
		cmd("pick", "<number>", "start a slice from a request (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return pickFlags{epic: str(fs, "epic", "the epic"), title: str(fs, "title", "the slice's title"),
					id:     str(fs, "id", "only to pick up an ID an earlier spec reserved"),
					change: str(fs, "change", "with --small: fix (a shipped rule is not holding) or adjustment"),
					rule:   str(fs, "rule", "with --small --change fix: the shipped rule that is not holding, such as SLICE-003/FR-02"),
					also:   fs.Bool("also", false, "kept for 0.38.1's command lines; picking up what someone else has is never refused"),
					small:  fs.Bool("small", false, "a small change: the short interview, the same spec and gates (M18)")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(pickFlags)
				if err := need(c, 1); err != nil || *f.epic == "" || *f.title == "" {
					return nil, cli.Usagef("request pick <number> --epic EPIC-NNN --title \"...\"")
				}
				return open(c).RequestPick(c, c.Arg(0), *f.epic, *f.title, *f.id, *f.small, *f.change, *f.rule)
			}),
		cmd("link", "<number> <SLICE-NNN>", "record that a draft slice also serves a request (only on the product manager's word)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 2); err != nil {
				return nil, err
			}
			return open(c).RequestLink(c, c.Arg(0), c.Arg(1))
		}),
		cmd("met", "<number>", "close the request's issue as completed (only on the product manager's word)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).RequestMet(c, c.Arg(0))
		}),
	}}
	replacedCmd := &cli.Command{Name: "replaced", Summary: "versions your acts replaced, kept so you can get them back", Sub: []*cli.Command{
		cmd("list", "", "every kept version, newest first (reads only)", nil, func(c *cli.Call) (any, error) { return open(c).ReplacedList(), nil }),
		cmd("restore", "<name>", "put one kept version back; what is there now is kept first (only on the product manager's word)", nil, func(c *cli.Call) (any, error) {
			if err := need(c, 1); err != nil {
				return nil, err
			}
			return open(c).ReplacedRestore(c, c.Arg(0))
		}),
	}}
	type exportFlags struct{ epic, state, out, flavour *string }
	type keysFlags struct{ dryRun *bool }
	jira := &cli.Command{Name: "jira", Summary: "a CSV file to import into Jira, and the Jira keys back; MACH never calls Jira", Sub: []*cli.Command{
		cmd("export", "", "write a CSV file of epics and slices for Jira's importer, with a README (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return exportFlags{str(fs, "epic", "only this epic and its slices"), fs.String("state", "ready", "ready (default): slices marked ready or further; all: drafts too"),
					str(fs, "out", "the folder to write into: inside Product Studio's own folder, or outside the repository"),
					fs.String("flavour", "cloud", "the Jira the file is for: cloud (default) or data-center")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(exportFlags)
				if (*f.state != "ready" && *f.state != "all") || (*f.flavour != "cloud" && *f.flavour != "data-center") {
					return nil, cli.Usagef("--state is ready or all; --flavour is cloud or data-center")
				}
				return open(c).JiraExport(*f.epic, *f.state, *f.out, *f.flavour, c.Dir)
			}),
		cmd("keys", "<csv file>", "record the Jira keys from a CSV exported from Jira after the import (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return keysFlags{fs.Bool("dry-run", false, "say what would be linked; change nothing")}
			},
			func(c *cli.Call) (any, error) {
				if err := need(c, 1); err != nil {
					return nil, err
				}
				file := c.Arg(0)
				if !filepath.IsAbs(file) {
					file = filepath.Join(c.Dir, file)
				}
				return open(c).JiraKeys(c, file, *extra(c).(keysFlags).dryRun)
			}),
	}}
	return []*cli.Command{
		idea, brief, caseCmd, verdict, lookback, slice, epic, acceptance, project, request, replacedCmd, jira,
		cmd("reconcile", "<SLICE-ID|EPIC-ID|project|principles|needs>", "choose yours or theirs for something someone else changed on GitHub",
			func(fs *flag.FlagSet) any { return takeFlags{str(fs, "take", "mine or theirs")} },
			func(c *cli.Call) (any, error) {
				if err := need(c, 1); err != nil {
					return nil, err
				}
				return open(c).Reconcile(c, c.Arg(0), *extra(c).(takeFlags).take)
			}),
		cmd("refresh", "", "read the project, epics and slices on GitHub, and the requests; drafts are never lost", nil,
			func(c *cli.Call) (any, error) { return open(c).Refresh(c) }),
		cmd("share", "[<SLICE-NNN>]", "share the plan with your team on GitHub before anything is ready: the whole plan, one epic (--epic) or one slice (only on the product manager's word)",
			func(fs *flag.FlagSet) any {
				return shareFlags{str(fs, "epic", "share one epic and its slices"), fs.Bool("dry-run", false, "say what would be written; write nothing"),
					fs.Bool("confirm", false, "share even when it makes more than 20 issues")}
			},
			func(c *cli.Call) (any, error) {
				f := extra(c).(shareFlags)
				scope := shareScope{kind: "plan"}
				switch {
				case len(c.Args) > 1 || (len(c.Args) == 1 && *f.epic != ""):
					return nil, cli.Usagef("share [<SLICE-NNN> | --epic <EPIC-NNN>] [--dry-run] [--confirm]")
				case len(c.Args) == 1:
					if !sliceIDRE.MatchString(c.Arg(0)) {
						return nil, cli.Usagef("share takes a slice ID, such as SLICE-004")
					}
					scope = shareScope{kind: "slice", id: c.Arg(0)}
				case *f.epic != "":
					if !epicIDRE.MatchString(*f.epic) {
						return nil, cli.Usagef("--epic takes an epic ID, such as EPIC-002")
					}
					scope = shareScope{kind: "epic", id: *f.epic}
				}
				return open(c).Share(c, scope, *f.dryRun, *f.confirm)
			}),
		cmd("unshare", "<SLICE-NNN>", "take a shared draft off GitHub; it stays on this computer (only on the product manager's word)", nil,
			func(c *cli.Call) (any, error) {
				if err := need(c, 1); err != nil {
					return nil, err
				}
				return open(c).Unshare(c, c.Arg(0))
			}),
	}
}
