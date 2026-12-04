package brief

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/studio/product"
)

// Technical needs (M17 A): what the product requires of whatever is built, said without technology. Evidence for the
// engineer who accepts the architecture decisions; a need never decides a technology. Not a gate: slices are marked
// ready without them. 0.38.1: needs.py.

// NeedQuestions is each kind's question, asked in the interview.
var NeedQuestions = map[string]string{
	"people":      "Who uses it, how many, from where, and at what busiest moment?",
	"data":        "What does it keep, how sensitive is that, and how long must it be kept?",
	"connections": "What must it work with that already exists?",
	"never":       "What must never happen, and what does it cost if it does?",
	"priority":    "When two qualities conflict (speed, cost, safety, ease of change), which wins?",
	"given":       "What is already decided outside this product?",
}

const needsNote = "A technical need says what the product requires of whatever is built, without technology. The engineer reads the " +
	"published needs when recording their decisions; only an accepted decision chooses a technology."

// CodeNeedKind is a kind that is not one of the six, or a given without who and when.
const CodeNeedKind = "need-invalid"

func needCommands(n Needs) []*cli.Command {
	c := n.command
	kind := strFlag("kind", "people, data, connections, never, priority or given", func(o *Options) *text { return &o.Kind })
	words := []flagSpec{
		strFlag("statement", "one or two sentences, no technology (a given may name one)", func(o *Options) *text { return &o.Statement }),
		strFlag("why", "why it matters, in one sentence", func(o *Options) *text { return &o.Why }),
		strFlag("said-by", "a given only: who decided it (a name or role, or a policy pack ID)", func(o *Options) *text { return &o.SaidBy }),
		strFlag("said-on", "a given only: the date it was said, such as 2026-11-21", func(o *Options) *text { return &o.SaidOn }),
	}
	return []*cli.Command{
		c(verb{name: "add", summary: "add a technical need (only on the product manager's word)", changes: true, flags: append([]flagSpec{kind}, words...), run: cmdNeedAdd}),
		c(verb{name: "set", summary: "change a need; a changed statement is a new revision (only on the product manager's word)", args: "<TN-NN>", min: 1, most: 1,
			changes: true, flags: words, run: cmdNeedSet}),
		c(verb{name: "retire", summary: "retire a need; it is never brought back (only on the product manager's word)", args: "<TN-NN>", min: 1, most: 1,
			changes: true, run: cmdNeedRetire}),
		c(verb{name: "none", summary: "record 'nothing to say' about a kind, so it is not asked again (only on the product manager's word)", changes: true,
			flags: []flagSpec{kind}, run: cmdNeedNone}),
		c(verb{name: "list", summary: "the needs, unanswered kinds, where they are published, and ADRs behind; changes nothing", run: cmdNeedList}),
		c(verb{name: "publish", summary: "publish the needs on the project's GitHub issue, or to the ready folder (only on the product manager's word)",
			changes: true, run: cmdNeedPublish}),
	}
}

func (e *env) needKind() (string, error) {
	if !e.o.Kind.set || !slices.Contains(product.NeedKinds, e.o.Kind.v) {
		return "", cli.Usagef("--kind is one of %s", strings.Join(product.NeedKinds, ", "))
	}
	return e.o.Kind.v, nil
}

