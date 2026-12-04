package issues

import (
	"flag"
	"io"
	"os"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Commands is the ticket station's command line, `mach ticket <verb> ...`.
func Commands() []*cli.Command { return New().Commands() }

// Commands is the station's command tree, built with its Needs and limits.
func (s *Station) Commands() []*cli.Command {
	return []*cli.Command{{Name: "ticket", Summary: "read and update tickets in any tracker, and turn telemetry and scans into tickets", Sub: []*cli.Command{
		s.cmd("view", "fetch a ticket and keep it in .factory/inbox", "<ticket>", nil, s.runView),
		hide(s.cmd("fetch", "the same as view", "<ticket>", nil, s.runView)),
		s.cmd("save", "store a ticket you normalised; reads JSON from standard input", "<ticket>", nil, s.runSave),
		s.cmd("list", "list open tickets", "", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.label, "label", "", "only tickets with this label")
			fs.BoolVar(&f.all, "all", false, "local tickets: include closed ones")
		}, s.runList),
		s.cmd("create", "file a new ticket", "", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.title, "title", "", "the ticket's title (required)")
			fs.StringVar(&f.body, "body", "", "the ticket's text, or - to read it from standard input")
			fs.Var(&f.labels, "label", "a label (may be given more than once)")
		}, s.runCreate),
		s.cmd("update", "change a ticket's state or labels, or add a comment", "<ticket>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.state, "state", "", "open, in_progress, needs_review, blocked or closed")
			fs.Var(&f.labels, "label", "a label to add (may be given more than once)")
			fs.Var(&f.remove, "remove-label", "a label to remove (may be given more than once)")
			fs.StringVar(&f.comment, "comment", "", "a comment, or - to read it from standard input")
		}, s.runUpdate),
		s.cmd("comment", "add a comment", "<ticket>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.body, "body", "", "the comment, or - to read it from standard input (required)")
		}, s.runComment),
		s.cmd("ingest-telemetry", "turn a crash, alert or failed build into an AUTO- ticket", "[<source>] <payload-file>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.commit, "commit", "", "the commit the failing build ran on (CI logs)")
			fs.BoolVar(&f.noSync, "no-sync", false, "write the inbox files only; do not file a ticket in the tracker")
			fs.BoolVar(&f.allowDuplicate, "allow-duplicate", false, "create a ticket even if the same fault already has an open one")
		}, s.runIngestTelemetry),
		s.cmd("ingest-scan", "turn each security finding in a SARIF or CSV export into one ticket", "<file>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.source, "source", "", "the scanner's name for the label and fingerprint (default: the SARIF tool's name)")
			fs.StringVar(&f.format, "format", "", "sarif or csv (default: from the file's name, else its first character)")
			fs.StringVar(&f.minSeverity, "min-severity", "", "file findings at or above this: info, low, medium, high or critical (default medium)")
			fs.BoolVar(&f.dryRun, "dry-run", false, "list what would be filed; write nothing")
			fs.BoolVar(&f.noSync, "no-sync", false, "write the inbox files only; do not file a ticket in the tracker")
		}, s.runIngestScan),
		s.cmd("scan-dismiss", "a person's dismissal of one scan finding: it is not ticketed again", "<fingerprint>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.reason, "reason", "", "the person's reason, in their words (required)")
			fs.StringVar(&f.by, "by", "", "the role of the person who decided, such as security-lead")
		}, s.runScanDismiss),
		s.cmd("request-check", "read only: who filed GitHub issue N and who applied the request label", "<number>", nil, s.runRequestCheck),
		s.cmd("slice-list", "read only: the open slice issues marked ready or taken", "", nil, s.runSliceList),
		s.cmd("slice-ids", "read only: the slice IDs every slice issue holds, open or closed", "", nil, s.runSliceIDs),
		s.cmd("slice-check", "read only: whether slice issue N counts, with its why and spec when it does", "<number>", func(fs *flag.FlagSet, f *flags) {
			fs.BoolVar(&f.taken, "taken", false, "a slice the builders took: mach:building in place of mach:ready")
		}, s.runSliceCheck),
		s.cmd("epic-check", "read only: an epic's slices in order, and product's decisions on one release of it", "<number>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.release, "release", "", "the release")
			fs.StringVar(&f.commit, "commit", "", "the release's commit, in full")
		}, s.runEpicCheck),
		s.cmd("principles-check", "read only: the product principles on the project's issue, and whether they count", "[<number>]", nil, s.runPrinciplesCheck),
		s.cmd("slice-status", "a status label, comment or close on a slice's own issue", "<number>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.repository, "repository", "", "OWNER/REPO: the origin remote's repository (required)")
			fs.StringVar(&f.moment, "moment", "", "building, question, shipped, blocked or changed (required)")
			fs.Var(&f.refs, "ref", "an identifier for the comment, such as SLICE-001@r2 (may be given more than once)")
			fs.StringVar(&f.nonce, "nonce", "", "the intake ledger's marker nonce (required)")
			fs.StringVar(&f.questionFile, "question-file", "", "for the question moment: the contract engineer's question")
		}, s.runSliceStatus),
		s.cmd("slice-claim", "claim slice issue N for this Factory, or withdraw a claim", "<number>", func(fs *flag.FlagSet, f *flags) {
			f.claimFlags(fs)
			fs.StringVar(&f.withdraw, "withdraw", "", "withdraw this Factory's claim --comment-id: lost or stopped")
			fs.Int64Var(&f.commentID, "comment-id", 0, "the claim comment to withdraw")
			fs.BoolVar(&f.takeOver, "take-over", false, "on a person's explicit word: take the slice over from the Factory that holds it")
		}, s.runSliceClaim),
		s.cmd("slice-alive", "post a sign of life for this Factory's claim when its work moved and one is due", "<number>", func(fs *flag.FlagSet, f *flags) {
			f.claimFlags(fs)
			fs.StringVar(&f.movedAt, "moved-at", "", "when the slice's work last moved on this machine (UTC, YYYY-MM-DDTHH:MM:SSZ) (required)")
			fs.StringVar(&f.dueBefore, "due-before", "", "post only when the claim's last activity and last sign of life are before this time (required)")
		}, s.runSliceAlive),
		s.cmd("epic-view", "create or replace the one comment on an epic's issue holding how it works today", "<number>", func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&f.repository, "repository", "", "OWNER/REPO: the origin remote's repository (required)")
			fs.StringVar(&f.epicID, "epic-id", "", "the epic, EPIC-NNN (required)")
			fs.StringVar(&f.commit, "commit", "", "the integration branch's commit the view describes (required)")
			fs.StringVar(&f.viewFile, "view-file", "", "the epic's view as the run skill compiled it, in Markdown (required)")
		}, s.runEpicView),
	}}}
}

