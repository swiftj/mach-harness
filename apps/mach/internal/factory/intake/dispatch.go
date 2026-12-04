package intake

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/factory/intake/specs"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Dispatched is one slice put into the line: its ticket opened and brought to spec-ready.
type Dispatched struct {
	SliceID           string   `json:"slice_id"`
	TicketID          string   `json:"ticket_id"`
	Stage             string   `json:"stage"`
	Risk              *string  `json:"risk,omitzero"`
	AlreadyDispatched bool     `json:"already_dispatched"`
	Branch            string   `json:"branch,omitzero"`
	Notes             []string `json:"notes,omitzero"`
	Warnings          []string `json:"warnings,omitzero"`
}

// DispatchRefused is a slice that was not dispatched, with why.
type DispatchRefused struct {
	SliceID string   `json:"slice_id"`
	State   string   `json:"state,omitzero"`
	Why     []string `json:"why"`
}

// DispatchResult is what one dispatch did. It prepares; it starts no agent and no workflow.
type DispatchResult struct {
	Warnings       []string          `json:"warnings,omitzero"`
	PutFirst       []PutFirst        `json:"put_first,omitzero"`
	Dispatched     []Dispatched      `json:"dispatched"`
	Refused        []DispatchRefused `json:"refused"`
	Tickets        []string          `json:"tickets"`
	FactoryStarted bool              `json:"factory_started"`
	Next           string            `json:"next"`
	IssueStatus    map[string]int    `json:"issue_status,omitzero"`
	Prepared       map[string]any    `json:"prepared,omitzero"`
	Workflow       string            `json:"workflow,omitzero"`
	RunOne         []string          `json:"run_one,omitzero"`
}

// DispatchRequest is what to dispatch and on whose word.
type DispatchRequest struct {
	Slices   []string
	AllReady bool
	Limit    int // 0: no limit
	// By is who moves these tickets: Engineer, or the supervisor with its Authorize.
	By        string
	Authorize func(plan *Plan) (bool, string)
	TakeOver  bool
	// Person: an engineer named these slices in conversation. Whatever another person holds becomes a warning.
	Person bool
	First  []string
}

// Dispatch puts chosen ready slices into the line: it opens each ticket and brings it to spec-ready. This is the only
// place work enters the line. An engineer's explicit command needs nothing more; any other caller brings an
// authorization, shown the plan. It starts no agent.
func (l *Line) Dispatch(r DispatchRequest) (*DispatchResult, error) {
	var res *DispatchResult
	err := l.Locked("dispatch", func() error {
		var err error
		if res, err = l.dispatch(r); err != nil {
			return err
		}
		rep := &Report{}
		l.SendStatus(rep)
		l.TellAmendments(rep, "")
		res.IssueStatus = rep.IssueStatus
		return nil
	})
	return res, err
}

