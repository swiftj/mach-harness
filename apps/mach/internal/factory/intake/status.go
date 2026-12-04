package intake

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"mach/internal/factory/intake/current"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// The ledger's status map is an outbox: a write to a slice's issue is recorded there before it is tried, and a write
// GitHub did not take stays pending for the next intake or reconcile. Nothing waits on it and nothing fails because of it.

func asRefusal(err error) (string, bool) {
	if r, ok := refusal.As(err); ok {
		return r.Message, true
	}
	return "", false
}

func outboxKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

func (l *Line) nonce(led *Ledger) string {
	if !hex32RE.MatchString(led.StatusNonce) {
		led.StatusNonce = make16()
	}
	return led.StatusNonce
}

// queueStatus records one status write for a slice's issue, once. True when it was newly queued.
func (l *Line) queueStatus(led *Ledger, e *Entry, moment string, refs []string, question *string) bool {
	if e.Source != "github" || e.Issue == nil || e.Repository == nil {
		return false
	}
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	key := outboxKey(append([]string{moment, *e.Repository, fmt.Sprint(*e.Issue)}, sorted...)...)
	l.nonce(led)
	if led.Status[key] != nil {
		return false
	}
	w := &StatusWrite{Moment: moment, Repository: *e.Repository, Issue: *e.Issue, Refs: slices.Clone(refs), SliceID: ptr(e.SliceID), State: "pending", QueuedAt: l.now()}
	if question != nil {
		q := cut(*question, 8000)
		w.Question = &q
	}
	led.Status[key] = w
	return true
}

func (l *Line) queueWithdraw(led *Ledger, e *Entry, commentID int64, why string) {
	key := outboxKey(withdrawKind, deref(e.Repository), fmt.Sprint(deref(e.Issue)), fmt.Sprint(commentID))
	if led.Status[key] != nil {
		return
	}
	led.Status[key] = &StatusWrite{Moment: withdrawKind, Repository: deref(e.Repository), Issue: deref(e.Issue), Refs: []string{}, SliceID: ptr(e.SliceID),
		Revision: ptr(e.Revision), CommentID: ptr(commentID), Why: why, State: "pending", QueuedAt: l.now()}
}

// queueEpicViews: when a slice from an issue ships, one write of its epic's current view on the epic's issue, and one
// for every other epic with an issue whose rules this slice changed, replaced or retired.
func (l *Line) queueEpicViews(led *Ledger, e *Entry, refs []string) {
	cfg := l.config()
	if cfg != nil && !cfg.Tickets.GitHub.StatusComments || e.Source != "github" || e.Repository == nil {
		return
	}
	targets := map[string]int{}
	if e.Epic.EpicID != nil && e.Epic.Issue != nil {
		targets[*e.Epic.EpicID] = *e.Epic.Issue
	}
	commit := ""
	if e.Integrated != nil {
		commit = deref(e.Integrated.Commit)
	}
	if commit == "" {
		commit = l.Integration().Commit
	}
	if commit != "" {
		found, _ := current.ReadSpecs(l.Ctx, l.Project, commit)
		view := current.Compile(found)
		touched := map[string]bool{}
		for _, r := range view.Rules {
			for _, by := range r.SupersededBy {
				if by.SliceID == e.SliceID && r.EpicID != nil {
					touched[*r.EpicID] = true
				}
			}
		}
		for _, ep := range view.Epics {
			if ep.EpicID != nil && touched[*ep.EpicID] && ep.Issue != nil {
				if _, ok := targets[*ep.EpicID]; !ok {
					targets[*ep.EpicID] = *ep.Issue
				}
			}
		}
	}
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	for _, epicID := range sortedMapKeys(targets) {
		issue := targets[epicID]
		key := outboxKey(append([]string{epicViewKind, *e.Repository, fmt.Sprint(issue)}, sorted...)...)
		if led.Status[key] == nil {
			led.Status[key] = &StatusWrite{Moment: epicViewKind, Repository: *e.Repository, Issue: issue, EpicID: epicID, Refs: slices.Clone(refs),
				SliceID: ptr(e.SliceID), State: "pending", QueuedAt: l.now()}
		}
	}
}