// flags are every flag of the station's commands; each command declares the ones it takes.
type flags struct {
	provider                              string
	label, title, body, state, comment    string
	labels, remove, refs                  cli.List
	all, noSync, allowDuplicate, dryRun   bool
	commit, source, format, minSeverity   string
	reason, by                            string
	taken, takeOver                       bool
	release, repository, moment, nonce    string
	questionFile, sliceID, token          string
	revision                              int
	withdraw, staleBefore, branchActiveAt string
	commentID                             int64
	movedAt, dueBefore, epicID, viewFile  string
}

func (f *flags) claimFlags(fs *flag.FlagSet) {
	fs.StringVar(&f.repository, "repository", "", "OWNER/REPO: the origin remote's repository (required)")
	fs.StringVar(&f.sliceID, "slice", "", "the slice, SLICE-NNN (required)")
	fs.IntVar(&f.revision, "revision", 0, "the slice's revision (required)")
	fs.StringVar(&f.token, "token", "", "this Factory's claim token for the slice, 16 hexadecimal characters (required)")
	fs.StringVar(&f.staleBefore, "stale-before", "", "a claim with no activity since this time (UTC) is stale and holds nothing")
	fs.StringVar(&f.branchActiveAt, "branch-active-at", "", "the slice branch's last commit time on GitHub, as activity of the claim that holds it")
}