func (l *Line) dispatch(r DispatchRequest) (*DispatchResult, error) {
	if r.By == "" {
		r.By = Engineer
	}
	led := l.Read()
	plan, err := l.PlanFor(led, true, r.First)
	if err != nil {
		return nil, err
	}
	authorization := "an engineer's explicit command"
	if r.By != Engineer {
		if r.Authorize == nil {
			return nil, intakeError("Only an engineer's explicit command can dispatch work. '%s' brought no authorization, so nothing was dispatched.", r.By)
		}
		ok, why := r.Authorize(plan)
		if !ok {
			return nil, intakeError("Dispatch by '%s' was not authorized: %s. Nothing was dispatched.", r.By, orDefault(why, "no reason given"))
		}
		authorization = orDefault(why, "authorized")
	}
	if len(plan.SourceProblems) > 0 {
		return nil, intakeError("%s", strings.Join(plan.SourceProblems, " "))
	}
	var chosen []string
	if r.AllReady {
		chosen = slices.Clone(plan.Dispatchable)
	} else {
		chosen = ResolveNames(r.Slices, led)
		if len(chosen) == 0 {
			return nil, intakeError("Name the slices to dispatch (a slice ID or its issue number), or pass --ready to dispatch every slice the plan marks dispatchable.")
		}
	}
	if r.Limit > 0 && len(chosen) > r.Limit {
		chosen = chosen[:r.Limit]
	}
	if r.TakeOver && (r.By != Engineer || r.AllReady) {
		return nil, intakeError("Taking a slice over from another Factory is an engineer's explicit word, naming the slice. Nothing was dispatched.")
	}
	person := r.Person && r.By == Engineer && !r.AllReady
	res := &DispatchResult{Dispatched: []Dispatched{}, Refused: []DispatchRefused{}, Tickets: []string{}}
	var accepted, takingOver []string
	warnings := map[string][]string{}
	active := plan.Limits["active"]
	newOnes := func() int {
		n := 0
		for _, k := range accepted {
			if row := plan.Row(k); row == nil || row.State != "active" {
				n++
			}
		}
		return n
	}
	for _, key := range chosen {
		row := plan.Row(key)
		switch {
		case row == nil:
			why := "It is not in the intake ledger. Run intake first."
			if person {
				why = fmt.Sprintf("No approved slice called %s was found, even after taking in what is marked ready. Check the name: a slice reaches MACH "+
					"once it is marked ready in Product Studio, and the next intake takes it in.", key)
			}
			res.Refused = append(res.Refused, DispatchRefused{SliceID: key, Why: []string{why}})
		case row.State == "active" && (led.Slices[key].DispatchedAt != nil || deref(row.Stage) == "interview"):
			accepted = append(accepted, key) // already dispatched, or interrupted part-way: carry on, never twice
		case person && row.State != "completed" && len(row.Refusals) == 0:
			accepted = append(accepted, key)
			said := slices.Clone(row.Holds)
			if over := active + newOnes() - l.maxPar; over > 0 {
				n := fmt.Sprint(over)
				if over == 1 {
					n = "one"
				}
				said = append(said, fmt.Sprintf("%s is %s more than the %d at once this project's settings allow.", key, n, l.maxPar))
			}
			if len(said) > 0 {
				warnings[key] = said
			}
			if row.Held != "" || led.Slices[key].Source == "github" {
				takingOver = append(takingOver, key)
			}
		case person:
			why := row.Refusals
			if len(why) == 0 {
				for _, reason := range row.Reasons {
					if row.State == "completed" {
						reason += " There is nothing to build: if it should change, the product manager approves a new revision."
					}
					why = append(why, reason)
				}
			}
			res.Refused = append(res.Refused, DispatchRefused{SliceID: key, State: row.State, Why: why})
		case r.TakeOver && row.Held != "" && len(row.Reasons) == 1 && row.Reasons[0] == row.Held:
			accepted = append(accepted, key)
			takingOver = append(takingOver, key)
		case !row.Dispatchable:
			why := slices.Clone(row.Reasons)
			if row.Held != "" {
				why = append(why, takeItWords(key, row.Issue))
			}
			res.Refused = append(res.Refused, DispatchRefused{SliceID: key, State: row.State, Why: why})
		default:
			accepted = append(accepted, key)
		}
	}
	head := gitx.At(l.Project).Head(l.Ctx)
	if len(accepted) > 0 && head != plan.integrationHead {
		return nil, intakeError("The project's own folder is not on '%s' at its latest local revision, and tickets are started from the checkout. "+
			"Switch to it; dispatch never changes your checkout.", plan.branch)
	}
	for _, key := range accepted {
		e := led.Slices[key]
		branch := ""
		if e.Source == "github" && e.DispatchedAt == nil {
			row := plan.Row(key)
			elsewhere := (row != nil && row.Held != "") || e.HeldBy != nil
			why := l.claim(led, e, slices.Contains(takingOver, key))
			elsewhere = elsewhere || len(e.ClaimLost) > 0
			if e.Claim != nil {
				for _, n := range e.Claim.Notes {
					elsewhere = elsewhere || strings.HasPrefix(n, "Taken over from")
				}
			}
			switch {
			case why != "" && person && (e.ClaimRefused == nil || !*e.ClaimRefused):
				said := strings.ReplaceAll(strings.ReplaceAll(why, " Nothing was started here.", ""), " so it was not started and nothing was made.", ".")
				warnings[key] = append(warnings[key], said+" MACH builds it here anyway, as you asked; the claim is tried again at the next intake.")
			case why != "":
				state, list := "not_claimed", []string{why}
				if len(e.ClaimLost) > 0 {
					state = "being_built_elsewhere"
					list = append(list, takeItWords(key, e.Issue))
				}
				res.Refused = append(res.Refused, DispatchRefused{SliceID: key, State: state, Why: list})
				continue
			}
			if person && elsewhere {
				branch = l.ownBranch(e)
			}
		}
		opened, err := l.openCell(led, e, r.By, authorization, branch)
		if err != nil {
			return nil, err
		}
		if row := plan.Row(key); person && row != nil && !opened.AlreadyDispatched {
			var early []string
			for _, d := range row.DependsOn {
				if !d.Integrated && d.Name != "" {
					early = append(early, d.Name)
				}
			}
			if len(early) > 0 {
				l.markStartedBefore(e.Ticket(), early)
			}
		}
		if branch != "" {
			opened.Branch = branch
			warnings[key] = append(warnings[key], fmt.Sprintf("This copy is built on its own branch, %s, so neither Factory's push meets the other's.", branch))
		}
		if !opened.AlreadyDispatched && e.Claim != nil && len(e.Claim.Notes) > 0 {
			opened.Notes = slices.Clone(e.Claim.Notes)
		}
		opened.Warnings = warnings[key]
		res.Dispatched = append(res.Dispatched, *opened)
		res.Tickets = append(res.Tickets, opened.TicketID)
		res.Warnings = append(res.Warnings, opened.Warnings...)
	}
	res.PutFirst = plan.PutFirst
	res.Next = "Nothing was dispatched."
	if len(res.Tickets) > 0 {
		res.Next = "The tickets are prepared and nothing is running. To run them, start the MACH belt workflow with these ticket IDs, " +
			"or run one ticket with the run skill. Every station gate applies as usual."
	}
	return res, nil
}