func claimInUse(led *Ledger, w *StatusWrite) bool {
	e := led.Slices[deref(w.SliceID)]
	return e != nil && e.Claim != nil && e.Claim.CommentID != nil && w.CommentID != nil && *e.Claim.CommentID == *w.CommentID && e.Claim.Withdrawn == nil
}

// SendStatus tries every pending status write once, through the ticket station, and says the outbox's counts in the
// report.
func (l *Line) SendStatus(rep *Report) {
	led := l.Read()
	keys := sortedMapKeys(led.Status)
	slices.SortStableFunc(keys, func(a, b string) int { return strings.Compare(led.Status[a].QueuedAt, led.Status[b].QueuedAt) })
	t, terr := l.tracker("github")
	for _, key := range keys {
		w := led.Status[key]
		if w == nil || w.State != "pending" {
			continue
		}
		if w.Attempts >= statusTries {
			w.State, w.GaveUpAt = "gave_up", l.now()
			if w.Kind == nil {
				w.Kind = ptr("network")
			}
			_ = l.Save(led)
			continue
		}
		if w.Moment == withdrawKind && claimInUse(led, w) {
			w.State, w.Kind, w.DoneAt, w.Outcome = "done", nil, ptr(l.now()), "still_in_use"
			_ = l.Save(led)
			continue
		}
		status, kind, err := "", "", terr
		if err == nil {
			switch w.Moment {
			case epicViewKind:
				status, kind, err = l.sendEpicView(t, w)
			case withdrawKind:
				var a issues.SliceClaim
				a, err = t.SliceClaim(int64(w.Issue), issues.ClaimRequest{Repository: w.Repository, SliceID: deref(w.SliceID), Token: l.claimToken(deref(w.SliceID), true),
					Revision: deref(w.Revision), Withdraw: w.Why, CommentID: deref(w.CommentID)})
				status, kind = a.Status, a.Kind
			default:
				var a issues.SliceStatus
				a, err = t.SliceStatus(int64(w.Issue), w.Repository, w.Moment, w.Refs, l.nonce(led), w.Question)
				status, kind = a.Status, a.Kind
			}
		}
		w.Attempts++
		w.LastAttemptAt = ptr(l.now())
		_, refusedHere := asRefusal(err)
		switch {
		case err == nil && (status == "done" || status == "already_done"):
			w.State, w.Kind, w.DoneAt, w.Outcome = "done", nil, ptr(l.now()), status
			if w.Moment == "question" {
				l.questionPosted(led, w)
			}
		case refusedHere || status == "refused":
			w.State, w.Kind = "refused", ptr("refused") // refused here (another repository, bad references): never retried
		default:
			if !kindRE.MatchString(kind) {
				kind = "other"
			}
			w.Kind = &kind
			if slices.Contains(giveUpKinds, kind) {
				w.State, w.GaveUpAt = "gave_up", l.now() // a retry cannot fix it
			}
		}
		_ = l.Save(led)
	}
	counts := map[string]int{}
	for _, w := range led.Status {
		counts[w.State]++
	}
	if len(counts) > 0 && rep != nil {
		rep.IssueStatus = counts
	}
}

func (l *Line) sendEpicView(t *issues.Tracker, w *StatusWrite) (string, string, error) {
	commit := l.Integration().Commit
	if commit == "" {
		return "pending", "no_view", nil
	}
	r := current.BuildReport(l.Ctx, l.Project, commit, current.Options{Epic: w.EpicID, OnBranch: true})
	epics := r.FullEpics()
	if len(epics) == 0 {
		return "pending", "no_view", nil
	}
	text := current.EpicMarkdown(epics[0], commit, rules.EpicViewLimit())
	a, err := t.EpicView(int64(w.Issue), w.Repository, w.EpicID, commit, text)
	return a.Status, a.Kind, err
}

