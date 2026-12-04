package brief

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// Product principles (M13): one sentence each that must hold in every slice. 0.38.1: studio.py principle_*.

// Refusal codes of principles and needs.
const (
	CodeNoSuchItem   = "studio-no-such-item" // no principle or need with that ID
	CodeRetired      = "item-retired"        // a retired principle or need is not changed
	CodeWording      = "statement-refused"   // the validator's checks refuse the statement
	CodeMissingWords = "studio-words-missing"
	CodeNothing      = "nothing-to-publish"
)

const principlesNote = "A principle is one sentence that must hold in every slice. A principle added or changed binds slices marked ready " +
	"afterwards; slices answered under an older revision are named here, and work the builders already took is never restarted."

func principleCommands(n Needs) []*cli.Command {
	c := n.command
	words := func(set bool) []flagSpec {
		return []flagSpec{
			strFlag("title", "the principle's title", func(o *Options) *text { return &o.Title }),
			strFlag("statement", "one sentence with MUST, MUST NOT, SHALL, SHALL NOT or REQUIRED, and no technology", func(o *Options) *text { return &o.Statement }),
			strFlag("reason", "why it holds, in one sentence", func(o *Options) *text { return &o.Reason }),
		}
	}
	return []*cli.Command{
		c(verb{name: "add", summary: "add a principle (only on the product manager's word)", changes: true, flags: words(false), run: cmdPrincipleAdd}),
		c(verb{name: "set", summary: "change a principle; a changed statement is a new revision (only on the product manager's word)", args: "<PP-NN>",
			min: 1, most: 1, changes: true, flags: words(true), run: cmdPrincipleSet}),
		c(verb{name: "retire", summary: "retire a principle; slices no longer answer it (only on the product manager's word)", args: "<PP-NN>", min: 1, most: 1,
			changes: true, run: cmdPrincipleRetire}),
		c(verb{name: "list", summary: "the principles, where they are published, and slices answered under older ones; changes nothing", run: cmdPrincipleList}),
		c(verb{name: "publish", summary: "publish the principles on the project's GitHub issue, or to the ready folder (only on the product manager's word)",
			changes: true, run: cmdPrinciplePublish}),
	}
}

// oneLine is a value on one line; an empty one is refused.
func oneLine(value, what, ident string) (string, error) {
	t := strings.Join(strings.Fields(value), " ")
	if t == "" {
		return "", refusal.Newf(CodeMissingWords, "%s needs a %s.", ident, what).Then("Give it in words.")
	}
	return t, nil
}

func findingLines(found []slice.Finding, severity string) []string {
	var out []string
	for _, f := range found {
		if severity == "" || f.Severity == severity {
			out = append(out, fmt.Sprintf("%s [%s]", f.Message, f.Rule))
		}
	}
	return out
}

