package work

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
)

const excludeLine = ".factory/worktrees/"

var autoTicketRE = regexp.MustCompile(`^AUTO-`) // a fault ticket, groomed headless: never a small change

// TicketFiles is where a ticket's own words are: its inbox record, a seeded intent and its local Markdown ticket.
type TicketFiles struct {
	InboxJSON    *string `json:"inbox_json"`
	SeededIntent *string `json:"seeded_intent"`
	LocalTicket  *string `json:"local_ticket"`
}

func ticketFiles(project, id string) TicketFiles {
	f := store.In(project).Factory()
	found := func(path string) *string {
		if isFile(path) {
			return &path
		}
		return nil
	}
	return TicketFiles{found(filepath.Join(f, "inbox", id+".json")), found(filepath.Join(f, "inbox", id+"-intent.md")),
		found(filepath.Join(f, "tickets", id+".md"))}
}

// Labels is the ticket's labels, from its inbox record and its local Markdown ticket.
func Labels(project, id string) []string {
	var labels []string
	var inbox struct {
		Labels []any `json:"labels"`
	}
	if store.Read(filepath.Join(store.In(project).Factory(), "inbox", id+".json"), &inbox) == nil {
		for _, l := range inbox.Labels {
			labels = append(labels, fmt.Sprint(l))
		}
	}
	if text, err := readText(filepath.Join(store.In(project).Factory(), "tickets", id+".md")); err == nil {
		if front := frontMatterRE.FindStringSubmatch(text); front != nil {
			if line := labelsLineRE.FindStringSubmatch(front[1]); line != nil {
				labels = append(labels, labelWords(line[1])...)
			}
		}
	}
	return labels
}

var (
	frontMatterRE = regexp.MustCompile(`(?s)^---\n(.*?)\n---`)
	labelsLineRE  = regexp.MustCompile(`(?m)^labels:\s*(.*)$`)
	labelWordRE   = regexp.MustCompile(`"([^"]*)"|([^\s,\[\]"]+)`)
)

func labelWords(s string) []string {
	var out []string
	for _, m := range labelWordRE.FindAllStringSubmatch(s, -1) {
		if m[1] != "" || strings.HasPrefix(m[0], `"`) {
			out = append(out, m[1])
		} else {
			out = append(out, m[2])
		}
	}
	return out
}

// describe is a ticket's record with where its files are, as open and status answer it.
func (s *station) describe(t *Ticket, c *Cell) map[string]any {
	info := asMap(c)
	work := t.Work(c)
	info["project"] = t.Project
	info["cell_dir"] = t.Dir
	info["workdir"] = work
	info["specs_dir"] = filepath.Join(work, "specs", "slices")
	info["intent_path"] = t.Path("intent.md")
	info["plan_path"] = t.Path("plan.md")
	info["spec_copy_path"] = t.Path("spec.md")
	info["spec_json_path"] = t.Path("spec.json")
	info["ticket"] = ticketFiles(t.Project, t.ID)
	if c.Kind == KindSmall {
		info["small_change"] = smallView(t, c)
	}
	if len(c.AmendmentsInForce()) > 0 {
		info["spec_label"] = c.SpecLabel()
	}
	return info
}

// smallView is what open and status say of a small change: which interview to follow, the limits, each rule's sentence.
func smallView(t *Ticket, c *Cell) map[string]any {
	cfg, err := t.Config()
	limits, notes := defaultLimits, []string(nil)
	if err == nil {
		limits, notes = SmallLimits(cfg)
	}
	from := ""
	if c.Small != nil {
		from = c.Small.From
	}
	view := map[string]any{"kind": KindSmall, "from": Str(from), "light_path": c.OnLightPath(), "widened": c.Widened,
		"limits": map[string]int{"requirements": limits.Requirements, "scenarios": limits.Scenarios, "questions": limits.Questions,
			"changed_shipped_rules": limits.ChangedShippedRules}}
	if len(notes) > 0 {
		view["settings_notes"] = notes
	}
	if c.OnLightPath() {
		rules := map[string]string{}
		for _, r := range append(append([]string{}, SpecRules...), "questions") {
			rules[r] = SmallSentenceOf(r, limits)
		}
		view["method"] = "references/small-change.md"
		view["rules"] = rules
		view["note"] = fmt.Sprintf("A small change: follow the short interview in small-change.md. Ask at most %d yes-or-no questions. "+
			"When an answer or a check shows it is not small, it becomes a full slice: never trim the change to keep it small.", limits.Questions)
	} else {
		reason := ""
		if c.Widened != nil {
			reason = c.Widened.Reason
		}
		view["method"] = "references/interview-method.md"
		view["note"] = "This small change is a full slice now: " + reason + " The interview carries on in full, with every answer kept."
	}
	return view
}