func (l *Line) questionPosted(led *Ledger, w *StatusWrite) {
	e := led.Slices[deref(w.SliceID)]
	if e == nil || e.Ticket() == "" {
		return
	}
	t, err := work.At(l.Project, e.Ticket(), work.Env{Now: l.Now, Getenv: l.Getenv})
	if err != nil {
		return
	}
	_, _ = t.Update(func(c *work.Cell) error {
		if c.SpecQuestion == nil || c.SpecQuestion.Ask == nil {
			return errNoChange
		}
		if _, posted := c.SpecQuestion.Ask.Rest["posted_at"]; posted {
			return errNoChange
		}
		ask := c.SpecQuestion.Ask
		if ask.Rest == nil {
			ask.Rest = store.Rest{}
		}
		delete(ask.Rest, "problem")
		at, _ := json.Marshal(l.now())
		ask.Rest["posted_at"] = at
		return nil
	})
}

var errNoChange = fmt.Errorf("no change")

// StatusSummary is the status updates to slices' issues waiting to reach GitHub, and any given up.
func (l *Line) StatusSummary() map[string]int {
	out := map[string]int{}
	for _, w := range l.Read().Status {
		switch w.State {
		case "pending":
			out["waiting"]++
		case "gave_up":
			out["gave_up"]++
		}
	}
	return out
}

// StatusDue is which slices' issues may be behind what this Factory knows, as ticket -> stage ("" -> "pending" when a
// write still waits). Reads the ledger and each such ticket's cell.json only.
func (l *Line) StatusDue(led *Ledger) map[string]string {
	due := map[string]string{}
	for _, w := range led.Status {
		if w.State == "pending" {
			due[""] = "pending"
			break
		}
	}
	for _, e := range led.Slices {
		if e.Source != "github" || e.Issue == nil || e.DispatchedAt == nil || e.Integrated != nil || e.TicketID == nil {
			continue
		}
		ticket := *e.TicketID
		stage := "gone"
		path := store.In(l.Project).Ticket(ticket, "cell.json")
		var c struct {
			Stage string     `json:"stage"`
			Rest  store.Rest `json:"-"`
		}
		if err := store.Read(path, &c); err == nil {
			stage = c.Stage
		} else if _, statErr := os.Stat(path); statErr == nil {
			stage = ""
		}
		if (stage == "merged" || stage == "blocked" || stage == "gone") && led.StatusSynced[ticket] != stage {
			due[ticket] = stage
		}
	}
	return due
}

// SyncStatus brings the slices' issues level with this Factory's own line, for work a person drove in the conversation:
// the plan with its state changes recorded, then the status writes. Done only when StatusDue says an issue may be behind.
func (l *Line) SyncStatus() (bool, map[string]int, error) {
	if len(l.StatusDue(l.Read())) == 0 {
		return false, nil, nil
	}
	rep := &Report{}
	err := l.Locked("status", func() error {
		if _, err := l.PlanFor(nil, true, nil); err != nil {
			return err
		}
		l.SendStatus(rep)
		led := l.Read()
		looked := map[string]string{}
		for t, s := range l.StatusDue(led) {
			if t != "" {
				looked[t] = s
			}
		}
		if len(looked) > 0 {
			if led.StatusSynced == nil {
				led.StatusSynced = map[string]string{}
			}
			for t, s := range looked {
				led.StatusSynced[t] = s
			}
			return l.Save(led)
		}
		return nil
	})
	return true, rep.IssueStatus, err
}

// Asked is what posting a ticket's question on its slice's issue came to.
type Asked struct {
	Posted     bool    `json:"posted"`
	Issue      *int    `json:"issue"`
	Repository *string `json:"repository"`
	Problem    *string `json:"problem"`
}

