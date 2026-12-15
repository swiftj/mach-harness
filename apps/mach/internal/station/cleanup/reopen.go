package cleanup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
	"mach/internal/workspace"
)

// A way back (0.51.0). A person's review can arrive after a ticket landed, and the ticket is then sent back to its builder,
// who fixes it on the same branch. Cleanup removes the ticket's folder, checkout and branch right after the merge, so for a
// merged ticket it always keeps, whatever cleanup.archive says, what is needed to open it again: the ticket's folder
// without its checkout (in the archive when one is kept anyway, else as .factory/archive/kept/<ticket>.tar.gz, written and
// checked as an archive is) and the branch's last commit under refs/mach/landed/<ticket>. `mach cleanup reopen` puts
// them back. An abandoned ticket keeps nothing.

const wayBackWhy = "so a review that arrives later can be sent back to this ticket"

// keptFolder holds the kept copies of tickets' folders. It is beside the archives, never one of them: a glob of
// .factory/archive/*.tar.gz does not reach into it.
func keptFolder(project string) string { return store.In(project).Archive("kept") }

// keptCopy is where the copy of a merged ticket's folder is kept when no archive is.
func keptCopy(project, id string) string { return filepath.Join(keptFolder(project), id+".tar.gz") }

// landedRef holds the branch's last commit after cleanup deleted the branch. One per ticket: a later cleanup replaces it.
func landedRef(id string) string { return "refs/mach/landed/" + id }

// WayBack is what a cleanup of a merged ticket keeps so the ticket can be opened again.
type WayBack struct {
	Folder string  `json:"folder"` // the kept copy or the archive that holds the ticket's folder
	Ref    *string `json:"ref"`    // where the branch's last commit is kept; null for a ticket with no branch of its own
	Commit *string `json:"commit"`
	Why    string  `json:"why"`
	Reopen string  `json:"reopen"`
}

func (w *WayBack) words() string {
	text := "Keep a way back: the ticket's folder in " + w.Folder
	if w.Ref != nil {
		text += " and the branch's last commit as " + *w.Ref
	}
	return text + ", " + w.Why + " (mach cleanup reopen)."
}

func wayBackPlan(c *cell, p *Plan, inArchive bool) *WayBack {
	w := &WayBack{Folder: rel(c.project, keptCopy(c.project, c.id)), Why: wayBackWhy, Reopen: "mach cleanup reopen " + c.id}
	if inArchive && p.Would.Archive != nil {
		w.Folder = *p.Would.Archive
	}
	if c.isolated() && p.branchTip != "" {
		w.Ref, w.Commit = ptr(landedRef(c.id)), ptr(p.branchTip)
	}
	return w
}

// keepTip keeps the branch's last commit under refs/mach/landed/<ticket>, before anything is removed.
func keepTip(ctx context.Context, c *cell, p *Plan) error {
	if !c.isolated() || p.branchTip == "" {
		return nil
	}
	if err := gitx.At(c.project).Do(ctx, "update-ref", "-m", "cleanup: the way back to "+c.id, landedRef(c.id), p.branchTip); err != nil {
		return refusal.Newf("way-back-not-kept", "The branch's last commit could not be kept as %s (%v). Nothing was removed.", landedRef(c.id), err).
			Then("Fix the cause, then run cleanup again.")
	}
	return nil
}

// keepFolder writes the kept copy of the ticket's folder in place of an earlier one, and checks it as an archive is checked.
func keepFolder(ctx context.Context, c *cell, log []byte, mergedAs string, now time.Time) error {
	_, err := writeArchive(ctx, c, archiveInput{target: keptCopy(c.project, c.id), log: log, mergedAs: mergedAs, replace: true}, now)
	if err != nil {
		if r, ok := refusal.As(err); ok {
			return refusal.New("way-back-not-kept", "The copy of the ticket's folder that lets a later review send it back could not be kept. "+r.Message).
				Then("Fix the cause, then run cleanup again.")
		}
		return err
	}
	return nil
}

// Reopened is what `mach cleanup reopen` did.
type Reopened struct {
	Status   string  `json:"status"` // "REOPENED" or "NOTHING_TO_DO"
	TicketID string  `json:"ticket_id"`
	Reopened bool    `json:"reopened"`
	Stage    string  `json:"stage"`
	Branch   *string `json:"branch"`
	Tip      *string `json:"tip"`
	From     *string `json:"from"` // where the ticket's folder was restored from
	// CheckoutMade is true when the ticket's checkout was made again; Checkout is how ("worktree" or "clone").
	CheckoutMade bool   `json:"checkout_made"`
	Checkout     string `json:"checkout,omitzero"`
	Notice       string `json:"notice,omitzero"`
	Said         string `json:"said"`
	Next         string `json:"next"`
}