// openSmall decides whether a ticket being opened is a small change: on the engineer's word (--small) or the ticket's
// small-change label, while its spec is still to be written. Returns a note when the word could not be taken.
func openSmall(t *Ticket, c *Cell, small, headless bool) string {
	if headless || autoTicketRE.MatchString(t.ID) || c.FromStudio() || c.Kind != "" {
		return ""
	}
	source := ""
	if small {
		source = "engineer"
	} else if contains(Labels(t.Project, t.ID), SmallLabel) {
		source = "label"
	}
	if source == "" {
		return ""
	}
	if !c.Stage.In(Grooming...) {
		if small {
			return fmt.Sprintf("%s has left grooming ('%s'), so it is not taken as a small change.", t.ID, c.Stage)
		}
		return ""
	}
	c.Kind, c.Small = KindSmall, &Small{From: source}
	return ""
}

func (s *station) open() verb {
	return verb{name: "open", args: "<ticket>", ticket: true, summary: "make the ticket's folder and working copy, or show it if it exists",
		flags: flagSet("title", "the ticket's title", "headless!", "no person is answering questions",
			"small!", "a small change, on the engineer's word: the short interview, the same spec and gates",
			"branch", "intake's: the branch, feature/<ticket>-<name>, for a slice taken over from another Factory"),
		run: s.runOpen}
}