// AskProduct posts a ticket's question on its slice's issue now, on a person's word (decide do <ticket> ask): the write
// is queued and tried at once. A slice with no GitHub issue has nothing to post; a write that fails stays queued.
func (l *Line) AskProduct(ticket string) (*Asked, error) {
	out := &Asked{}
	err := l.Locked("decide", func() error {
		led := l.Read()
		var e *Entry
		for _, k := range sortedKeys(led.Slices) {
			if deref(led.Slices[k].TicketID) == ticket {
				e = led.Slices[k]
				break
			}
		}
		if e == nil || e.Source != "github" || e.Issue == nil || e.Repository == nil {
			return nil
		}
		c := l.readCell(ticket)
		var question *string
		if c != nil && c.SpecQuestion != nil {
			question = ptr(c.SpecQuestion.Text)
		}
		refs := []string{fmt.Sprintf("%s@r%d", e.SliceID, e.Revision)}
		l.queueStatus(led, e, "question", refs, question)
		if err := l.Save(led); err != nil {
			return err
		}
		l.SendStatus(nil)
		w := l.Read().Status[outboxKey("question", *e.Repository, fmt.Sprint(*e.Issue), refs[0])]
		out.Issue, out.Repository = e.Issue, e.Repository
		out.Posted = w != nil && w.State == "done"
		if !out.Posted {
			problem := "the write is not recorded"
			if w != nil {
				problem = "the write is " + w.State
				if w.Kind != nil {
					problem += ", " + *w.Kind
				}
			}
			out.Problem = &problem
			if t, err := work.At(l.Project, ticket, work.Env{Now: l.Now, Getenv: l.Getenv}); err == nil {
				_, _ = t.Update(func(c *work.Cell) error {
					if c.SpecQuestion == nil || c.SpecQuestion.Ask == nil {
						return errNoChange
					}
					if c.SpecQuestion.Ask.Rest == nil {
						c.SpecQuestion.Ask.Rest = store.Rest{}
					}
					c.SpecQuestion.Ask.Rest["problem"], _ = json.Marshal(problem)
					return nil
				})
			}
		}
		return nil
	})
	return out, err
}

// ---- M20 A1: the claim on a slice's issue, just before its ticket is opened ----

// claim claims the slice's issue for this Factory. "" when this Factory holds it now; otherwise the reason nothing was
// started. With takeOver (an engineer's explicit word only), every earlier claim stops holding, and the issue says so.
func (l *Line) claim(led *Ledger, e *Entry, takeOver bool) string {
	t, err := l.tracker("github")
	var a issues.SliceClaim
	if err == nil {
		token := l.claimToken(e.SliceID, true)
		a, err = t.SliceClaim(int64(deref(e.Issue)), issues.ClaimRequest{Repository: deref(e.Repository), SliceID: e.SliceID, Token: token, Revision: e.Revision,
			StaleBefore: l.staleBefore(), BranchActiveAt: l.branchActiveAt(deref(e.Issue)), TakeOver: takeOver})
	}
	if reason, ok := asRefusal(err); ok && a.Status == "" {
		a.Status, a.Reason = "refused", reason
	}
	e.ClaimRefused = nil
	holder := a.Holder
	if holder == nil {
		holder = &issues.ClaimHolderView{}
	}
	switch a.Status {
	case "won":
		e.Claim = &Claim{Revision: e.Revision, CommentID: holder.CommentID, Login: nilIfEmpty(holder.Login), At: nilIfEmpty(holder.At), ClaimedAt: l.now(), Notes: []string{}}
		for _, pair := range []struct {
			h     *issues.ClaimHolderView
			words string
			stale bool
		}{{a.TakenOverFrom, "Taken over from", false}, {a.StaleHolder, "Taken from", true}} {
			if pair.h == nil {
				continue
			}
			note := fmt.Sprintf("%s @%s, whose claim dated from %s", pair.words, pair.h.Login, rules.ClaimTime(pair.h.At))
			if pair.stale {
				note += " and had no activity since " + rules.ClaimTime(pair.h.ActiveAt)
			}
			e.Claim.Notes = append(e.Claim.Notes, note+".")
		}
		for _, pr := range a.PullRequests {
			if pr.Login != holder.Login {
				e.Claim.Notes = append(e.Claim.Notes, fmt.Sprintf("An open pull request for %s already exists: #%d by @%s. Look at it before building a second copy.",
					e.SliceID, pr.Number, pr.Login))
			}
		}
		e.ClaimLost, e.HeldBy = nil, nil
		_ = l.Save(led)
		return ""
	case "lost":
		who := "another account"
		if holder.Login != "" {
			who = "@" + holder.Login
		}
		reason := fmt.Sprintf("%s is being built by %s since %s. Nothing was started here.", e.SliceID, who, rules.ClaimTime(holder.At))
		e.ClaimLost, _ = json.Marshal(map[string]any{"revision": e.Revision, "by": nilIfEmpty(holder.Login), "at": nilIfEmpty(holder.At), "noted_at": l.now()})
		e.HeldBy = &Holder{Login: nilIfEmpty(holder.Login), Since: nilIfEmpty(holder.At), ActiveAt: nilIfEmpty(holder.At), Revision: ptr(holder.Revision), Issue: e.Issue}
		if a.Claim != nil && a.Claim.CommentID != nil && !a.Withdrawn {
			l.queueWithdraw(led, e, *a.Claim.CommentID, "lost")
		}
		l.Emit(led, "intake.refused", AboutEntry(e), map[string]any{"problems": []string{reason}})
		_ = l.Save(led)
		return reason
	case "refused":
		if a.Kind == "not_open" || a.Kind == "changed" || a.Kind == "moved" {
			e.ClaimRefused = ptr(true)
		}
		why := a.Reason
		if why == "" {
			why = "its issue could not be claimed."
		}
		reason := fmt.Sprintf("%s was not started: %s", e.SliceID, why)
		l.Emit(led, "intake.refused", AboutEntry(e), map[string]any{"problems": []string{reason}})
		_ = l.Save(led)
		return reason
	}
	kind := orDefault(a.Kind, "no answer")
	return fmt.Sprintf("GitHub could not be reached to claim %s on issue #%d (%s), so it was not started and nothing was made. Pull again when GitHub answers.",
		e.SliceID, deref(e.Issue), kind)
}