func (r *Reopened) Words() string { return r.Said + "\n" + r.Next }

// startAgain is the next step when a ticket cannot be opened again: the person's own words start a small change.
func startAgain(id string) string {
	return fmt.Sprintf(`To act on the review, start a small change with it in Claude Code: /mach new "A small change to what %s landed: <the review, in your words>"`, id)
}

// Reopen opens again a ticket cleanup closed out as merged: its folder from what was kept, its local branch at the kept
// commit, its checkout, and its stage merged, with a line on its lifecycle log. The kept copy stays until the ticket is
// cleaned up again. A ticket whose folder is still here is left as it is, but for a checkout that is missing.
func Reopen(ctx context.Context, t *work.Ticket, now time.Time) (*Reopened, error) {
	project, id := t.Project, t.ID
	root, err := lockedRoot(project, id)
	if err != nil {
		return nil, err
	}
	if exists(root) {
		return alreadyOpen(ctx, t, now)
	}
	records := runRecords(project)[id]
	if len(records) == 0 {
		return nil, refusal.Newf("no-cell", "MACH has no work on this machine for %s, and no record of cleaning it up here, so there is nothing to open again.", id).
			Then("Check the ticket's ID. " + startAgain(id))
	}
	last := records[len(records)-1]
	if last.Outcome == "abandoned" {
		return nil, refusal.Newf("ticket-abandoned", "%s was abandoned, and its work was deleted from this machine when it was cleaned up, so it cannot be opened again.", id).
			Then(startAgain(id))
	}
	removed := fmt.Sprintf("The working files of %s were removed when it was cleaned up, and nothing of them is kept here, so it cannot be opened again. What it landed is still on the default branch.", id)
	from := ""
	if last.Archive != nil && regular(filepath.Join(project, *last.Archive)) && filepath.Dir(filepath.Join(project, *last.Archive)) == archiveFolder(project) {
		from = *last.Archive
	} else if regular(keptCopy(project, id)) {
		from = rel(project, keptCopy(project, id))
	}
	if from == "" {
		return nil, refusal.New("nothing-kept", removed).Then(startAgain(id))
	}

	// The folder is unpacked beside the tickets' folders first and moved into place whole, so a failure leaves nothing half made.
	staging := filepath.Join(store.In(project).Factory(), "tmp", "reopen-"+id)
	_ = os.RemoveAll(staging)
	defer os.RemoveAll(staging)
	if err := unpack(filepath.Join(project, from), id, staging); err != nil {
		return nil, refusal.Newf("kept-copy-unreadable", "%s could not be read back (%v), so %s cannot be opened again from it.", from, err, id).Then(startAgain(id))
	}
	unpacked := filepath.Join(staging, id)
	var info cellView
	if !readJSON(filepath.Join(unpacked, "cell.json"), &info) {
		return nil, refusal.Newf("kept-copy-unreadable", "%s holds no readable cell.json for %s, so it cannot be opened again from it.", from, id).Then(startAgain(id))
	}
	git := gitx.At(project)
	isolated := info.Isolation == workspace.Worktree
	branch, tip, madeBranch := "", "", false
	if isolated {
		branch = info.Branch
		if !ownBranch(id, branch) {
			branch = "feature/" + id
		}
		tip, _ = git.Out(ctx, "rev-parse", "--verify", "-q", landedRef(id)+"^{commit}")
		if tip == "" && last.Integration != nil && last.Integration.ApprovedCommit != nil {
			// A ticket cleaned up before 0.51.0 with its archive kept: the commit review approved is where its branch was.
			tip, _ = git.Out(ctx, "rev-parse", "--verify", "-q", *last.Integration.ApprovedCommit+"^{commit}")
		}
		if tip == "" {
			return nil, refusal.New("nothing-kept", fmt.Sprintf("The last commit of %s's branch was not kept when it was cleaned up, so it cannot be opened again. "+
				"What it landed is still on the default branch.", id)).Then(startAgain(id))
		}
		if current, _ := git.Out(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch); current != "" {
			if current != tip && !git.IsAncestor(ctx, tip, current) {
				return nil, refusal.Newf("branch-moved", "The branch %s is here already and does not hold the commit %s landed (%s), so MACH does not move it.", branch, id, tip[:12]).
					Then(fmt.Sprintf("Keep it under another name with: git branch -m %s %s-before. Then run mach cleanup reopen %s again.", branch, branch, id))
			}
			tip = current
		} else {
			if err := git.Do(ctx, "branch", branch, tip); err != nil {
				return nil, fmt.Errorf("making the branch %s again at %s: %w", branch, tip, err)
			}
			madeBranch = true
		}
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err == nil {
		err = os.Rename(unpacked, root)
	}
	if !exists(filepath.Join(root, "cell.json")) {
		if madeBranch {
			_ = git.Do(ctx, "branch", "-D", branch)
		}
		return nil, fmt.Errorf("putting the folder of %s back at %s failed", id, root)
	}
	cell, err := t.Update(func(c *work.Cell) error {
		c.Stage, c.CleanupRemoval = work.Merged, nil
		if isolated {
			c.Branch = &branch
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	t.Log().Gate("cleanup", "cleanup.reopen", "pass", nil, false, map[string]any{"from": from, "tip": work.Short(tip)})
	res := &Reopened{Status: "REOPENED", TicketID: id, Reopened: true, Stage: string(work.Merged), Branch: ptr(branch), Tip: ptr(tip), From: &from,
		Said: fmt.Sprintf("%s is open again, merged, with its folder restored from %s.", id, from)}
	if isolated {
		res.Said = fmt.Sprintf("%s is open again, merged: its folder is restored from %s and its branch %s is at %s.", id, from, branch, tip[:12])
		if err := remakeCheckout(ctx, t, cell, res, now); err != nil {
			return nil, refusal.Newf("checkout-not-made", "%s Its checkout could not be made: %v", res.Said, err).
				Then(fmt.Sprintf("Fix what Git reports, then run mach cleanup reopen %s again: it makes only the checkout.", id))
		}
	}
	res.Next = fmt.Sprintf("A person's review can now send %s back to its builder. The kept copy stays until the ticket is cleaned up again.", id)
	return res, nil
}

// alreadyOpen is a ticket whose folder is still here: nothing is opened again, but a checkout that is missing is made.
func alreadyOpen(ctx context.Context, t *work.Ticket, now time.Time) (*Reopened, error) {
	c, err := openCell(t.Project, t.ID)
	if err != nil {
		return nil, err
	}
	res := &Reopened{Status: "NOTHING_TO_DO", TicketID: t.ID, Stage: c.info.Stage, Branch: ptr(c.info.Branch),
		Said: fmt.Sprintf("%s is open already (its stage is '%s'), so there was nothing to open again.", t.ID, c.info.Stage)}
	if c.isolated() && c.info.Branch != "" {
		sha, _ := gitx.At(t.Project).Out(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+c.info.Branch)
		res.Tip = ptr(sha)
		cell, err := t.Cell()
		if err != nil {
			return nil, err
		}
		if err := remakeCheckout(ctx, t, cell, res, now); err != nil {
			return nil, refusal.Newf("checkout-not-made", "%s Its checkout is missing and could not be made: %v", res.Said, err).
				Then(fmt.Sprintf("Fix what Git reports, then run mach cleanup reopen %s again.", t.ID))
		}
	}
	res.Next = "Nothing else to do."
	return res, nil
}

// remakeCheckout makes the ticket's checkout on its branch when it is missing, the way workspace.isolation says.
func remakeCheckout(ctx context.Context, t *work.Ticket, cell *work.Cell, res *Reopened, now time.Time) error {
	restored, err := workspace.Restore(ctx, t.Project, workspace.Ticket{ID: t.ID, Branch: work.Val(cell.Branch),
		Checkout: workspace.CheckoutOf(cell.Isolation, cell.Checkout), Merged: false, // opened again: it needs its checkout back
		Recheckout: func(checkout string) error {
			_, err := t.Update(func(fresh *work.Cell) error { fresh.Checkout = checkout; return nil })
			return err
		}}, now)
	if err != nil || restored == nil {
		return err
	}
	res.CheckoutMade, res.Checkout, res.Notice = true, restored.Checkout, restored.Notice
	res.Said += " Its checkout was made again."
	return nil
}

func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// onlyInArchives are the members an archive adds beside the ticket's folder; they are never put back into the folder.
var onlyInArchives = []string{"branch.bundle", "replans.bundle", lanesBundle, "uncommitted.patch", "untracked", lanesSaved}

// unpack writes the ticket's folder, as a kept copy or an archive holds it, under dest/<ticket>: plain files and folders
// only, never outside it, never a checkout, and never what only an archive adds.
func unpack(archive, id, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		parts := strings.Split(name, "/")
		if len(parts) < 2 || parts[0] != id || slices.Contains(parts, "..") || slices.Contains(parts, "") || slices.Contains(parts, ".") {
			continue
		}
		inner := parts[1:]
		if inner[0] == "repo" || slices.Contains(onlyInArchives, inner[0]) || isLaneTree(inner) {
			continue
		}
		path := filepath.Join(append([]string{dest}, parts...)...)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode)&0o755|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, r)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		}
	}
}
