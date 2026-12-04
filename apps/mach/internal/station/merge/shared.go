package merge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/merge/record"
	"mach/internal/work"
	"mach/internal/workspace"
)

func loadV(path string) record.V { return record.Load(path) }

// ---- the shared main (M20 A2) ----
//
// With an origin remote, run fetches origin's <into> first; if origin cannot be reached, nothing is merged. With the
// pull-request method every check is made against origin/<into>; with the local method the merge goes into the
// project's own folder, so checks are made against it, but only once it holds everything on origin/<into>. plan reads
// origin as last fetched and fetches nothing.

const maxMainMoves = 2 // times one run re-validates because the shared main moved again before the merge

func (j *job) fetchShared(main string) (string, error) {
	if said, ok := gitSaid(j.c, j.t.Project, "git fetch failed", "fetch", "--quiet", "--no-tags", "origin",
		"+refs/heads/"+main+":refs/remotes/origin/"+main); !ok {
		if strings.Contains(strings.ToLower(said), "couldn't find remote ref") {
			return "", refusal.Newf("no-shared-main", "The shared repository (origin) has no branch %s, so there is nothing to test this ticket "+
				"against. Nothing was merged.", main).Then(fmt.Sprintf("Push %s to origin, or set merge.into in .factory/config.json.", main))
		}
		return "", refusal.Newf("remote-unreachable", "MACH could not reach the shared repository (origin) to see what is on %s now (%s). Nothing "+
			"was merged: MACH merges only after testing against origin/%s as it is at that moment.", main, said, main).
			Then("Try again when origin can be reached.")
	}
	tip := sharedTip(j, main)
	if tip == "" {
		return "", refusal.Newf("remote-unreachable", "After fetching, origin/%s could not be read. Nothing was merged.", main)
	}
	return tip, nil
}

func sharedTip(j *job, main string) string {
	return out(j.c, j.t.Project, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+main+"^{commit}")
}

// mainTip is the commit and name of the main every check is made against.
func (j *job) mainTip(main string) (string, string) {
	if j.method == "pr" && hasOrigin(j.c, j.t.Project) {
		return sharedTip(j, main), "origin/" + main
	}
	return out(j.c, j.t.Project, "rev-parse", "HEAD"), main
}

// sharedAhead is how many commits origin/<main> holds that the project's own folder does not; -1 when unknown.
func (j *job) sharedAhead(main string) int {
	tip := sharedTip(j, main)
	if tip == "" {
		return -1
	}
	n, err := strconv.Atoi(out(j.c, j.t.Project, "rev-list", "--count", "HEAD.."+tip))
	if err != nil {
		return -1
	}
	return n
}

// remoteTip is <main>'s commit on origin right now, read without fetching; "" when origin cannot be asked.
func (j *job) remoteTip(main string) string {
	text, ok := run(j.c, j.t.Project, "ls-remote", "origin", "refs/heads/"+main)
	if !ok {
		return ""
	}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "refs/heads/"+main && commitRE.MatchString(f[0]) {
			return f[0]
		}
	}
	return ""
}

// wsTicket is what the workspace package needs to keep a clone in line.
func (j *job) wsTicket() workspace.Ticket {
	return workspace.Ticket{ID: j.t.ID, Branch: j.branch, Checkout: workspace.CheckoutOf(j.cell.Isolation, j.cell.Checkout), Merged: j.cell.Stage == work.Merged}
}

// syncIn: a ticket whose working copy is a clone takes the project's main, origin/<main> as just fetched and MACH's
// refs. Nothing for a worktree.
func (j *job) syncIn(main string) error {
	if err := workspace.SyncIn(j.c, j.t.Project, j.work, []string{"refs/remotes/origin/" + main}); err != nil {
		return refusal.Newf("checkout-sync-failed", "%v Nothing was merged.", err)
	}
	return nil
}

func (j *job) syncOut() error {
	if err := workspace.SyncOut(j.c, j.t.Project, j.work, j.branch); err != nil {
		return refusal.Newf("checkout-sync-failed", "%v Nothing was merged.", err)
	}
	return nil
}