// needFindings is the validator's own technology check of a need's statement. A given is exempt: it records a
// technology someone outside the product already decided. Errors refuse; warnings are returned.
func needFindings(ident, kind, statement string) ([]string, error) {
	if kind == "given" {
		return []string{}, nil
	}
	found := slice.NeedFindings(ident, statement)
	if errs := findingLines(found, "error"); len(errs) > 0 {
		return nil, refusal.Newf(CodeWording, "%s cannot be saved:\n  %s", ident, strings.Join(errs, "\n  ")).Then("Change the statement, then try again.")
	}
	out := findingLines(found, "")
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func needsChecked(items []product.Need, none []string, ident string) error {
	var problems []string
	for _, p := range rules.NeedProblems(product.NeedsForRules(items)) {
		if strings.HasPrefix(p, ident) || !strings.HasPrefix(p, "TN-") {
			problems = append(problems, p)
		}
	}
	problems = append(problems, rules.NeedsNoneProblems(product.NeedsForRules(items), none)...)
	if len(problems) > 0 {
		return refusal.Newf(CodeWording, "%s cannot be saved: %s.", ident, strings.Join(first(problems, 3), "; ")).Then("Change it, then try again.")
	}
	return nil
}

// saidBy is who said a given: a person's name or role in their words, or the ID of a policy pack that exists.
func (e *env) saidBy(value, ident string) (string, error) {
	t, err := oneLine(value, "said-by (who decided it: a name or role, or a policy pack ID)", ident)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(strings.ToUpper(t), "POL-") {
		var packs []string
		for _, p := range e.policyListing().Packs {
			if p.ID != nil {
				packs = append(packs, *p.ID)
			}
		}
		if !slices.Contains(packs, t) {
			has := " (it has none)."
			if len(packs) > 0 {
				slices.Sort(packs)
				has = fmt.Sprintf(" (it has %s).", strings.Join(packs, ", "))
			}
			return "", refusal.Newf(CodeNeedKind, "%s: %s is not a policy pack this project has%s", ident, t, has).
				Then("Name the pack's ID exactly, or the person or role who decided it.")
		}
	}
	return t, nil
}

var dayRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// saidOn is when a given was said: a date, not in the future.
func (e *env) saidOn(value, ident string) (string, error) {
	t := strings.Join(strings.Fields(value), " ")
	day, err := time.Parse("2006-01-02", t)
	if !dayRE.MatchString(t) || err != nil {
		return "", refusal.Newf(CodeNeedKind, "%s: '%s' is not a date such as 2026-11-21.", ident, t)
	}
	today := e.c.Now().UTC()
	if day.After(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)) {
		return "", refusal.Newf(CodeNeedKind, "%s: %s is in the future.", ident, t).Then("Give the date it was said.")
	}
	return t, nil
}

func findNeed(items []product.Need, ident string) (int, error) {
	for i, n := range items {
		if n.NeedID == ident {
			return i, nil
		}
	}
	var ids []string
	for _, n := range items {
		ids = append(ids, n.NeedID)
	}
	names := "none yet"
	if len(ids) > 0 {
		names = strings.Join(ids, ", ")
	}
	return 0, refusal.Newf(CodeNoSuchItem, "No technical need %s. The needs are: %s.", ident, names)
}

func (e *env) needPublishNote(ident, done string) string {
	return e.say(fmt.Sprintf("%s is %s here. Publish the technical needs to give them to the engineer (need publish).", ident, done),
		fmt.Sprintf("%s is %s here. Publish the technical needs to give them to the engineer.", ident, done))
}