// principleFindings is the spec validator's own checks of an absolute statement: errors refuse, warnings are returned.
func principleFindings(ident, statement string) ([]string, error) {
	found := slice.StatementFindings(ident, statement)
	if errs := findingLines(found, "error"); len(errs) > 0 {
		return nil, refusal.Newf(CodeWording, "%s cannot be saved:\n  %s", ident, strings.Join(errs, "\n  ")).Then("Change the statement, then try again.")
	}
	out := findingLines(found, "")
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func principlesChecked(items []product.Principle, ident string) error {
	var problems []string
	for _, p := range product.PrincipleProblems(items) {
		if strings.HasPrefix(p, ident) || !strings.HasPrefix(p, "PP-") {
			problems = append(problems, p)
		}
	}
	if len(problems) > 0 {
		return refusal.Newf(CodeWording, "%s cannot be saved: %s.", ident, strings.Join(first(problems, 3), "; ")).Then("Change it, then try again.")
	}
	return nil
}

func first(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func findPrinciple(items []product.Principle, ident string) (int, error) {
	for i, p := range items {
		if p.ID == ident {
			return i, nil
		}
	}
	var ids []string
	for _, p := range items {
		ids = append(ids, p.ID)
	}
	names := "none yet"
	if len(ids) > 0 {
		names = strings.Join(ids, ", ")
	}
	return 0, refusal.Newf(CodeNoSuchItem, "No principle %s. The principles are: %s.", ident, names)
}

func cmdPrincipleAdd(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	o := e.o
	if !o.Title.set || !o.Statement.set || !o.Reason.set {
		return nil, cli.Usagef("principle add takes --title, --statement and --reason")
	}
	view, err := e.github()
	if err != nil {
		return nil, err
	}
	var item product.Principle
	var warnings []string
	err = e.m.Commit("Adding the principle", func(tx *product.Tx) error {
		if _, err := e.m.ReadProject(); err != nil {
			return err
		}
		items, err := e.m.ReadPrinciples()
		if err != nil {
			return err
		}
		used := append([]string{}, view.Principles.UsedIDs...)
		for _, p := range items {
			used = append(used, p.ID)
		}
		ident := e.m.NextNumber("PP", used)
		item = product.Principle{ID: ident, Status: product.PrincipleActive, Revision: 1}
		for _, f := range []struct {
			to          *string
			value, what string
		}{{&item.Title, o.Title.v, "title"}, {&item.Statement, o.Statement.v, "statement"}, {&item.Reason, o.Reason.v, "reason"}} {
			if *f.to, err = oneLine(f.value, f.what, ident); err != nil {
				return err
			}
		}
		if warnings, err = principleFindings(ident, item.Statement); err != nil {
			return err
		}
		items = append(items, item)
		if err := principlesChecked(items, ident); err != nil {
			return err
		}
		return tx.PutPrinciples(items)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"principle": item, "warnings": warnings, "published": false, "factory_authorized": false,
		"note": e.say(item.ID+" is saved here. Publish the principles to give them to the builders (principle publish).",
			item.ID+" is saved here. Publish the principles to give them to the builders.")}, nil
}

func cmdPrincipleSet(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	o := e.o
	var item product.Principle
	warnings := []string{}
	err := e.m.Commit("Changing the principle", func(tx *product.Tx) error {
		items, err := e.m.ReadPrinciples()
		if err != nil {
			return err
		}
		i, err := findPrinciple(items, e.c.Arg(0))
		if err != nil {
			return err
		}
		p := &items[i]
		if p.Status == product.PrincipleRetired {
			return refusal.Newf(CodeRetired, "%s is retired, so it is not changed.", p.ID).Then("Add a new principle instead.")
		}
		if o.Title.set {
			if p.Title, err = oneLine(o.Title.v, "title", p.ID); err != nil {
				return err
			}
		}
		if o.Reason.set {
			if p.Reason, err = oneLine(o.Reason.v, "reason", p.ID); err != nil {
				return err
			}
		}
		if o.Statement.set {
			statement, err := oneLine(o.Statement.v, "statement", p.ID)
			if err != nil {
				return err
			}
			if warnings, err = principleFindings(p.ID, statement); err != nil {
				return err
			}
			if statement != p.Statement {
				// Its revision counts changes to what it says: every slice quotes the statement and names the revision.
				p.Statement, p.Revision = statement, p.Revision+1
			}
		}
		if err := principlesChecked(items, p.ID); err != nil {
			return err
		}
		item = *p
		return tx.PutPrinciples(items)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"principle": item, "warnings": warnings, "published": false, "factory_authorized": false,
		"note": e.say(item.ID+" is changed here. Publish the principles to give the change to the builders (principle publish).",
			item.ID+" is changed here. Publish the principles to give the change to the builders.")}, nil
}

func cmdPrincipleRetire(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	var item product.Principle
	err := e.m.Commit("Retiring the principle", func(tx *product.Tx) error {
		items, err := e.m.ReadPrinciples()
		if err != nil {
			return err
		}
		i, err := findPrinciple(items, e.c.Arg(0))
		if err != nil {
			return err
		}
		if items[i].Status == product.PrincipleRetired {
			return refusal.Newf(CodeRetired, "%s is already retired.", items[i].ID)
		}
		items[i].Status = product.PrincipleRetired
		item = items[i]
		return tx.PutPrinciples(items)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"principle": item, "published": false, "factory_authorized": false,
		"note": e.say(item.ID+" is retired here; slices no longer answer it. Publish the principles to tell the builders (principle publish).",
			item.ID+" is retired here; slices no longer answer it. Publish the principles to tell the builders.")}, nil
}

// principlesUnpublished reports whether the draft principles differ from what was last published or taken.
func principlesUnpublished(items []product.Principle, set SetView) bool {
	return len(items) > 0 && (set.Run || set.SHA256 != rules.PrinciplesSHA256(product.PrinciplesForRules(items)))
}

// PrincipleRowRE and NotAssessedRowRE are the two forms of a row of a spec's Principles section, read without judging
// the spec (the validator's own row forms, unexported in internal/slice principles.go).
var (
	PrincipleRowRE   = regexp.MustCompile(`^[-*+]\s+\*\*(PP-\d{2,})\*\*\s+\(revision (\d{1,6})\):\s+"(.*)"\s+\*\*(Applies|Does not apply|Exception):\*\*\s*(.*)$`)
	NotAssessedRowRE = regexp.MustCompile(`^[-*+]\s+\*\*(PP-\d{2,})\*\*\s+\(revision (\d{1,6})\):\s+"(.*)"\s+\*\*Not assessed:\*\*\s*(.*)$`)
)

// PrincipleFlags is how a slice's spec stands against the principles now: rows answered under an older revision,
// active principles it does not answer, rows for retired ones, rows not assessed.
type PrincipleFlags struct {
	AnsweredUnderOlder bool     `json:"answered_under_older"`
	Older              []string `json:"older"`
	Unanswered         []string `json:"unanswered"`
	Retired            []string `json:"retired"`
	NotAssessed        []string `json:"not_assessed"`
	Note               *string  `json:"note"`
}

// principleFlags is nil for a project with no principles or a slice with no spec yet.
func (e *env) principleFlags(s *product.Slice, current []product.Principle) *PrincipleFlags {
	if len(current) == 0 {
		return nil
	}
	spec, err := e.m.SpecOf(s.SliceID)
	if err != nil || spec == "" {
		return nil
	}
	data, err := os.ReadFile(spec)
	if err != nil {
		return nil
	}
	answered := map[string]int{}
	var notAssessed []string
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		m := PrincipleRowRE.FindStringSubmatch(line)
		if m == nil {
			if un := NotAssessedRowRE.FindStringSubmatch(line); un != nil {
				m = un
				notAssessed = append(notAssessed, un[1])
			}
		}
		if m != nil {
			answered[m[1]], _ = strconv.Atoi(m[2])
		}
	}
	known := map[string]product.Principle{}
	for _, p := range current {
		known[p.ID] = p
	}
	f := &PrincipleFlags{Older: []string{}, Unanswered: []string{}, Retired: []string{}}
	for id, rev := range answered {
		if p, ok := known[id]; ok {
			if p.Status == product.PrincipleActive && rev < p.Revision {
				f.Older = append(f.Older, id)
			}
			if p.Status == product.PrincipleRetired {
				f.Retired = append(f.Retired, id)
			}
		}
	}
	for _, p := range current {
		if _, ok := answered[p.ID]; p.Status == product.PrincipleActive && !ok {
			f.Unanswered = append(f.Unanswered, p.ID)
		}
	}
	if len(f.Unanswered) > 0 && !s.Editable() && e.n.Import.NotAssessedReady != nil {
		// M21: a principle that came with a project brought in after this slice was marked ready is not assessed for it.
		listed := e.n.Import.NotAssessedReady(e.m.Project)
		var still []string
		for _, id := range f.Unanswered {
			if listed[[2]string{s.SliceID, id}] {
				notAssessed = append(notAssessed, id)
			} else {
				still = append(still, id)
			}
		}
		f.Unanswered = append([]string{}, still...)
	}
	sort.Strings(f.Older)
	sort.Strings(f.Unanswered)
	sort.Strings(f.Retired)
	f.NotAssessed = uniqueSorted(notAssessed)
	f.AnsweredUnderOlder = len(f.Older) > 0
	if len(f.Older)+len(f.Unanswered) > 0 {
		how := "; to change it, reopen it. Work the builders already took is not restarted."
		if s.Editable() {
			how = " in the interview."
		}
		note := fmt.Sprintf("%s was answered under older principles (%s). Check its answers%s", s.SliceID, strings.Join(append(append([]string{}, f.Older...), f.Unanswered...), ", "), how)
		f.Note = &note
	}
	return f
}

func uniqueSorted(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// principlesStatus is the principles block of status and principle list.
func (e *env) principlesStatus(items []product.Principle, set SetView, stale []string) Answer {
	unpublished := principlesUnpublished(items, set)
	var next any
	switch {
	case set.View.NewerElsewhere:
		next = e.say("Someone else published a newer version of the principles on GitHub. Publishing yours replaces it, and theirs is kept; "+
			"to use theirs instead, take it (reconcile principles --take theirs).",
			"Someone else published a newer version of the principles on GitHub. Publishing yours replaces it, and theirs is kept; you can take theirs instead.")
	case set.View.Unfinished:
		next = e.say("Publishing the principles to GitHub stopped part way: publish them again to finish (principle publish).",
			"Publishing the principles to GitHub stopped part way: publish them again to finish.")
	case unpublished:
		next = e.say("The principles have changes that are not published: publish them so the builders get them (principle publish).",
			"The principles have changes that are not published: publish them so the builders get them.")
	case len(stale) > 0:
		next = fmt.Sprintf("Slices answered under older principles: %s. Check their answers.", strings.Join(stale, ", "))
	}
	active, retired := []string{}, []string{}
	for _, p := range items {
		if p.Status == product.PrincipleActive {
			active = append(active, p.ID)
		} else {
			retired = append(retired, p.ID)
		}
	}
	if stale == nil {
		stale = []string{}
	}
	return Answer{"active": active, "retired": retired, "unpublished_changes": unpublished, "published": set.View,
		"slices_answered_under_older": stale, "next": next}
}

func cmdPrincipleList(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	items, err := e.m.ReadPrinciples()
	if err != nil {
		return nil, err
	}
	view, err := e.github()
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, s := range e.m.Slices() {
		if f := e.principleFlags(s, items); f != nil && f.Note != nil {
			stale = append(stale, s.SliceID)
		}
	}
	out := e.principlesStatus(items, view.Principles, stale)
	if items == nil {
		items = []product.Principle{}
	}
	out["principles"], out["note"], out["factory_authorized"] = items, principlesNote, false
	return out, nil
}

// PublishPrinciples is `principle publish`'s act: the principles saved where the builders read them, the project's
// GitHub issue or the ready folder. Also the ready step of bringing in a project calls it.
func PublishPrinciples(c *cli.Call, m *product.Memory, n Needs, app bool) (Answer, error) {
	e := &env{c: c, m: m, n: n, app: app}
	if err := e.prepare(); err != nil {
		return nil, err
	}
	project, err := m.ReadProject()
	if err != nil {
		return nil, err
	}
	items, err := m.ReadPrinciples()
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, refusal.New(CodeNothing, "There are no principles to publish.").Then(e.say("Add one first (principle add).", "Add one first."))
	}
	for _, p := range items {
		if p.Status == product.PrincipleActive {
			if _, err := principleFindings(p.ID, p.Statement); err != nil {
				return nil, err
			}
		}
	}
	saved, err := e.publishSet(handoff.Principles, project, product.PrinciplesForRules(items), nil)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, p := range items {
		if p.Status == product.PrincipleActive {
			active++
		}
	}
	out, err := publishedAnswer(saved)
	if err != nil {
		return nil, err
	}
	out["published"], out["active"], out["factory_authorized"] = true, active, false
	if saved.SavedTo == "folder" {
		out["files"] = []string{filepath.Join(saved.Folder, "principles.json")}
		out["ways_on"] = []string{e.say(fmt.Sprintf("Commit the folder %s to the repository; the builders read it from the main branch.", m.Relative(saved.Folder)),
			"Add this folder to the project's repository; the builders read it from there."), "Slices marked ready from now on answer these principles."}
		out["note"] = "Published to the folder. Nothing was sent to GitHub and no work has started."
		return out, nil
	}
	out["note"] = firstWarned(saved.Warned.Warned, fmt.Sprintf("Published on the project's issue (#%d) as version %d. Slices marked ready from now on answer these principles.",
		saved.Issue, saved.Revision))
	return out, nil
}

func cmdPrinciplePublish(e *env) (any, error) { return PublishPrinciples(e.c, e.m, e.n, e.app) }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// firstWarned is a note that says first, in a line or two, what this act did over someone else's work.
func firstWarned(warned []string, note string) string {
	var lines []string
	for _, w := range warned {
		if w != "" {
			lines = append(lines, w)
		}
	}
	return strings.Join(append(lines, note), " ")
}

// publishedAnswer is publish_set's result as an answer's members, each as the hand-off wrote it.
func publishedAnswer(p *handoff.Published) (Answer, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var members map[string]jsontext.Value
	if err := json.Unmarshal(data, &members); err != nil {
		return nil, err
	}
	out := Answer{}
	for k, v := range members {
		out[k] = v
	}
	return out, nil
}