// ---- 0.34.0: a person's amendment of a slice's spec, told to the product manager ----

type told struct {
	Problem  string `json:"problem,omitzero"`
	Attempts int    `json:"attempts,omitzero"`
	GaveUp   bool   `json:"gave_up,omitzero"`
	Issue    *int   `json:"issue,omitzero"`
	Ticket   string `json:"ticket,omitzero"`
}

func toldDue(raw jsontext.Value) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	var t told
	return json.Unmarshal(raw, &t) == nil && t.Problem != "" && !t.GaveUp
}

func (l *Line) toldProblem(raw jsontext.Value, problem string) jsontext.Value {
	var t told
	_ = json.Unmarshal(raw, &t)
	out := map[string]any{"problem": cut(problem, 300), "attempts": t.Attempts + 1, "at": l.now()}
	if t.Attempts+1 >= statusTries {
		out["gave_up"] = true
	}
	data, _ := json.Marshal(out, json.Deterministic(true))
	return data
}

func (l *Line) toldDone(extra map[string]any) jsontext.Value {
	out := map[string]any{"at": l.now()}
	for k, v := range extra {
		out[k] = v
	}
	data, _ := json.Marshal(out, json.Deterministic(true))
	return data
}

func quoted(text string, limit int) string {
	said := strings.TrimSpace(rules.Quiet(text, limit))
	lines := strings.Split(said, "\n")
	for i := range lines {
		lines[i] = "> " + lines[i]
	}
	return strings.Join(lines, "\n")
}

func oneLine(text string, limit int) string {
	return strings.Join(strings.Fields(rules.Quiet(text, limit)), " ")
}

func amendmentLabel(sliceID string, a *work.Amendment) string {
	label := sliceID
	var base int
	if json.Unmarshal(a.BaseRevision, &base) == nil && len(a.BaseRevision) > 0 && string(a.BaseRevision) != "null" {
		label += fmt.Sprintf(" r%d", base)
	}
	return label + fmt.Sprintf(" + amendment %d", a.N)
}

func movedText(m work.Move) string {
	var ids []string
	for _, id := range m.IDs {
		ids = append(ids, oneLine(id, 20))
	}
	return strings.Join(ids, ", ")
}

func decidedOn(a *work.Amendment) string {
	if a.DecidedAt != "" {
		return a.DecidedAt
	}
	return a.At
}

var backticksRE = regexp.MustCompile("`+")