func cmdNeedAdd(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	kind, err := e.needKind()
	if err != nil {
		return nil, err
	}
	o := e.o
	if !o.Statement.set || !o.Why.set {
		return nil, cli.Usagef("need add takes --kind, --statement and --why")
	}
	view, err := e.github()
	if err != nil {
		return nil, err
	}
	var item product.Need
	var warnings []string
	err = e.m.Commit("Adding the technical need", func(tx *product.Tx) error {
		if _, err := e.m.ReadProject(); err != nil {
			return err
		}
		items, none, err := e.m.ReadNeeds()
		if err != nil {
			return err
		}
		used := append([]string{}, view.Needs.UsedIDs...)
		for _, n := range items {
			used = append(used, n.NeedID)
		}
		ident := e.m.NextNumber("TN", used)
		item = product.Need{NeedID: ident, Kind: kind, Status: product.PrincipleActive, Revision: 1}
		if item.Statement, err = oneLine(o.Statement.v, "statement", ident); err != nil {
			return err
		}
		if item.Why, err = oneLine(o.Why.v, "why", ident); err != nil {
			return err
		}
		if kind == "given" {
			if !o.SaidBy.set || !o.SaidOn.set {
				return refusal.Newf(CodeNeedKind, "%s: a given says who decided it and when.", ident).Then(e.say("Give --said-by and --said-on.", "Say who decided it and when."))
			}
			by, err := e.saidBy(o.SaidBy.v, ident)
			if err != nil {
				return err
			}
			on, err := e.saidOn(o.SaidOn.v, ident)
			if err != nil {
				return err
			}
			item.SaidBy, item.SaidOn = &by, &on
		} else if o.SaidBy.set || o.SaidOn.set {
			return refusal.Newf(CodeNeedKind, "%s: only a given says who decided it and when.", ident)
		}
		if warnings, err = needFindings(ident, kind, item.Statement); err != nil {
			return err
		}
		none = slices.DeleteFunc(none, func(k string) bool { return k == kind }) // a need of a kind answers it
		items = append(items, item)
		if err := needsChecked(items, none, ident); err != nil {
			return err
		}
		return tx.PutNeeds(items, none)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"need": item, "warnings": warnings, "published": false, "factory_authorized": false, "note": e.needPublishNote(item.NeedID, "saved")}, nil
}

func cmdNeedSet(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	o := e.o
	var item product.Need
	warnings := []string{}
	err := e.m.Commit("Changing the technical need", func(tx *product.Tx) error {
		items, none, err := e.m.ReadNeeds()
		if err != nil {
			return err
		}
		i, err := findNeed(items, e.c.Arg(0))
		if err != nil {
			return err
		}
		n := &items[i]
		ident := n.NeedID
		if n.Status == product.PrincipleRetired {
			return refusal.Newf(CodeRetired, "%s is retired, so it is not changed.", ident).Then("Add a new need instead.")
		}
		if n.Kind != "given" && (o.SaidBy.set || o.SaidOn.set) {
			return refusal.Newf(CodeNeedKind, "%s: only a given says who decided it and when.", ident)
		}
		if o.Why.set {
			if n.Why, err = oneLine(o.Why.v, "why", ident); err != nil {
				return err
			}
		}
		if o.SaidBy.set {
			by, err := e.saidBy(o.SaidBy.v, ident)
			if err != nil {
				return err
			}
			n.SaidBy = &by
		}
		if o.SaidOn.set {
			on, err := e.saidOn(o.SaidOn.v, ident)
			if err != nil {
				return err
			}
			n.SaidOn = &on
		}
		if o.Statement.set {
			statement, err := oneLine(o.Statement.v, "statement", ident)
			if err != nil {
				return err
			}
			if warnings, err = needFindings(ident, n.Kind, statement); err != nil {
				return err
			}
			if statement != n.Statement {
				// Its revision counts changes to what it says: an ADR that serves it names the revision it was written for.
				n.Statement, n.Revision = statement, n.Revision+1
			}
		}
		if err := needsChecked(items, none, ident); err != nil {
			return err
		}
		item = *n
		return tx.PutNeeds(items, none)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"need": item, "warnings": warnings, "published": false, "factory_authorized": false, "note": e.needPublishNote(item.NeedID, "changed")}, nil
}

func cmdNeedRetire(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	var item product.Need
	err := e.m.Commit("Retiring the technical need", func(tx *product.Tx) error {
		items, none, err := e.m.ReadNeeds()
		if err != nil {
			return err
		}
		i, err := findNeed(items, e.c.Arg(0))
		if err != nil {
			return err
		}
		if items[i].Status == product.PrincipleRetired {
			return refusal.Newf(CodeRetired, "%s is already retired.", items[i].NeedID)
		}
		items[i].Status = product.PrincipleRetired
		item = items[i]
		return tx.PutNeeds(items, none)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"need": item, "published": false, "factory_authorized": false, "note": e.needPublishNote(item.NeedID, "retired")}, nil
}

func cmdNeedNone(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	kind, err := e.needKind()
	if err != nil {
		return nil, err
	}
	changed := false
	err = e.m.Commit("Recording nothing to say about "+kind, func(tx *product.Tx) error {
		if _, err := e.m.ReadProject(); err != nil {
			return err
		}
		items, none, err := e.m.ReadNeeds()
		if err != nil {
			return err
		}
		var active []string
		for _, n := range items {
			if n.Kind == kind && n.Status == product.PrincipleActive {
				active = append(active, n.NeedID)
			}
		}
		if len(active) > 0 {
			return refusal.Newf(CodeNeedKind, "%s already has %s, so it is not 'nothing to say'.", kind, strings.Join(active, ", ")).
				Then("Retire them first if they no longer hold.")
		}
		if slices.Contains(none, kind) {
			return nil
		}
		changed = true
		return tx.PutNeeds(items, append(none, kind))
	})
	if err != nil {
		return nil, err
	}
	return Answer{"kind": kind, "nothing_to_say": true, "changed": changed, "published": false, "factory_authorized": false,
		"note": fmt.Sprintf("Nothing to say about %s: it is not asked again. Adding a need of this kind answers it instead.", kind)}, nil
}

// needsUnpublished reports whether the draft needs (or the kinds with nothing to say) differ from what was last
// published or taken.
func needsUnpublished(items []product.Need, none []string, set SetView) bool {
	if len(items) == 0 {
		return false
	}
	return set.Run || set.SHA256 != rules.NeedsSHA256(product.NeedsForRules(items)) || !sameKinds(none, set.None)
}

func sameKinds(a, b []string) bool {
	x, y := append([]string{}, a...), append([]string{}, b...)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// unansweredKinds are the kinds with no active need and not answered "nothing to say": the interview asks about these.
func unansweredKinds(items []product.Need, none []string) []string {
	answered := map[string]bool{}
	for _, n := range items {
		if n.Status == product.PrincipleActive {
			answered[n.Kind] = true
		}
	}
	for _, k := range none {
		answered[k] = true
	}
	out := []string{}
	for _, k := range product.NeedKinds {
		if !answered[k] {
			out = append(out, k)
		}
	}
	return out
}

// adrsBehind is the decision records whose serves header names a need at an older revision than the one published.
// Read from the project's own committed ADRs; nothing is reopened or changed.
func (e *env) adrsBehind(set SetView) []Answer {
	out := []Answer{}
	if len(set.PublishedRevisions) == 0 {
		return out
	}
	listing, err := adr.MainListing(e.c, e.c.Project, e.config().ADR, "")
	if err != nil {
		return out
	}
	for _, record := range listing.ADRs {
		if status := record.StatusText(); status == "rejected" || status == "superseded" {
			continue
		}
		for _, item := range record.Serves {
			if now, ok := set.PublishedRevisions[item.NeedID]; ok && item.Revision < now {
				out = append(out, Answer{"adr": record.ID, "file": record.File, "need_id": item.NeedID, "served_revision": item.Revision, "revision_now": now})
			}
		}
	}
	return out
}

// needsBlock is the needs block of status and need list.
func (e *env) needsBlock(items []product.Need, none []string, set SetView) Answer {
	changed := needsUnpublished(items, none, set)
	open := unansweredKinds(items, none)
	behind := e.adrsBehind(set)
	var next any
	switch {
	case set.NewerElsewhere:
		next = e.say("Someone else published a newer version of the technical needs on GitHub. Publishing yours replaces it, and theirs is kept; "+
			"to use theirs instead, take it (reconcile needs --take theirs).",
			"Someone else published a newer version of the technical needs on GitHub. Publishing yours replaces it, and theirs is kept; you can take theirs instead.")
	case set.Unfinished:
		next = e.say("Publishing the technical needs to GitHub stopped part way: publish them again to finish (need publish).",
			"Publishing the technical needs to GitHub stopped part way: publish them again to finish.")
	case changed:
		next = e.say("The technical needs have changes that are not published: publish them so the engineer gets them (need publish).",
			"The technical needs have changes that are not published: publish them so the engineer gets them.")
	case len(open) > 0:
		next = fmt.Sprintf("Not answered yet: %s. Each can be a need or 'nothing to say'.", strings.Join(open, ", "))
	case len(behind) > 0:
		var names []string
		for _, row := range behind {
			name, _ := row["file"].(string)
			if id, ok := row["adr"].(*string); ok && id != nil && *id != "" {
				name = *id
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		next = fmt.Sprintf("Decisions written for an older version of a need: %s. An engineer decides whether the change matters.", strings.Join(names, ", "))
	}
	active, retired := []string{}, []string{}
	for _, n := range items {
		if n.Status == product.PrincipleActive {
			active = append(active, n.NeedID)
		} else {
			retired = append(retired, n.NeedID)
		}
	}
	if none == nil {
		none = []string{}
	}
	return Answer{"active": active, "retired": retired, "nothing_to_say": none, "unanswered": open, "unpublished_changes": changed,
		"published": raw(set.View), "adrs_behind": behind, "next": next}
}

func cmdNeedList(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	items, none, err := e.m.ReadNeeds()
	if err != nil {
		return nil, err
	}
	view, err := e.github()
	if err != nil {
		return nil, err
	}
	var kinds []Answer
	for _, k := range product.NeedKinds {
		ids := []string{}
		for _, n := range items {
			if n.Kind == k && n.Status == product.PrincipleActive {
				ids = append(ids, n.NeedID)
			}
		}
		kinds = append(kinds, Answer{"kind": k, "question": NeedQuestions[k], "needs": ids, "nothing_to_say": slices.Contains(none, k)})
	}
	out := e.needsBlock(items, none, view.Needs)
	if items == nil {
		items = []product.Need{}
	}
	out["needs"], out["kinds"], out["note"], out["factory_authorized"] = items, kinds, needsNote, false
	return out, nil
}

func cmdNeedPublish(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	project, err := e.m.ReadProject()
	if err != nil {
		return nil, err
	}
	items, none, err := e.m.ReadNeeds()
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, refusal.New(CodeNothing, "There are no technical needs to publish.").Then(e.say("Add one first (need add).", "Add one first."))
	}
	active := 0
	for _, n := range items {
		if n.Status == product.PrincipleActive {
			active++
			if _, err := needFindings(n.NeedID, n.Kind, n.Statement); err != nil {
				return nil, err
			}
		}
	}
	if e.n.Publish == nil {
		return nil, notJoined("publishing to the project's issue or the ready folder")
	}
	saved, err := e.n.Publish(e.c, e.m, PublishSet{Kind: "needs", Project: project, Needs: items, None: none})
	if err != nil {
		return nil, err
	}
	out := publishedAnswer(saved)
	out["published"], out["active"], out["unanswered"], out["factory_authorized"] = true, active, unansweredKinds(items, none), false
	out["files"] = []string{saved.Folder + "/needs.json"}
	where := e.m.Relative(saved.Folder)
	if saved.SavedTo == "folder" {
		out["ways_on"] = []string{e.say(fmt.Sprintf("Commit the folder %s to the repository; the engineer reads it from the main branch.", where),
			"Add this folder to the project's repository; the engineer reads it from there.")}
		out["note"] = "Published to the folder. Nothing was sent to GitHub, no decision was taken and no work has started."
		return out, nil
	}
	// The architecture baseline reads the needs only from files committed on the main branch, so the folder is written too.
	out["ways_on"] = []string{e.say(fmt.Sprintf("Commit the folder %s to the repository's main branch; the engineers read the needs from there when they record their decisions.", where),
		"Add this folder to the project's repository; the engineers read the needs from there when they record their decisions.")}
	out["note"] = firstWarned(saved.Warned, fmt.Sprintf("Published on the project's issue (#%d) as version %d, and to the folder with the same version. "+
		"No decision was taken and no work has started.", deref(saved.Issue), deref(saved.Revision)))
	return out, nil
}