// ---- the shared main takes a slice once (M20) ----

func (j *job) mainRefs(main string, originFirst bool) []string {
	candidates := []string{"refs/heads/" + main, "refs/remotes/origin/" + main}
	if originFirst {
		slices.Reverse(candidates)
	}
	var refs []string
	for _, ref := range candidates {
		if has(j.c, j.t.Project, "rev-parse", "--verify", "-q", ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// landedCopy is, for a ticket intake opened from a slice, where this slice revision's approved spec already is on the
// main branch when what landed is not this ticket's own work; nil otherwise. Its own work: a merge recorded on the
// ticket, its branch's commit already there, or (pull requests) its own pull request merged.
func (j *job) landedCopy(main string) (*Landed, error) {
	product := j.info.Get("product")
	sliceID, sha := product.Get("slice_id").S(), product.Get("spec_sha256").S()
	if sliceID == "" || sha == "" || j.info.Get("merged").Obj() {
		return nil, nil
	}
	if j.n.AlreadyLanded == nil {
		return nil, work.NotJoinedIn("the Factory's intake, which tells whether this slice already shipped,")
	}
	landed, err := j.n.AlreadyLanded(j.c, j.t.Project, sliceID, sha, j.mainRefs(main, false))
	if err != nil || landed == nil {
		return nil, err
	}
	if has(j.c, j.t.Project, "merge-base", "--is-ancestor", j.head(), landed.Ref) {
		return nil, nil // this branch is what was merged
	}
	if url := j.info.Get("pull_request").S(); j.method == "pr" && url != "" {
		res := j.gh(nil, "pr", "view", url, "--json", "state")
		if record.Parse([]byte(res.Stdout)).Get("state").S() == "MERGED" {
			return nil, nil // its own pull request, merged (squashed, perhaps, by a person)
		}
	}
	return landed, nil
}

func (j *job) landedWords(l *Landed) string {
	sliceID := j.info.Get("product").Get("slice_id").Text()
	where := short(l.Commit, 12)
	if where == "" {
		where = l.Ref
	}
	msg := fmt.Sprintf("%s was already shipped from another Factory (merged as %s). This copy was not merged. Nothing was pushed or merged.", sliceID, where)
	if url := j.info.Get("pull_request").S(); j.method == "pr" && url != "" {
		msg += fmt.Sprintf(" This copy's pull request (%s) is left open.", url)
	}
	return msg + fmt.Sprintf(" A person's merge (merge %s --by-person) brings main into this copy and lands whatever it still changes on top, or "+
		"closes it out when everything in it is already on main.", j.t.ID)
}

var specFileRE = regexp.MustCompile(`^(SLICE-[0-9]{3,})-[^/]*\.md$`)

type clash struct{ sliceID, theirs, ours string }

// sliceIDClash is a slice spec this branch adds whose slice ID is already on the main branch under another file name,
// and that file is another slice: two engineers took one number, and Git would see no conflict. The number Product
// Studio gave this ticket's slice is the same slice whatever file holds it.
func (j *job) sliceIDClash(main string) *clash {
	refs := j.mainRefs(main, false)
	if len(refs) == 0 {
		return nil
	}
	added := strings.Fields(out(j.c, j.work, "diff", "--name-only", "--diff-filter=A", refs[len(refs)-1]+"...HEAD", "--", specDir))
	ours := map[string]string{}
	for _, path := range added {
		if strings.Count(path, "/") == 2 {
			if m := specFileRE.FindStringSubmatch(filepath.Base(path)); m != nil {
				ours[m[1]] = path
			}
		}
	}
	if len(ours) == 0 {
		return nil
	}
	same := j.cell.HandedOver()
	for _, ref := range refs {
		for _, path := range strings.Fields(out(j.c, j.t.Project, "ls-tree", "--name-only", ref, "--", specDir)) {
			m := specFileRE.FindStringSubmatch(filepath.Base(path))
			if m == nil || ours[m[1]] == "" || path == ours[m[1]] || slices.Contains(same, m[1]) {
				continue
			}
			return &clash{m[1], path, ours[m[1]]}
		}
	}
	return nil
}

func (j *job) clashWords(main string, c *clash) string {
	return fmt.Sprintf("%s is already on %s as %s, which is another slice than this ticket's %s: two engineers took one slice number. Nothing was "+
		"pushed or merged. A person's merge (merge %s --by-person) gives this ticket's slice the next free number on its branch and sends the "+
		"change to be verified and reviewed again.", c.sliceID, main, c.theirs, c.ours, j.t.ID)
}

// refuseDuplicates: the shared main takes a slice revision once, and a slice number once. The Factory merging on its
// own stops at either; a person's merge carries the copy on (landOnTop, renumber).
func (j *job) refuseDuplicates(main string, byPerson bool) (*Landed, error) {
	landed, err := j.landedCopy(main)
	if err != nil {
		return nil, err
	}
	if landed != nil && !byPerson {
		return nil, refusal.New("landed-elsewhere", j.landedWords(landed)).Then("A person decides: merge this copy on top, or leave it for cleanup.")
	}
	if c := j.sliceIDClash(main); c != nil {
		if !byPerson {
			return nil, refusal.New("slice-id-taken", j.clashWords(main, c))
		}
		return nil, j.renumber(main, c)
	}
	return landed, nil
}

// carriedOn is a person's merge that carried a copy on instead of landing it in this run: RECHECK or RENUMBERED.
type carriedOn struct {
	status, reason string
}

func (e *carriedOn) Error() string { return e.reason }

// renumber gives this branch's spec the next free number (or, for a Product Studio slice, the engineer's spec on main
// that holds its number), commits it on the branch, and sends the change to be verified and reviewed again.
func (j *job) renumber(main string, c *clash) error {
	studio := j.cell.Product != nil && j.cell.Product.SliceID == c.sliceID
	taken := func(why string) error {
		return refusal.Newf("slice-id-taken", "%s is another slice's number on %s, and %s. Nothing was pushed or merged.", c.sliceID, main, why)
	}
	if j.n.SharedSliceIDs == nil {
		return work.NotJoinedIn("the ticket station's reading of the slice numbers held on GitHub")
	}
	shared, err := j.n.SharedSliceIDs(j.c)
	if err != nil {
		return taken(fmt.Sprintf("MACH could not read which slice numbers are free (%v)", err))
	}
	used, reserved := work.SliceIDs(j.t.Project)
	highest := 0
	for n := range used {
		highest = max(highest, n)
	}
	for n := range reserved {
		highest = max(highest, n)
	}
	for _, n := range shared {
		highest = max(highest, n)
	}
	for _, ref := range []string{"HEAD", "refs/heads/" + main, "refs/remotes/origin/" + main} {
		for _, name := range strings.Fields(out(j.c, j.work, "ls-tree", "--name-only", ref, "--", specDir)) {
			if m := specFileRE.FindStringSubmatch(filepath.Base(name)); m != nil {
				n, _ := strconv.Atoi(strings.TrimPrefix(m[1], "SLICE-"))
				highest = max(highest, n)
			}
		}
	}
	newID := fmt.Sprintf("SLICE-%03d", highest+1)
	if studio {
		return j.renumberTheirs(main, c, newID)
	}
	target := filepath.Dir(c.ours) + "/" + newID + strings.TrimPrefix(filepath.Base(c.ours), c.sliceID)
	data, err := os.ReadFile(filepath.Join(j.work, c.ours))
	if err != nil {
		return taken(fmt.Sprintf("this branch's spec %s could not be read (%v), so MACH could not renumber it", c.ours, err))
	}
	changed := renamed(string(data), c.sliceID, newID)
	if _, ok := run(j.c, j.work, "mv", "--", c.ours, target); !ok {
		return taken(fmt.Sprintf("git could not rename %s to %s on this branch, so MACH could not renumber it", c.ours, target))
	}
	if err := os.WriteFile(filepath.Join(j.work, target), []byte(changed), 0o644); err != nil {
		return err
	}
	run(j.c, j.work, "add", "--", target)
	if said, ok := gitSaid(j.c, j.work, "commit failed", "commit", "-q", "-m",
		fmt.Sprintf("Renumber %s to %s: %s is another slice on %s [%s]", c.sliceID, newID, c.sliceID, main, j.t.ID)); !ok {
		run(j.c, j.work, "reset", "-q", "--hard", "HEAD")
		return taken("git could not commit the renumbered spec: " + said)
	}
	head := j.head()
	sum := sha256.Sum256([]byte(changed))
	if work.Val(j.cell.SpecPath) == c.ours {
		if copyPath := j.t.Path("spec.md"); exists(copyPath) {
			_ = os.WriteFile(copyPath, []byte(changed), 0o644)
		}
	}
	if spec := j.t.Path("spec.json"); exists(spec) && loadV(spec).Get("slice_id").S() == c.sliceID {
		_ = patch(spec, func(r *rest) error { return r.set("slice_id", newID) })
	}
	at := j.now()
	if err := j.update(func(cell *work.Cell) error {
		if work.Val(cell.SpecPath) == c.ours {
			cell.SpecPath = work.Str(target)
			cell.SpecSHA256 = hex.EncodeToString(sum[:])
		}
		if work.Val(cell.SliceID) == c.sliceID {
			cell.SliceID = work.Str(newID)
		}
		return cell.SetExtra("renumbered", map[string]string{"from": c.sliceID, "to": newID, "because": c.theirs, "commit": head, "at": at})
	}); err != nil {
		return err
	}
	if err := voidApproval(j.c, j.t, Void{Reason: fmt.Sprintf("Its slice number %s is another slice's on %s; the spec was renumbered to %s.", c.sliceID, main, newID)}, nil); err != nil {
		return err
	}
	return &carriedOn{"RENUMBERED", fmt.Sprintf("%s is already on %s as %s, another slice, so MACH gave this ticket's slice the next free number: it is "+
		"%s now, renamed on its branch as %s (commit %s). Nothing was merged in this run: the change goes back to be verified and reviewed on the "+
		"renamed spec (no judging round is used), then it is merged.", c.sliceID, main, c.theirs, newID, target, short(head, 12))}
}

func renamed(text, from, to string) string {
	return regexp.MustCompile(`\b`+regexp.QuoteMeta(from)+`\b`).ReplaceAllLiteralString(strings.TrimPrefix(text, "\ufeff"), to)
}

// renumberTheirs: a Product Studio slice's own number is held on main by an engineer's own spec. The Studio number
// stays (intake follows the slice by it); the engineer's spec on main is given the free number, as a commit on this
// branch after main is merged in, so main never holds two specs under one number.
func (j *job) renumberTheirs(main string, c *clash, newID string) error {
	refs := j.mainRefs(main, true)
	mainHead := ""
	if len(refs) > 0 {
		mainHead = out(j.c, j.t.Project, "rev-parse", refs[0])
	}
	if mainHead != "" && !has(j.c, j.work, "merge-base", "--is-ancestor", mainHead, "HEAD") {
		before := j.head()
		if _, ok := run(j.c, j.work, "merge", "--no-edit", "-m", fmt.Sprintf("Merge %s into %s to renumber %s [%s]", main, j.branch, c.theirs, j.t.ID), mainHead); !ok {
			files := conflicts(j.c, j.work)
			run(j.c, j.work, "merge", "--abort")
			if err := j.conflictWith("renumber", main, out(j.c, j.t.Project, "rev-parse", "HEAD"), mainHead, before,
				fmt.Sprintf("%s is held on %s by another spec, and bringing %s in to renumber it conflicts.", c.sliceID, main, main), files); err != nil {
				return err
			}
			return refusal.Newf("main-conflict", "%s is held on %s by %s, another slice, and bringing %s into this branch to renumber that spec conflicts "+
				"in %s. Nothing was merged. %s Then the merge renumbers %s.", c.sliceID, main, c.theirs, main, listOr(files, 10, "some files"), builderResolves, c.theirs)
		}
	}
	taken := func(why string) error {
		return refusal.Newf("slice-id-taken", "%s is held on %s by %s, and %s. Nothing was pushed or merged.", c.sliceID, main, c.theirs, why)
	}
	target := filepath.Dir(c.theirs) + "/" + newID + strings.TrimPrefix(filepath.Base(c.theirs), c.sliceID)
	data, err := os.ReadFile(filepath.Join(j.work, c.theirs))
	if err != nil {
		return taken(fmt.Sprintf("that spec could not be read here (%v)", err))
	}
	if _, ok := run(j.c, j.work, "mv", "--", c.theirs, target); !ok {
		return taken(fmt.Sprintf("git could not rename it to %s on this branch", target))
	}
	if err := os.WriteFile(filepath.Join(j.work, target), []byte(renamed(string(data), c.sliceID, newID)), 0o644); err != nil {
		return err
	}
	run(j.c, j.work, "add", "--", target)
	if _, ok := run(j.c, j.work, "commit", "-q", "-m", fmt.Sprintf("Renumber %s to %s: %s is the number Product Studio gave this slice [%s]", c.theirs, newID, c.sliceID, j.t.ID)); !ok {
		run(j.c, j.work, "reset", "-q", "--hard", "HEAD")
		return taken("git could not commit its renumbering")
	}
	head, at := j.head(), j.now()
	if err := j.update(func(cell *work.Cell) error {
		return cell.SetExtra("renumbered_other", map[string]string{"slice_id": c.sliceID, "spec": c.theirs, "to": newID, "as": target, "commit": head, "at": at})
	}); err != nil {
		return err
	}
	if err := voidApproval(j.c, j.t, Void{Reason: fmt.Sprintf("%s held %s, the number Product Studio gave this slice; it was renumbered to %s.", c.theirs, c.sliceID, newID)}, nil); err != nil {
		return err
	}
	return &carriedOn{"RENUMBERED", fmt.Sprintf("%s is the number Product Studio gave this slice, and %s held it in %s, another slice that is no Studio "+
		"slice. MACH gave that spec the next free number: it is %s now, renamed as %s in commit %s on this branch, so main never holds two specs "+
		"under one number. Nothing was merged in this run: the change goes back to be verified and reviewed (no judging round is used), then it is "+
		"merged.", c.sliceID, main, c.theirs, newID, target, short(head, 12))}
}

// LandedFirst is cell.json's "landed_first": another copy of this slice landed on main first.
type LandedFirst struct {
	SliceID   string  `json:"slice_id"`
	Commit    *string `json:"commit"`
	Ref       string  `json:"ref"`
	Rechecked string  `json:"rechecked,omitzero"`
}

// landOnTop is the meeting point for a person's merge of a second copy of a slice that already landed. When, with main
// brought in, nothing in this copy differs from main, the ticket is closed out as merged (ALREADY_ON_MAIN). Otherwise,
// the first time, main is merged into the copy and its approval voided once, so it is verified and reviewed against
// main (RECHECK); after that review it lands on top through the normal path (nil, nil).
func (j *job) landOnTop(main, mainHead string, l *Landed, byPerson bool) (*Result, error) {
	tree := strings.Fields(out(j.c, j.work, "merge-tree", "--write-tree", mainHead, "HEAD"))
	mainTree := out(j.c, j.work, "rev-parse", mainHead+"^{tree}")
	same := len(tree) > 0 && tree[0] == mainTree
	sliceID := j.info.Get("product").Get("slice_id").Text()
	commit := l.Commit
	if commit == "" {
		commit = mainHead
	}
	var earlier LandedFirst
	j.extra("landed_first", &earlier)
	first := LandedFirst{SliceID: sliceID, Commit: work.Str(l.Commit), Ref: l.Ref, Rechecked: earlier.Rechecked}
	save := func() error { return j.update(func(c *work.Cell) error { return c.SetExtra("landed_first", first) }) }
	if err := save(); err != nil {
		return nil, err
	}
	if !same {
		if first.Rechecked == commit {
			return nil, nil // verified and reviewed against main with the other copy in it: it lands on top
		}
		if has(j.c, j.work, "merge-base", "--is-ancestor", mainHead, "HEAD") {
			first.Rechecked = commit // a person resolved the meeting's conflict; the approval is for this commit, after it
			return nil, save()
		}
		before := j.head()
		if _, ok := run(j.c, j.work, "merge", "--no-edit", "-m", fmt.Sprintf("Merge %s into %s: another copy of %s landed first [%s]", main, j.branch, sliceID, j.t.ID), mainHead); !ok {
			files := conflicts(j.c, j.work)
			run(j.c, j.work, "merge", "--abort")
			if err := j.conflictWith("meeting", main, out(j.c, j.t.Project, "rev-parse", "HEAD"), mainHead, before,
				fmt.Sprintf("Another copy of %s landed first, and bringing %s into this copy conflicts.", sliceID, main), files); err != nil {
				return nil, err
			}
			return nil, refusal.Newf("main-conflict", "Another copy of %s landed on %s first (as %s), and bringing %s into this copy conflicts in %s. "+
				"Nothing was merged. %s Then this copy lands what it still changes.", sliceID, main, short(commit, 12), main, listOr(files, 10, "some files"), builderResolves)
		}
		first.Rechecked = commit
		if err := save(); err != nil {
			return nil, err
		}
		if err := voidApproval(j.c, j.t, Void{Reason: fmt.Sprintf("Another copy of %s landed first: this copy now holds %s and is verified and reviewed against it once.", sliceID, main)}, nil); err != nil {
			return nil, err
		}
		return nil, &carriedOn{"RECHECK", fmt.Sprintf("Another copy of %s landed on %s first (as %s), and this copy still changes something. %s is merged "+
			"into it now (%s); it goes back to be verified and reviewed against %s as it is (no judging round is used), and then a person's merge "+
			"lands it on top, its change record saying another copy landed first.", sliceID, main, short(commit, 12), main, short(j.head(), 12), main)}
	}
	landedHead := j.head()
	if err := j.update(func(c *work.Cell) error {
		c.Stage = work.Merged
		return c.SetExtra("merged", Merged{At: j.now(), Method: j.method, LandedCommit: landedHead, AlreadyOnMain: commit, ByPerson: byPerson})
	}); err != nil {
		return nil, err
	}
	j.log().Exit(station, map[string]any{"outcome": "already-on-main", "stage": "merged"})
	reason := fmt.Sprintf("Everything in this copy is already on %s: another copy of %s landed first, as %s.", main, sliceID, short(commit, 12))
	if url := j.info.Get("pull_request").S(); j.method == "pr" && url != "" {
		note := fmt.Sprintf("Everything in this pull request is already on %s: another copy of %s landed first, as %s. Closed by MACH.", main, inert(sliceID, 40), short(commit, 12))
		if j.gh(nil, "pr", "close", url, "--comment", note).OK() {
			reason += fmt.Sprintf(" This copy's pull request (%s) is closed, with a comment naming that commit.", url)
		} else {
			reason += fmt.Sprintf(" This copy's pull request (%s) could not be closed now and is still open: it holds nothing %s does not, so close it on "+
				"GitHub with a note naming that commit, or run this merge again and MACH tries once more.", url, main)
		}
	}
	return &Result{TicketID: j.t.ID, Status: "ALREADY_ON_MAIN", Branch: j.branch, Into: main, LandedFirst: &first, Reason: reason,
		Next: fmt.Sprintf("Clean up with the cleanup skill for %s: it closes the ticket out as merged, as %s.", j.t.ID, short(commit, 12))}, nil
}
