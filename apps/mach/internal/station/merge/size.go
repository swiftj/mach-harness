package merge

import (
	"fmt"
	"os"
	"strings"

	"mach/internal/adr"
	"mach/internal/changesize"
	"mach/internal/work"
)

// ---- the change's size, and a reviewer's guide (0.52.0) ----
//
// A person asked to review a pull request of 39,000 lines could only rubber-stamp it, though three quarters of it was
// tests, MACH's own records and an API contract. The merge measures what the ticket lands, by kind of file; the pull
// request opens with how big the real change is and what to read in which order, and the change record and the
// merge's answer carry the numbers.

const (
	guideFileLines = 60     // file lines the guide lists in all, then "and N more"
	guideTitle     = 120    // characters of a task's title
	bodyLimit      = 60_000 // characters of a pull request's body; GitHub refuses one over 65,536
)

// sizeRules are where this project keeps what MACH writes: the slice's spec, the change records and the ADRs.
func (j *job) sizeRules() changesize.Rules {
	folder, _ := adr.FolderOf(j.cfg.ADR)
	r := changesize.Rules{RecordsDir: j.records.Dir, ADRDir: folder}
	if spec := work.Val(j.cell.SpecPath); spec != "" {
		r.Specs = []string{spec}
	}
	return r
}

// measure is the change this ticket lands: from where its branch leaves main (testedOn, the main commit it was tested
// on) to its tip. A second landing measures from its earlier landing, so only the fix is counted. Nil when Git cannot
// say; the guide and the record's Size section are then left out, and nothing else changes.
func (j *job) measure(testedOn string) *changesize.Size {
	head := j.head()
	base := ""
	if testedOn != "" {
		base = out(j.c, j.work, "merge-base", testedOn, head)
	}
	base = j.afterEarlierLanding(j.work, base, head)
	if base == "" || head == "" {
		j.size = nil
		return nil
	}
	s, err := changesize.Measure(j.c, j.work, base, head, j.sizeRules())
	if err != nil {
		s = nil
	}
	j.size = s
	return s
}

// totals is the measured size's totals, or nil.
func (j *job) totals() *changesize.Totals {
	if j.size == nil {
		return nil
	}
	t := j.size.Totals
	return &t
}

// planTasks are the ticket's plan's tasks, in its order; none when it has no plan.
func (j *job) planTasks() []changesize.Task {
	data, err := os.ReadFile(j.t.Path("plan.md"))
	if err != nil {
		return nil
	}
	return changesize.PlanTasks(string(data))
}

// fileLine is one file as the guide lists it.
func fileLine(f changesize.File) string {
	name := inert(f.Path, 200)
	if plainPath(f.Path) {
		name = "`" + f.Path + "`"
	}
	switch {
	case f.Binary:
		return "- " + name + " (binary)"
	case f.Deleted == 0:
		return fmt.Sprintf("- %s (%s added)", name, changesize.Thousands(f.Added))
	case f.Added == 0:
		return fmt.Sprintf("- %s (%s deleted)", name, changesize.Thousands(f.Deleted))
	}
	return fmt.Sprintf("- %s (%s added, %s deleted)", name, changesize.Thousands(f.Added), changesize.Thousands(f.Deleted))
}

// budget is the file lines the guide may still list.
type budget struct{ left int }

// list is files as lines while the budget lasts, then "and N more" for the rest (notListed adds files Measure counted
// but did not list).
func (b *budget) list(files []changesize.File, notListed int) []string {
	var lines []string
	shown := 0
	for _, f := range files {
		if b.left == 0 {
			break
		}
		lines = append(lines, fileLine(f))
		b.left--
		shown++
	}
	if more := len(files) - shown + notListed; more > 0 {
		lines = append(lines, fmt.Sprintf("- and %s more %s", changesize.Thousands(more), plural(more, "file", "files")))
	}
	return lines
}