func hide(c *cli.Command) *cli.Command { c.Hidden = true; return c }

func (s *Station) cmd(name, summary, args string, declare func(*flag.FlagSet, *flags), run func(*cli.Call, *Tracker, *flags) (any, error)) *cli.Command {
	return &cli.Command{Name: name, Summary: summary, Args: args,
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{}
			fs.StringVar(&f.provider, "provider", "", "the tracker to use instead of the project's setting: "+strings.Join(Providers, ", "))
			if declare != nil {
				declare(fs, f)
			}
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*flags)
			if f.provider != "" && !contains(Providers, f.provider) {
				return nil, cli.Usagef("--provider is one of: %s", strings.Join(Providers, ", "))
			}
			t, err := s.OpenCall(c, f.provider)
			if err != nil {
				return nil, err
			}
			answer, err := run(c, t, f)
			if note := KeepRecords(c, c.Project); note != "" {
				c.Out.Note("%s", note)
			}
			return answer, err
		}}
}

// text is a flag's text, or standard input when it is "-".
func text(c *cli.Call, value string) (string, error) {
	if value != "-" {
		return value, nil
	}
	data, err := io.ReadAll(c.Stdin)
	return string(data), err
}

func (s *Station) runView(c *cli.Call, t *Tracker, f *flags) (any, error) {
	if c.Arg(0) == "" {
		return nil, cli.Usagef("name the ticket to view")
	}
	return t.View(c.Arg(0))
}

func (s *Station) runSave(c *cli.Call, t *Tracker, f *flags) (any, error) {
	id, err := checkID(c.Arg(0))
	if err != nil {
		return nil, err
	}
	input, err := io.ReadAll(c.Stdin)
	if err != nil {
		return nil, err
	}
	return t.Save(id, input)
}

// Save stores a ticket the calling agent normalised from a tracker's raw output: one JSON object with title, body,
// labels, state, and optionally url, epic, parent, goal, reporter and acceptance_criteria.
func (t *Tracker) Save(id string, input []byte) (Viewed, error) {
	data, ok := rules.ParseRaw(input)
	if !ok {
		return Viewed{}, refusal.New("bad-input", "Expected one JSON object on standard input.").Then("Pipe the normalised ticket as one JSON object.")
	}
	title, _ := data.Str("title")
	if strings.TrimSpace(title) == "" {
		return Viewed{}, refusal.New("bad-input", "The JSON needs a non-empty string 'title'.").Then("Add the ticket's title.")
	}
	labels := []string{}
	if v, has := data["labels"]; has && rules.Kind(v) != 'n' {
		arr := rules.Array(v)
		if arr == nil && rules.Kind(v) != '[' {
			return Viewed{}, refusal.New("bad-input", "'labels' must be a list of strings.").Then("Fix the labels.")
		}
		for _, item := range arr {
			s, ok := rules.String(item)
			if !ok {
				return Viewed{}, refusal.New("bad-input", "'labels' must be a list of strings.").Then("Fix the labels.")
			}
			labels = append(labels, s)
		}
	}
	state := data.S("state")
	if state == "" {
		state = "open"
	}
	if !contains(States, state) {
		return Viewed{}, refusal.Newf("bad-input", "'state' must be one of: %s.", strings.Join(States, ", ")).Then("Map the tracker's status to one of them.")
	}
	ticket := t.normalized(id, t.Provider, title, data.S("body"), labels, state)
	ticket.URL, ticket.Epic, ticket.Parent, ticket.Goal, ticket.Reporter = data.S("url"), data.S("epic"), data.S("parent"), data.S("goal"), data.S("reporter")
	if arr := data.Arr("acceptance_criteria"); len(arr) > 0 {
		var given []string
		for _, item := range arr {
			if s, ok := rules.String(item); ok {
				given = append(given, s)
			} else {
				given = nil
				break
			}
		}
		if len(given) > 0 {
			ticket.AcceptanceCriteria = given
		}
	}
	if isFile(t.inbox(id + ".raw")) {
		path := ".factory/inbox/" + id + ".raw"
		ticket.RawPayloadPath = &path
	}
	path, err := t.writeInbox(ticket, nil)
	if err != nil {
		return Viewed{}, err
	}
	return Viewed{Ticket: *ticket, InboxPath: path}, nil
}