func amendmentComment(sliceID, ticket string, a *work.Amendment) string {
	by := orDefault(oneLine(a.By, 80), "a person")
	lines := []string{fmt.Sprintf("A person running the MACH Factory decided about %s while it was being built (ticket %s). Their decision is recorded as %s, "+
		"and the work carries on with the amended spec. Nothing waits for you.", sliceID, ticket, amendmentLabel(sliceID, a)), "",
		fmt.Sprintf("Decided by %s on %s. Their words, quoted as written:", by, oneLine(decidedOn(a), 40)), "", quoted(a.Words, 4000), "",
		"What changed in the spec, as the contract engineer summarized it:", "", quoted(a.Summary, 1000)}
	if len(a.Moved) > 0 {
		lines = append(lines, "", "Moved out of this slice:")
		for _, m := range a.Moved {
			var t told
			_ = json.Unmarshal(m.Told, &t)
			where := "MACH tells it on the next pull"
			if t.Issue != nil {
				where = fmt.Sprintf("told on its issue #%d", *t.Issue)
			} else if t.Ticket != "" {
				where = fmt.Sprintf("a follow-up ticket, %s, keeps them", oneLine(t.Ticket, 40))
			}
			lines = append(lines, fmt.Sprintf("- %s to %s (%s)", movedText(m), oneLine(m.To, 40), where))
		}
	}
	if len(a.EffectsAdded) > 0 {
		lines = append(lines, "", "Added to Effects on shipped behaviour:")
		for i, e := range a.EffectsAdded {
			if i == 20 {
				break
			}
			lines = append(lines, "- "+oneLine(e, 200))
		}
	}
	diff := rules.Quiet(a.Diff, 20000)
	longest := 0
	for _, run := range backticksRE.FindAllString(diff, -1) {
		longest = max(longest, len(run))
	}
	fence := strings.Repeat("`", max(4, longest+1))
	lines = append(lines, "", fmt.Sprintf("If you disagree, publish a new revision of %s in Product Studio. MACH does not put it over the work in progress: "+
		"a person on the Factory's side decides, and sees this amendment.", sliceID), "",
		"<details><summary>The difference in the spec</summary>", "", fence+"diff", diff, fence, "", "</details>", "",
		fmt.Sprintf("The full difference is in the record of ticket %s.", ticket))
	return strings.Join(lines, "\n")
}

func movedComment(sliceID string, a *work.Amendment, m work.Move, followUp bool) string {
	target := oneLine(m.To, 40)
	lines := []string{fmt.Sprintf("A person running the MACH Factory moved requirements from %s to %s while %s was being built: %s. %s no longer builds them. "+
		"The decision is recorded as %s.", sliceID, target, sliceID, movedText(m), sliceID, amendmentLabel(sliceID, a)), "",
		fmt.Sprintf("Decided by %s on %s. Their words, quoted as written:", orDefault(oneLine(a.By, 80), "a person"), oneLine(decidedOn(a), 40)), "",
		quoted(a.Words, 4000), "", "What changed, as the contract engineer summarized it:", "", quoted(a.Summary, 1000)}
	if followUp {
		lines = append(lines, "", fmt.Sprintf("%s has no issue in this Factory, so MACH filed this ticket to keep the moved requirements until %s carries them.", target, target))
	}
	return strings.Join(lines, "\n")
}

func undoneComment(sliceID, ticket string, a *work.Amendment) string {
	u := a.Undone
	lines := []string{fmt.Sprintf("%s was undone by %s on %s. The spec of ticket %s is back as it was before it, and the ticket is planned again.",
		amendmentLabel(sliceID, a), orDefault(oneLine(u.By, 80), "a person"), oneLine(u.At, 40), ticket)}
	if u.Words != nil && strings.TrimSpace(*u.Words) != "" {
		lines = append(lines, "", "Their words, quoted as written:", "", quoted(*u.Words, 4000))
	}
	var moved []string
	for _, m := range a.Moved {
		if t := movedText(m); t != "" {
			moved = append(moved, t)
		}
	}
	if len(moved) > 0 {
		lines = append(lines, "", fmt.Sprintf("The requirements it had moved out (%s) are back in %s.", strings.Join(moved, "; "), sliceID))
	}
	return strings.Join(lines, "\n")
}

// post is one write through the ticket station: the comment on a GitHub issue (with labels to take off), or a new ticket.
func (l *Line) post(provider, issue string, remove []string, body string, create string) (bool, string, string) {
	t, err := l.tracker(provider)
	if err != nil {
		return false, err.Error(), ""
	}
	if create != "" {
		made, err := t.Create(create, body, nil, "")
		if err != nil {
			return false, err.Error(), ""
		}
		return true, "", made.TicketID
	}
	if _, err := t.Update(issue, issues.Change{Comment: body, Remove: remove}); err != nil {
		return false, err.Error(), ""
	}
	return true, "", ""
}