func groupCount(c changesize.Count) string {
	return fmt.Sprintf("%s in %s", changesize.Lines(c.Lines), changesize.Files(c.Files))
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// guideSection is the pull request's "How to review this": the size that matters, the product files in the order of
// the plan's tasks, the contract and migrations to check against the spec, where the tests are, and what needs no
// reading. Nil when the change could not be measured. brief leaves the file lists out, for a body that would be too long.
func (j *job) guideSection(brief bool) []string {
	s := j.size
	if s == nil {
		return nil
	}
	t := s.Totals
	lines := []string{"## How to review this", t.Sentence(), ""}
	if j.earlierLanding() != nil {
		lines[1] += " Measured from the earlier landing: this is the fix alone."
	}
	if brief {
		return append(lines, "The file lists are left out here to keep this description within GitHub's limit; the change record has the numbers.", "")
	}
	b := &budget{left: guideFileLines}
	product := s.Group(changesize.Product)
	if product.Count.Files > 0 {
		lines = append(lines, "### Read in this order")
		for i, tf := range s.ByTask(j.planTasks()) {
			title := changesize.NotInPlan
			if tf.Task != "" {
				title = inert(tf.Task, 20) + ": " + inert(tf.Title, guideTitle)
			}
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, "**"+title+"**")
			lines = append(lines, b.list(tf.Files, 0)...)
		}
		if product.NotListed > 0 {
			lines = append(lines, "", fmt.Sprintf("And %s more product %s not listed here.", changesize.Thousands(product.NotListed),
				plural(product.NotListed, "file", "files")))
		}
		lines = append(lines, "")
	}
	contracts, migrations := s.Group(changesize.Contracts), s.Group(changesize.Migrations)
	if contracts.Count.Files+migrations.Count.Files > 0 {
		lines = append(lines, "### Contract and migrations", "Check these against the spec: what others build against, and what changes stored data.")
		lines = append(lines, b.list(append(append([]changesize.File{}, contracts.Files...), migrations.Files...), contracts.NotListed+migrations.NotListed)...)
		lines = append(lines, "")
	}
	tests := s.Group(changesize.Tests)
	if tests.Count.Files > 0 {
		where := ""
		var places []string
		for _, p := range changesize.Places(tests, 5) {
			name := inert(p.Path, 200)
			if plainPath(strings.TrimSuffix(p.Path, "/")) {
				name = "`" + p.Path + "`"
			}
			places = append(places, fmt.Sprintf("%s (%s)", name, changesize.Lines(p.Lines)))
		}
		if len(places) > 0 {
			where = ", in " + strings.Join(places, ", ")
		}
		lines = append(lines, "### Tests", fmt.Sprintf("%s%s. MACH's verifier ran them, and the review panel checked each requirement's test, so a person "+
			"may sample them.", capital(groupCount(tests.Count)), where), "")
	}
	var also []changesize.File
	notListed := 0
	for _, name := range []string{changesize.Config, changesize.Docs, changesize.Other} {
		g := s.Group(name)
		also = append(also, g.Files...)
		notListed += g.NotListed
	}
	if len(also)+notListed > 0 {
		lines = append(lines, "### Also changed", "Build and tooling files, docs and other files.")
		lines = append(lines, b.list(also, notListed)...)
		lines = append(lines, "")
	}
	var skip []string
	if c := s.Group(changesize.Records).Count; c.Files > 0 {
		skip = append(skip, fmt.Sprintf("- This slice's spec and MACH's records (%s): MACH wrote them, and the change record says how the change was "+
			"specified, verified and reviewed.", groupCount(c)))
	}
	if c := s.Group(changesize.Generated).Count; c.Files > 0 {
		skip = append(skip, fmt.Sprintf("- Generated files (%s): lock files, snapshots, generated code, build output or vendored code, made by tools, "+
			"not written by hand.", groupCount(c)))
	}
	if len(skip) > 0 {
		lines = append(append(lines, "### No need to read"), skip...)
		lines = append(lines, "")
	}
	return lines
}