func (s *station) runOpen(c *cli.Call) (any, error) {
	f := fl(c)
	t, err := At(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	headless, small := f.bool("headless"), f.bool("small")
	if small && (headless || autoTicketRE.MatchString(t.ID)) {
		return nil, refusal.New("small-not-allowed", "Headless grooming, and a fault ticket (AUTO-), is never a small change: it is groomed with the full method.")
	}
	mode := "interactive"
	if headless {
		mode = "headless"
	}
	if t.Started() {
		note := ""
		cell, err := t.Update(func(cell *Cell) error {
			was := cell.Kind
			note = openSmall(t, cell, small, headless)
			if cell.Mode == mode && cell.Kind == was {
				return errUnchanged // a person may resume a ticket that was groomed headless
			}
			cell.Mode = mode
			return nil
		})
		if errors.Is(err, errUnchanged) {
			cell, err = t.Cell()
		}
		if err != nil {
			return nil, err
		}
		if cell.Stage.In(Grooming...) { // grooming resumes; a session already under way is the same visit
			t.Log().Enter("groom", map[string]any{"stage": cell.Stage, "mode": mode, "resumed": true})
		}
		info := s.describe(t, cell)
		if note != "" {
			info["small_note"] = note
		}
		return answer(info), nil
	}

	branch := "feature/" + t.ID
	if given := f.str("branch"); given != "" {
		if !regexp.MustCompile(`^feature/` + regexp.QuoteMeta(t.ID) + `-[a-z0-9][a-z0-9-]{0,38}$`).MatchString(given) {
			return nil, refusal.Newf("bad-branch", "--branch must be feature/%s-<a short lowercase name>, not '%s'. Nothing was opened.", t.ID, given)
		}
		branch = given
	}
	fresh, hadEvidence := !exists(t.Dir), exists(t.Path("evidence"))
	isolation, note, checkout, notice := "none", "", "", ""
	repo := gitx.At(c.Project)
	inside, err := repo.Run(c, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return nil, err
	}
	switch {
	case !inside.OK() && gitAbove(c.Project):
		// Git is here but refused to answer (an ownership rule, a broken repository): never taken for "no Git".
		said := Cut(strings.TrimSpace(inside.Stderr), 300)
		if said == "" {
			said = "it gave no reason"
		}
		return nil, refusal.Newf("git-unreadable", "%s was not opened, and no work happens in the project root instead. Git could not read this repository: %s.", t.ID, said).
			Then("Fix what Git reports, then run this again.")
	case !inside.OK():
		note = "The project is not a git repository, so the ticket is worked on in the project root."
	case repo.Head(c) == "":
		note = "The repository has no commits yet, so the ticket is worked on in the project root. Commit once so each ticket gets a checkout of its own."
	default:
		ensureIgnored(c, c.Project)
		if err := os.MkdirAll(t.Path("evidence"), 0o755); err != nil {
			return nil, err
		}
		if s.n.CreateCheckout == nil {
			return nil, NotJoinedIn("the working copies")
		}
		made, err := s.n.CreateCheckout(c, c.Project, t.Path("repo"), branch, c.Now())
		checkout, notice = made.Checkout, made.Notice
		if err != nil {
			if fresh {
				os.RemoveAll(t.Dir)
			} else if !hadEvidence {
				os.RemoveAll(t.Path("evidence"))
			}
			return nil, refusal.Newf("open-failed", "%s was not opened, and no work happens in the project root instead. %v", t.ID, err)
		}
		isolation = "worktree"
	}
	if err := os.MkdirAll(t.Path("evidence"), 0o755); err != nil {
		return nil, err
	}
	cell := &Cell{TicketID: t.ID, Title: f.str("title"), Mode: mode, Stage: Interview, Isolation: isolation, Contracts: []string{},
		CreatedAt: t.Env.stamp(), Checkout: checkout, Note: note}
	if isolation == "worktree" {
		cell.Branch = &branch
	}
	openSmall(t, cell, small, headless)
	if err := t.create(cell); err != nil {
		return nil, err
	}
	t.Log().Enter("groom", map[string]any{"stage": Interview, "mode": mode, "isolation": isolation})
	if err := os.MkdirAll(filepath.Join(t.Work(cell), "specs", "slices"), 0o755); err != nil {
		return nil, err
	}
	info := s.describe(t, cell)
	if notice != "" {
		info["checkout_notice"] = notice
	}
	return answer(info), nil
}

// gitAbove reports whether a .git is at or above dir.
func gitAbove(dir string) bool {
	for folder := dir; ; folder = filepath.Dir(folder) {
		if exists(filepath.Join(folder, ".git")) {
			return true
		}
		if filepath.Dir(folder) == folder {
			return false
		}
	}
}

// ensureIgnored keeps tickets' folders out of the project's own `git status` without editing the project's files.
func ensureIgnored(ctx cliContext, project string) {
	repo := gitx.At(project)
	if repo.Has(ctx, "check-ignore", "-q", ".factory/worktrees/probe") {
		return
	}
	common, err := repo.Common(ctx)
	if err != nil {
		return
	}
	exclude := filepath.Join(common, "info", "exclude")
	existing, _ := os.ReadFile(exclude)
	for _, line := range strings.Split(string(existing), "\n") {
		if line == excludeLine {
			return
		}
	}
	text := string(existing)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_ = store.WriteFile(exclude, []byte(text+excludeLine+"\n"), 0o644)
}

func (s *station) widen() verb {
	return verb{name: "widen", args: "<ticket>", ticket: true, changes: true,
		summary: "make a small change a full slice while its spec is written, so the interview carries on in full",
		flags:   flagSet("why", "the engineer's reason, in their words", "by-rule", "the rule of a small change an answer showed does not hold"),
		run: func(c *cli.Call) (any, error) {
			f := fl(c)
			if (f.str("why") == "") == (f.str("by-rule") == "") {
				return nil, cli.Usagef("give one of --why or --by-rule")
			}
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			cfg, err := t.Config()
			if err != nil {
				return nil, err
			}
			limits, _ := SmallLimits(cfg)
			cell, err := t.Update(func(cell *Cell) error {
				switch {
				case cell.Kind != KindSmall:
					return refusal.Newf("not-small", "%s is not a small change, so its interview is already the full one.", t.ID)
				case cell.Widened != nil:
					return refusal.Newf("already-widened", "%s is already a full slice (%s): %s", t.ID, cell.Widened.At, cell.Widened.Reason)
				case cell.FromStudio():
					return refusal.Newf("from-studio", "%s came from Product Studio: the product manager makes it a full slice there (slice widen).", t.ID)
				case !cell.Stage.In(Grooming...):
					return refusal.Newf("wrong-stage", "A small change is made a full slice by this command while its spec is written (interview or spec-open); "+
						"%s is '%s'. After that, the checks do it themselves.", t.ID, cell.Stage)
				}
				if rule := f.str("by-rule"); rule != "" {
					if !contains(SmallRules, rule) {
						return refusal.Newf("rule-unknown", "'%s' is not a rule for a small change. The rules are: %s.", Cut(rule, 40), strings.Join(SmallRules, ", "))
					}
					cell.Widened = Widening(VerdictOf([]string{rule}, limits), t.Env.stamp(), "interview")
					return nil
				}
				why := words(f.str("why"))
				if why == "" {
					return refusal.New("reason-missing", "Give the reason in the engineer's own words (--why).")
				}
				cell.Widened = &Widened{At: t.Env.stamp(), Reason: why, By: "engineer"}
				return nil
			})
			if err != nil {
				return nil, err
			}
			return answer(map[string]any{"status": "WIDENED", "ticket_id": t.ID, "widened": cell.Widened, "small_change": smallView(t, cell),
				"next": "Say the reason in that one sentence, then carry on with the full interview (references/interview-method.md) on the same " +
					"ticket: every answer so far stands. Never trim the change to keep it small."}), nil
		}}
}

func (s *station) status() verb {
	return verb{name: "status", args: "[<ticket>]", summary: "show one ticket, or list every ticket on this machine", mayTicket: true,
		run: func(c *cli.Call) (any, error) {
			if id := c.Arg(0); id != "" {
				t, err := FindIn(c.Project, id, EnvOf(c))
				if err != nil {
					return nil, err
				}
				cell, err := t.Cell()
				if err != nil {
					return nil, err
				}
				info := s.describe(t, cell)
				cache := &changedCache{}
				if flag := s.shippedMoved(c, t, cell, cache); flag != nil {
					info["shipped_moved"] = flag
				}
				if line := s.policiesChanged(c, t, cell, cache); line != "" {
					info["policies_changed"] = line // M14: flagged, never restarted
				}
				if line := s.principlesChanged(c, t, cell, cache); line != "" {
					info["principles_changed"] = line // M15: the same, for the product principles
				}
				if cell.IsParked() {
					info["parked_words"] = cell.ParkedWords()
				}
				if line := cell.RiskWords(); line != "" {
					info["risk_words"] = line // why the tier is what it is, with the rule's code
				}
				return answer(info), nil
			}
			tickets, err := List(c.Project, EnvOf(c))
			if err != nil {
				return nil, err
			}
			rows := []map[string]any{}
			for _, t := range tickets {
				cell, err := t.Cell()
				if err != nil {
					return nil, err
				}
				row := map[string]any{"ticket_id": cell.TicketID, "slice_id": cell.SliceID, "title": cell.Title, "stage": cell.Stage,
					"mode": cell.Mode, "risk": cell.Risk, "isolation": cell.Isolation}
				if cell.IsParked() {
					row["parked"] = cell.Parked
				}
				rows = append(rows, row)
			}
			return StatusList(rows), nil
		}}
}

// StatusList is the answer of status with no ticket: a row per ticket.
type StatusList []map[string]any

func (l StatusList) Words() string {
	if len(l) == 0 {
		return "MACH has no tickets on this machine."
	}
	var lines []string
	for _, row := range l {
		line := fmt.Sprintf("%v  %v", row["ticket_id"], row["stage"])
		if title, _ := row["title"].(string); title != "" {
			line += "  " + title
		}
		if _, parked := row["parked"]; parked {
			line += "  (parked)"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (s *station) claim() verb {
	return verb{name: "claim", args: "<ticket> <step>", ticket: true,
		summary: "claim a step of the ticket before starting a worker on it; refuses on another worker's fresh claim",
		flags:   flagSet("by-person!", "a person named this ticket: another worker's fresh claim is taken over"),
		run:     s.runClaim}
}

func (s *station) runClaim(c *cli.Call) (any, error) {
	step := c.Arg(1)
	if step == "" {
		return nil, cli.Usagef("name the step to claim, such as plan")
	}
	t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	if step == "plan" {
		if err := s.refuseWithoutBaseline(c, t); err != nil {
			return nil, err
		}
	}
	holder := claimHolder(c)
	if holder == "" {
		holder = NewHolder()
	}
	limit := ClaimMinutes(cfg)
	if gone := t.Displaced(holder); gone != nil { // a person took this ticket over from this holder: its worker's part ends here
		return nil, refusal.New("taken-over", t.StoppedWords(gone))
	}
	byPerson := fl(c).bool("by-person")
	supervised := t.Env.Supervised()
	if byPerson && supervised {
		return nil, refusal.New("claim-refused", "--by-person is a person's word, and this runs inside a supervised Factory execution: it never "+
			"takes a step over. Nothing was claimed.")
	}
	taken, err := t.Take(step, holder, limit, byPerson)
	var ce *ClaimError
	if errors.As(err, &ce) {
		return nil, refusal.New("claim-refused", ce.Message)
	}
	if err == nil && taken.Replaced != nil {
		err = t.Displace([]string{taken.Replaced.Holder}, step, "", HeadOf(c, t.Path("repo")), holder)
	}
	if err != nil {
		return nil, refusal.Newf("claim-failed", "The claim could not be recorded (%v), so the worker was not started.", err).
			Then("Run the claim again once the ticket's folder can be written.")
	}
	if taken.Refused != nil && supervised {
		return nil, refusal.New("claim-held", taken.Refused.InWords(limit)+" This supervised execution waits for it: a supervised execution never "+
			"takes a step over. A person who names the ticket takes it over at once.")
	}
	if taken.Refused != nil {
		return nil, refusal.Newf("claim-held", "Another worker was handed the %s step at %s.", taken.Refused.Step, Clock(taken.Refused.At, t.Env.now())).
			Then(fmt.Sprintf("Say /mach %s and MACH takes it over (mach intent claim %s %s --by-person, when the person named it).", t.ID, t.ID, step))
	}
	shown := asMap(taken.Claim.Shown(limit))
	shown["ticket_id"] = t.ID
	if taken.Replaced != nil {
		shown["warnings"] = []string{t.TakenOverWarning(taken.Replaced)}
	}
	return answer(shown), nil
}

// claimHolder is the --holder the command was given; claim keeps it, where every other command only checks it.
func claimHolder(c *cli.Call) string { return fl(c).str("holder") }

func (s *station) park() verb {
	return verb{name: "park", args: "<ticket>", ticket: true, quiet: true,
		summary: "a person parks the ticket: the Factory leaves it exactly as it is until a person unparks it",
		flags: viaFlags("by", "the name of the person who parked it", "why", "why, in their own words",
			"needs", "what the ticket waited for (the Factory's next step), from the Factory"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "by", "why"); err != nil {
				return nil, err
			}
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			f := fl(c)
			r, err := t.Park(f.str("by"), f.str("why"), f.str("via"), f.str("needs"))
			if err != nil {
				return nil, err
			}
			return answer(asMap(r)), nil
		}}
}

func (s *station) unpark() verb {
	return verb{name: "unpark", args: "<ticket>", ticket: true, quiet: true,
		summary: "a person unparks the ticket: it is back where it was",
		flags: viaFlags("by", "the name of the person who unparked it",
			"how", "named (/mach <ticket>), decide (Unpark in decide) or command (/mach unpark, the default)"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "by"); err != nil {
				return nil, err
			}
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			f := fl(c)
			r, err := t.Unpark(f.str("by"), f.str("via"), f.str("how"))
			if err != nil {
				return nil, err
			}
			return answer(asMap(r)), nil
		}}
}

func (s *station) dependencyWaive() verb {
	return verb{name: "dependency-waive", args: "<ticket>", ticket: true, quiet: true,
		summary: "a person says this ticket's build starts now although a slice it depends on is not merged",
		flags:   viaFlags("slice*", "the slice it waits for, such as SLICE-004 (repeatable)", "by", "the name of the person who decided", "why", "why, in their own words"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "slice", "by", "why"); err != nil {
				return nil, err
			}
			f := fl(c)
			t, err := At(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			name, err := person(t.Env, f.str("by"), "Inside a supervised Factory execution nobody is here to decide that a build starts before what it "+
				"depends on is merged: a person decides it with /mach decide or in the Factory Floor.")
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			name = Cut(name, 80)
			var slicesGiven []string
			for _, value := range f.list("slice") {
				id := strings.ToUpper(strings.TrimSpace(value))
				if !sliceIDRE.MatchString(id) {
					return nil, refusal.Newf("slice-id-invalid", "--slice: '%s' is not a slice ID, such as SLICE-004. Nothing was recorded.", Cut(value, 40))
				}
				if !contains(slicesGiven, id) {
					slicesGiven = append(slicesGiven, id)
				}
			}
			why := words(f.str("why"))
			if len([]rune(why)) < 3 {
				return nil, refusal.New("why-missing", "--why must say, in the person's own words, why the build starts now. Nothing was recorded.")
			}
			if !t.Started() {
				return nil, noCell(t.ID)
			}
			cell, err := t.Update(func(cell *Cell) error {
				if !cell.Stage.In(SpecReady, Planned) {
					return refusal.Newf("wrong-stage", "%s is '%s': its build has already started, so nothing waits for a dependency and nothing was recorded.", t.ID, cell.Stage)
				}
				all := cell.Waived()
				for _, id := range slicesGiven {
					if !contains(all, id) {
						all = append(all, id)
					}
				}
				cell.DependencyWaived = &Waiver{Slice: all[0], Slices: all, By: name, At: t.Env.stamp(), Why: Cut(why, amendmentWordsMax), Via: where}
				return nil
			})
			if err != nil {
				return nil, err
			}
			w := cell.DependencyWaived
			return answer(map[string]any{"status": "RECORDED", "ticket_id": t.ID, "dependency_waived": w,
				"now": fmt.Sprintf("%s's word is recorded: %s's build starts without waiting for %s to be merged, and that wait is not raised again.",
					name, t.ID, strings.Join(w.Slices, ", "))}), nil
		}}
}