// cellIntent is the ticket's intent.md: the product manager's why, with the ticket it now belongs to. The risk tier
// product proposed is a floor engineering may raise and never lower, and product-sourced work is never reviewed below
// Medium.
func cellIntent(productIntent, ticket, title, actor, provider string) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(productIntent, "\r\n", "\n"), "\n"), "\n")
	actor = strings.Join(strings.Fields(tagRE.ReplaceAllString(actor, "")), " ")
	if actor == "" {
		actor = "a product manager"
	}
	lowTier := false
	for _, line := range lines {
		if lowTierRE.MatchString(line) {
			lowTier = true
		}
	}
	var out []string
	section, headerDone := "", false
	for _, line := range lines {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			section = m[1]
		}
		switch {
		case section == "" && !headerDone && strings.HasPrefix(line, "- **Slice:**"):
			out = append(out, fmt.Sprintf("- **Ticket:** %s (%s)", ticket, provider), line, fmt.Sprintf("- **Mode:** Interactive (Product Studio, approved by %s)", actor))
			headerDone = true
			continue
		case section == "" && strings.HasPrefix(line, "- **Status:**"):
			out = append(out, "- **Status:** Ready for contracts")
			continue
		case section == "" && (strings.HasPrefix(line, "- **Ticket:**") || strings.HasPrefix(line, "- **Mode:**")):
			continue
		}
		if section == "Goal ancestry" && strings.HasPrefix(line, "- **Slice:**") {
			out = append(out, fmt.Sprintf("- **Ticket:** %s: %s", ticket, title))
		}
		if section == "Risk" && lowTierRE.MatchString(line) {
			out = append(out, "- **Tier:** "+RiskFloor)
			continue
		}
		if section == "Risk" && strings.HasPrefix(line, "- **Reason:**") && lowTier {
			out = append(out, strings.TrimRight(line, " \t")+fmt.Sprintf(" (Product proposed Low; product-sourced work is reviewed at %s or above.)", RiskFloor))
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n") + "\n"
}