func (l *Line) questionLabelOn(led *Ledger, repository string, issue int) bool {
	found := false
	for _, w := range led.Status {
		if w.Moment != "question" || w.Issue != issue || w.Repository != repository {
			continue
		}
		switch w.State {
		case "done":
			found = true
		case "pending":
			w.State, w.Kind, w.DoneAt, w.Outcome = "superseded", nil, ptr(l.now()), "a person decided here"
			_ = l.Save(led)
		}
	}
	return found
}

// TellAmendments tells the product manager of each amendment not told yet, on every ticket or on one. It never waits for
// anyone and never fails: what could not be told is recorded in the ticket's cell.json and tried again on the next pull.
func (l *Line) TellAmendments(rep *Report, ticket string) map[string]int {
	counts := map[string]int{"told": 0, "problems": 0}
	var tickets []string
	if ticket != "" {
		tickets = []string{ticket}
	} else if all, err := work.List(l.Project, work.Env{Now: l.Now, Getenv: l.Getenv}); err == nil {
		for _, t := range all {
			tickets = append(tickets, t.ID)
		}
	}
	_ = l.Locked("tell", func() error {
		led := l.Read()
		for _, id := range tickets {
			if c := l.readCell(id); c != nil && len(c.Amendments) > 0 {
				l.tellTicket(led, id, counts)
			}
		}
		return nil
	})
	if rep != nil && counts["told"]+counts["problems"] > 0 {
		rep.AmendmentsTold = counts
	}
	return counts
}