// Listed is one ticket in a list.
type Listed struct {
	TicketID string   `json:"ticket_id"`
	Title    string   `json:"title"`
	State    string   `json:"state"`
	Labels   []string `json:"labels"`
}

// RawList is a tracker's own list, for a tracker MACH cannot read itself.
type RawList struct {
	Output string `json:"output"`
}

func (r RawList) Words() string { return r.Output }

func (s *Station) runList(c *cli.Call, t *Tracker, f *flags) (any, error) {
	return t.List(f.label, f.all)
}

// List lists open tickets (all of them, closed included, with all, for local tickets), optionally with one label.
func (t *Tracker) List(label string, all bool) (any, error) {
	if t.Provider == "local" {
		tickets := []Listed{}
		entries, _ := readDirSorted(t.factory("tickets"))
		for _, name := range entries {
			id, ok := strings.CutSuffix(name, ".md")
			if !ok {
				continue
			}
			ticket, _, err := t.localTicket(id)
			if err != nil {
				continue
			}
			if (all || ticket.State != "closed") && (label == "" || contains(ticket.Labels, label)) {
				tickets = append(tickets, Listed{TicketID: ticket.TicketID, Title: ticket.Title, State: ticket.State, Labels: ticket.Labels})
			}
		}
		return tickets, nil
	}
	argv, err := t.argv("list", nil)
	if err != nil {
		return nil, err
	}
	if label != "" {
		extra, err := t.template("list_label")
		if err != nil {
			return nil, err
		}
		if extra == nil {
			return nil, refusal.Newf("no-command", "The %s provider cannot filter by label by default.", t.Provider).Then("Set tickets.commands.list_label in .factory/config.json.")
		}
		for _, part := range extra {
			argv = append(argv, fill(part, map[string]string{"label": label}))
		}
	}
	out, err := t.run(argv)
	if err != nil {
		return nil, err
	}
	out = stripANSI(out)
	if t.Provider != "github" {
		return RawList{Output: strings.TrimRight(out, " \n\t")}, nil
	}
	tickets := []Listed{}
	for _, item := range rules.Array([]byte(out)) {
		r := rules.Object(item)
		number, _ := r.Int("number")
		labels := labelNames(r)
		tickets = append(tickets, Listed{TicketID: itoa64(number), Title: r.S("title"), State: githubState(r.S("state"), labels), Labels: withoutStateLabels(labels)})
	}
	return tickets, nil
}

func (s *Station) runCreate(c *cli.Call, t *Tracker, f *flags) (any, error) {
	if f.title == "" {
		return nil, cli.Usagef("--title is required")
	}
	body, err := text(c, f.body)
	if err != nil {
		return nil, err
	}
	return t.Create(f.title, body, f.labels, "")
}

func (s *Station) runUpdate(c *cli.Call, t *Tracker, f *flags) (any, error) {
	if c.Arg(0) == "" {
		return nil, cli.Usagef("name the ticket to update")
	}
	comment, err := text(c, f.comment)
	if err != nil {
		return nil, err
	}
	return t.Update(c.Arg(0), Change{State: f.state, Add: f.labels, Remove: f.remove, Comment: comment})
}

func (s *Station) runComment(c *cli.Call, t *Tracker, f *flags) (any, error) {
	if c.Arg(0) == "" || f.body == "" {
		return nil, cli.Usagef("name the ticket, and give the comment with --body")
	}
	body, err := text(c, f.body)
	if err != nil {
		return nil, err
	}
	return t.Update(c.Arg(0), Change{Comment: body})
}

func writeText(path, text string) error { return store.WriteFile(path, []byte(text), 0o644) }

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func itoa(n int) string { return strconv.Itoa(n) }

// readDirSorted is the names in a folder, sorted; none when it is not there.
func readDirSorted(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, err
}