var (
	tagRE     = regexp.MustCompile(`<[^>]*>`)
	headingRE = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	lowTierRE = regexp.MustCompile(`^- \*\*Tier:\*\*\s*Low\s*$`)
)

// provenance is what the ticket records of where its slice came from: identifiers only (cell.json "product").
func (l *Line) provenance(led *Ledger, e *Entry) map[string]any {
	var sourceCommit *string
	if led.Source != nil {
		sourceCommit = led.Source.Commit
	}
	found := map[string]any{"slice_id": e.SliceID, "revision": e.Revision, "digest": e.Digest, "spec_sha256": e.SpecSHA256, "source": e.Source,
		"epic_id": e.Epic.EpicID, "epic_issue": e.Epic.Issue, "source_commit": sourceCommit}
	if e.Issue != nil && e.Repository != nil {
		found["issue"] = map[string]any{"repository": *e.Repository, "number": *e.Issue}
	}
	deps := map[string]bool{}
	for _, d := range e.Depends {
		if d.SliceID != nil {
			deps[*d.SliceID] = true
		} else if _, found := resolveDep(d, led.Slices); found != "" {
			deps[found] = true
		}
	}
	found["depends_on"] = sortedMapKeys(deps)
	found["jira"] = nil
	if e.Jira != nil && rules.IsJiraKey(*e.Jira) {
		found["jira"] = *e.Jira
	}
	if len(e.Mocks) > 0 && len(rules.MockProblems(e.Mocks)) == 0 {
		found["mocks"], found["mocks_sha256"] = e.Mocks, rules.MocksSHA256(e.Mocks)
	}
	return found
}

func (l *Line) ticketOf(ticket string) (*work.Ticket, error) {
	return work.At(l.Project, ticket, work.Env{Now: l.Now, Getenv: l.Getenv})
}

// cellKind writes a small change's kind into the ticket before finalize, so the intent station judges and exports it.
func (l *Line) cellKind(e *Entry, ticket string) error {
	t, err := l.ticketOf(ticket)
	if err != nil {
		return err
	}
	var small *rules.Small
	if e.Small != nil && rules.IsSmallRecord(e.Small) {
		small = e.Small
	}
	_, err = t.Update(func(c *work.Cell) error {
		if small == nil {
			if c.Small != nil && c.Small.From == "product-studio" {
				c.Kind, c.Small, c.Widened = "", nil, nil
				return nil
			}
			return errNoChange
		}
		c.Kind = work.KindSmall
		c.Small = &work.Small{From: "product-studio", Change: small.Change, ShippedRule: deref(small.ShippedRule)}
		if small.Widened == nil {
			c.Widened = nil
			return nil
		}
		rule := deref(small.Widened.Rule)
		w := &work.Widened{At: small.Widened.At, By: "product-studio", Reason: "The product manager made this small change a full slice in Product Studio."}
		if slices.Contains(work.SmallRules, rule) {
			limits, _ := work.SmallLimits(l.config())
			w.Reason, w.Rule = work.SmallSentenceOf(rule, limits), &rule
		}
		c.Widened = w
		return nil
	})
	if err == errNoChange {
		return nil
	}
	return err
}