func (l *Line) tellTicket(led *Ledger, ticket string, counts map[string]int) {
	t, err := work.At(l.Project, ticket, work.Env{Now: l.Now, Getenv: l.Getenv})
	if err != nil {
		counts["problems"]++
		return
	}
	c := l.readCell(ticket)
	var entry *Entry
	for _, k := range sortedKeys(led.Slices) {
		if deref(led.Slices[k].TicketID) == ticket {
			entry = led.Slices[k]
		}
	}
	sliceID := deref(c.SliceID)
	if c.Product != nil && sliceID == "" {
		sliceID = c.Product.SliceID
	}
	if sliceID == "" && entry != nil {
		sliceID = entry.SliceID
	}
	sliceID = orDefault(sliceID, ticket)
	var number *int
	var repository string
	if entry != nil && entry.Source == "github" {
		number, repository = entry.Issue, deref(entry.Repository)
	} else if c.Product != nil {
		var issue struct {
			Number     *int   `json:"number"`
			Repository string `json:"repository"`
		}
		if raw, ok := c.Product.Rest["issue"]; ok && json.Unmarshal(raw, &issue) == nil {
			number, repository = issue.Number, issue.Repository
		}
	}
	onGitHub := number != nil && rules.IsRepository(repository)
	url := ""
	if onGitHub {
		url, _ = rules.IssueURL(repository, *number)
	}
	count := func(ok bool) {
		if ok {
			counts["told"]++
		} else {
			counts["problems"]++
		}
	}
	update := func(n int, change func(a *work.Amendment)) {
		_, _ = t.Update(func(c *work.Cell) error {
			for i := range c.Amendments {
				if c.Amendments[i].N == n {
					change(&c.Amendments[i])
				}
			}
			return nil
		})
	}
	skipped := func(why string) jsontext.Value { return l.toldDone(map[string]any{"skipped": why}) }
	for i := range c.Amendments {
		a := c.Amendments[i]
		n := a.N
		if a.Undone != nil {
			var tt told
			_ = json.Unmarshal(a.Told, &tt)
			posted := tt.Issue != nil
			undoneTold := a.Undone.Rest["told"]
			due := toldDue(a.Told) || toldDue(undoneTold)
			for _, m := range a.Moved {
				due = due || toldDue(m.Told)
			}
			if !posted && due {
				s := skipped("It was undone before the product manager was told.")
				update(n, func(x *work.Amendment) {
					x.Told = s
					if x.Undone != nil {
						if x.Undone.Rest == nil {
							x.Undone.Rest = store.Rest{}
						}
						x.Undone.Rest["told"] = s
					}
					for j := range x.Moved {
						if toldDue(x.Moved[j].Told) {
							x.Moved[j].Told = s
						}
					}
				})
				undoneTold = s
			}
			if posted && toldDue(undoneTold) {
				var value jsontext.Value
				ok := true
				if onGitHub {
					var problem string
					ok, problem, _ = l.post("github", fmt.Sprint(*number), nil, undoneComment(sliceID, ticket, &a), "")
					if ok {
						value = l.toldDone(map[string]any{"issue": *number, "url": url})
					} else {
						value = l.toldProblem(undoneTold, problem)
					}
				} else {
					value = skipped("This slice has no GitHub issue, so nothing was posted.")
				}
				update(n, func(x *work.Amendment) {
					if x.Undone != nil {
						if x.Undone.Rest == nil {
							x.Undone.Rest = store.Rest{}
						}
						x.Undone.Rest["told"] = value
					}
				})
				count(ok)
			}
			for j, m := range a.Moved {
				var mt told
				_ = json.Unmarshal(m.Told, &mt)
				undoneMoved := m.Rest["undone_told"]
				if (mt.Issue == nil && mt.Ticket == "") || !toldDue(undoneMoved) {
					continue
				}
				provider, target := "", mt.Ticket
				if mt.Issue != nil {
					provider, target = "github", fmt.Sprint(*mt.Issue)
				}
				ok, problem, _ := l.post(provider, target, nil, undoneComment(sliceID, ticket, &a), "")
				value := l.toldDone(nil)
				if !ok {
					value = l.toldProblem(undoneMoved, problem)
				}
				update(n, func(x *work.Amendment) {
					if j < len(x.Moved) {
						if x.Moved[j].Rest == nil {
							x.Moved[j].Rest = store.Rest{}
						}
						x.Moved[j].Rest["undone_told"] = value
					}
				})
				count(ok)
			}
			continue
		}
		for j, m := range a.Moved {
			if !toldDue(m.Told) || len(m.IDs) == 0 {
				continue
			}
			var value jsontext.Value
			var ok bool
			target := led.Slices[m.To]
			if target != nil && target.Source == "github" && target.Issue != nil && target.Repository != nil {
				var problem string
				ok, problem, _ = l.post("github", fmt.Sprint(*target.Issue), nil, movedComment(sliceID, &a, m, false), "")
				if ok {
					u, _ := rules.IssueURL(*target.Repository, *target.Issue)
					value = l.toldDone(map[string]any{"issue": *target.Issue, "url": u})
				} else {
					value = l.toldProblem(m.Told, problem)
				}
			} else {
				title := cut(strings.Join(strings.Fields(fmt.Sprintf("%s: requirements moved from %s (%s)", oneLine(m.To, 40), sliceID, movedText(m))), " "), 200)
				var problem, made string
				ok, problem, made = l.post("", "", nil, movedComment(sliceID, &a, m, true), title)
				if ok && made != "" {
					value = l.toldDone(map[string]any{"ticket": made})
				} else {
					ok = false
					value = l.toldProblem(m.Told, orDefault(problem, "the ticket station did not say which ticket it filed"))
				}
			}
			update(n, func(x *work.Amendment) {
				if j < len(x.Moved) {
					x.Moved[j].Told = value
				}
			})
			a.Moved[j].Told = value
			count(ok)
		}
		if !toldDue(a.Told) {
			continue
		}
		if !onGitHub {
			update(n, func(x *work.Amendment) { x.Told = skipped("This slice has no GitHub issue, so nothing was posted.") })
			continue
		}
		var remove []string
		if l.questionLabelOn(led, repository, *number) {
			remove = []string{"mach:question"}
		}
		ok, problem, _ := l.post("github", fmt.Sprint(*number), remove, amendmentComment(sliceID, ticket, &a), "")
		value := l.toldDone(map[string]any{"issue": *number, "url": url})
		if !ok {
			value = l.toldProblem(a.Told, problem)
		}
		update(n, func(x *work.Amendment) { x.Told = value })
		count(ok)
	}
}