// writeCellSpec writes the spec (with its header) and intent.md into the ticket, then passes the intent station's
// finalize, and records where the slice came from.
func (l *Line) writeCellSpec(e *Entry, ticket string) (*work.Cell, error) {
	if l.n.OpenTicket == nil || l.n.Finalize == nil {
		return nil, work.NotJoinedIn("the intent station's open and finalize")
	}
	workdir, intentPath, err := l.n.OpenTicket(l.call, ticket, "", "")
	if err != nil {
		return nil, err
	}
	why, spec, err := l.stored(e)
	if err != nil {
		return nil, err
	}
	folder := filepath.Join(workdir, "specs", "slices")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, err
	}
	matches, _ := filepath.Glob(filepath.Join(folder, e.SliceID+"-*.md"))
	var existing []string
	for _, m := range matches {
		if fi, err := os.Lstat(m); err == nil && fi.Mode()&os.ModeSymlink == 0 {
			existing = append(existing, m)
		}
	}
	slices.Sort(existing)
	target := filepath.Join(folder, specs.SpecName(e.SliceID, spec))
	if len(existing) > 0 {
		target = existing[0]
		for _, extra := range existing[1:] {
			_ = os.Remove(extra)
		}
	}
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, intakeError("In the folder of %s, %s is a symbolic link. Nothing was started.", ticket, filepath.Base(target))
	}
	epic := specs.Epic{ID: deref(e.Epic.EpicID), Title: deref(e.Epic.Title), Issue: deref(e.Epic.Issue)}
	text, err := specs.WithHeader(spec, specs.Header(epic, deref(e.Issue), specs.ServesOf(why)))
	if err != nil {
		return nil, intakeError("%s", err.Error())
	}
	if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
		return nil, err
	}
	if back, err := os.ReadFile(target); err != nil || specs.SpecSHA256(string(back)) != e.SpecSHA256 {
		return nil, intakeError("In the folder of %s, %s is not the approved spec for %s revision %d. Nothing was started.", ticket, filepath.Base(target), e.SliceID, e.Revision)
	}
	provider := "local"
	if e.Source == "github" {
		provider = "github"
	}
	if err := os.WriteFile(intentPath, []byte(cellIntent(why, ticket, deref(e.Title), deref(e.ApprovedBy), provider)), 0o644); err != nil {
		return nil, err
	}
	if err := l.cellKind(e, ticket); err != nil {
		return nil, err
	}
	rel, _ := filepath.Rel(workdir, target)
	if err := l.n.Finalize(l.call, ticket, filepath.ToSlash(rel), e.SliceID); err != nil {
		said := err.Error()
		if r, ok := refusal.As(err); ok {
			said = r.Error()
		}
		said = cut(said, 1200)
		if strings.Contains(said, "[duplicate-slice-id]") {
			said += fmt.Sprintf("\nA different slice already uses %s. One of the two needs a new number: the product manager renumbers this one in Product Studio "+
				"and marks it ready again, or the other spec is renumbered. Then pull again.", e.SliceID)
		}
		return nil, intakeError("The intent station's gate refused %s for ticket %s, so it was not dispatched:\n%s", e.SliceID, ticket, said)
	}
	t, err := l.ticketOf(ticket)
	if err != nil {
		return nil, err
	}
	led := l.Read()
	product, _ := json.Marshal(l.provenance(led, e), json.Deterministic(true))
	if err := l.writeCellMocks(e, t.Dir); err != nil {
		return nil, err
	}
	return t.Update(func(c *work.Cell) error {
		var p work.Product
		if err := store.Unmarshal(product, &p); err != nil {
			return err
		}
		c.Product = &p
		return nil
	})
}

// writeCellMocks puts the approved pictures in the ticket's mocks/, with the manifest the verify station reads.
func (l *Line) writeCellMocks(e *Entry, cellDir string) error {
	pictures, err := l.storedMocks(e)
	if err != nil {
		return err
	}
	target := filepath.Join(cellDir, "mocks")
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return intakeError("In the folder of %s, mocks/ is a symbolic link. Nothing was started.", e.SliceID)
	}
	old, _ := os.ReadDir(target)
	for _, o := range old {
		if !o.IsDir() {
			_ = os.Remove(filepath.Join(target, o.Name()))
		}
	}
	if len(pictures) == 0 {
		_ = os.Remove(target)
		return nil
	}
	for name, data := range pictures {
		if err := store.WriteFile(filepath.Join(target, name), data, 0o644); err != nil {
			return err
		}
	}
	var items []map[string]any
	for _, m := range e.Mocks {
		var item map[string]any
		raw, _ := json.Marshal(m)
		_ = json.Unmarshal(raw, &item)
		item["file"] = rules.MockFileName(m)
		items = append(items, item)
	}
	return store.Write(filepath.Join(target, "manifest.json"), map[string]any{"schema_version": 1, "slice_id": e.SliceID, "revision": e.Revision,
		"mocks_sha256": rules.MocksSHA256(e.Mocks), "mocks": items})
}

// markStartedBefore keeps in the ticket that a person dispatched it before what it depends on was merged.
func (l *Line) markStartedBefore(ticket string, names []string) {
	t, err := l.ticketOf(ticket)
	if err != nil {
		return
	}
	if len(names) > 5 {
		names = names[:5]
	}
	_, _ = t.Update(func(c *work.Cell) error { return c.SetExtra("started_before", names) })
}

// ownBranch is the branch of a ticket for a slice a person took over from another Factory: feature/<ticket>-<who>, so
// both Factories' branches can be on origin at once, each with its own pull request.
func (l *Line) ownBranch(e *Entry) string {
	secret, _ := l.FactorySecret(true)
	sum := sha256.Sum256([]byte("mach branch " + secret))
	mine := "f" + hex.EncodeToString(sum[:])[:6]
	login := ""
	if e.Claim != nil {
		login = strings.Trim(loginRE.ReplaceAllString(strings.ToLower(deref(e.Claim.Login)), "-"), "-")
	}
	login = cut(login, 30)
	branch := fmt.Sprintf("feature/%s-%s", e.Ticket(), orDefault(login, mine))
	if login != "" && gitx.At(l.Project).Has(l.Ctx, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch) {
		branch += "-" + mine
	}
	return branch
}

var loginRE = regexp.MustCompile(`[^a-z0-9-]+`)

func (l *Line) openCell(led *Ledger, e *Entry, by, authorization, branch string) (*Dispatched, error) {
	id, ticket := e.SliceID, e.Ticket()
	if existing := l.readCell(ticket); existing != nil && existing.Stage != work.Interview {
		var digest string
		if existing.Product != nil {
			_ = json.Unmarshal(existing.Product.Rest["digest"], &digest)
		}
		if digest != e.Digest {
			return nil, intakeError("Ticket %s already has a folder that was not opened for this revision of %s. A person needs to look at it.", ticket, id)
		}
		if e.DispatchedAt == nil {
			e.DispatchedAt = ptr(l.now())
			if err := l.Save(led); err != nil {
				return nil, err
			}
		}
		return &Dispatched{SliceID: id, TicketID: ticket, Stage: string(existing.Stage), AlreadyDispatched: true}, nil
	}
	if _, _, err := l.stored(e); err != nil {
		return nil, err
	}
	if _, err := l.storedMocks(e); err != nil {
		return nil, err
	}
	if l.n.OpenTicket == nil {
		return nil, work.NotJoinedIn("the intent station's open")
	}
	title := strings.Join(strings.Fields(fmt.Sprintf("%s: %s", id, deref(e.Title))), " ")
	if _, _, err := l.n.OpenTicket(l.call, ticket, title, branch); err != nil {
		return nil, intakeError("The folder of %s could not be opened: %s", ticket, err.Error())
	}
	cell, err := l.writeCellSpec(e, ticket)
	if err != nil {
		return nil, err
	}
	e.DispatchedAt, e.Reissued, e.Owner = ptr(l.now()), nil, ptr(by)
	against := map[string]int{}
	for _, d := range e.Depends {
		if _, found := resolveDep(d, led.Slices); found != "" {
			against[found] = led.Slices[found].Revision
		}
	}
	e.BuiltAgainst = &against
	l.Emit(led, "work.scheduled", AboutEntry(e), map[string]any{"stage": string(cell.Stage), "risk": cell.Risk, "branch": cell.Branch, "by": by, "authorization": authorization})
	e.LastState, e.LastReasons, e.LastAttention = ptr("active"), []string{}, nil
	l.queueStatus(led, e, "building", []string{fmt.Sprintf("%s@r%d", id, e.Revision)}, nil)
	if err := l.Save(led); err != nil {
		return nil, err
	}
	if e.Source != "github" {
		if t, err := l.tracker("local"); err == nil {
			_, _ = t.Update(ticket, issues.Change{State: "in_progress", Add: []string{"groomed"},
				Comment: fmt.Sprintf("Dispatched from the approved product definition (%s revision %d). No interview was repeated.", id, e.Revision)})
		}
	}
	return &Dispatched{SliceID: id, TicketID: ticket, Stage: string(cell.Stage), Risk: cell.Risk}, nil
}
