package review

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// buildReport is the parts of the build station's build-report.json review reads.
type buildReport struct {
	ReviewLoop int    `json:"review_loop"`
	Head       string `json:"head"`
	Baseline   string `json:"baseline"`
	MainMerges struct {
		Merges []struct {
			MainCommit   string `json:"main_commit"`
			MergeCommit  string `json:"merge_commit"`
			BranchCommit string `json:"branch_commit"`
		} `json:"merges"`
	} `json:"main_merges"`
	Deviations []struct {
		Type       string `json:"type"`
		Task       string `json:"task"`
		Detail     string `json:"detail"`
		Candidates []struct {
			File string `json:"file"`
			Kind string `json:"kind"`
		} `json:"candidates"`
	} `json:"deviations"`
}

// summary is the parts of the verify station's evidence/summary.json review reads. The blocks it copies into the
// packet are kept as the verify station wrote them.
type summary struct {
	Status        string `json:"status"`
	Head          string `json:"head"`
	EvidenceFiles []struct {
		File   string         `json:"file"`
		SHA256 jsontext.Value `json:"sha256"`
	} `json:"evidence_files"`
	Neighbours     jsontext.Value `json:"neighbours"`
	EvidenceMode   jsontext.Value `json:"evidence_mode"`
	Proof          jsontext.Value `json:"proof"`
	RunRecipe      jsontext.Value `json:"run_recipe"`
	UnprovenChecks jsontext.Value `json:"unproven_checks"`
	Tries          jsontext.Value `json:"tries"`
	KitAdded       jsontext.Value `json:"kit_added"`
	Deferred       jsontext.Value `json:"deferred"`
}

// round is a ticket as review sees it: its record, settings, build and verification, and the round under way.
type round struct {
	t       *work.Ticket
	cell    *work.Cell
	cfg     *config.Config
	build   buildReport
	summary summary
	loop    int    // build-report.json review_loop: the round under way is loop+1
	folder  string // review/round-<loop+1>, or its latest repeat
	packet  *Packet
	work    string
	pass    *work.NotesPass // a notes pass this round begins, written with its stage
}

// load reads the ticket for review. Refused under no-cell when MACH has no work for it here.
func load(t *work.Ticket) (*round, error) {
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	r := &round{t: t, cell: cell, cfg: cfg, work: t.Work(cell)}
	_, _ = store.ReadOr(t.Path("build-report.json"), &r.build)
	_, _ = store.ReadOr(t.Path("evidence", "summary.json"), &r.summary)
	r.loop = max(r.build.ReviewLoop, 0)
	folders := roundFolders(t.Dir, r.loop+1)
	r.folder = folders[len(folders)-1]
	r.packet = readPacket(r.folder)
	return r, nil
}

func readPacket(folder string) *Packet {
	var p Packet
	if found, err := store.ReadOr(filepath.Join(folder, "packet.json"), &p); !found || err != nil {
		return nil
	}
	return &p
}

// roundFolders are review/round-N and its repeats round-N.1, round-N.2, ... in order; always at least round-N, which may
// not exist yet.
func roundFolders(dir string, n int) []string {
	base := filepath.Join(dir, "review", "round-"+itoa(n))
	entries, _ := os.ReadDir(filepath.Join(dir, "review"))
	type repeat struct {
		k    int
		path string
	}
	var repeats []repeat
	prefix := "round-" + itoa(n) + "."
	for _, e := range entries {
		suffix, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.IsDir() || suffix == "" || strings.Trim(suffix, "0123456789") != "" {
			continue
		}
		k, _ := strconv.Atoi(suffix)
		repeats = append(repeats, repeat{k, filepath.Join(dir, "review", e.Name())})
	}
	sort.Slice(repeats, func(i, j int) bool { return repeats[i].k < repeats[j].k })
	out := []string{base}
	for _, r := range repeats {
		out = append(out, r.path)
	}
	return out
}

// label is a round folder's label: "1" for round-1, "1.1" for its repeat round-1.1.
func label(folder string) string { return strings.TrimPrefix(filepath.Base(folder), "round-") }

func (r *round) now() time.Time {
	if r.t.Env.Now != nil {
		return r.t.Env.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *round) stamp() string { return store.Stamp(r.now()) }

func (r *round) head(ctx context.Context) string { return gitx.At(r.work).Head(ctx) }

// openRound: a decided round is never written into again. Reviewing again under the same judging round (after the
// merge station voided an approval) opens round-N.1, round-N.2, ...; it does not use up one of the ticket's rounds.
func (r *round) openRound() {
	if isFile(filepath.Join(r.folder, "decision.json")) {
		n := len(roundFolders(r.t.Dir, r.loop+1))
		r.folder = filepath.Join(r.t.Dir, "review", "round-"+itoa(r.loop+1)+"."+itoa(n))
		r.packet = nil
	}
}

func (r *round) requireStarted(ctx context.Context) error {
	if r.packet == nil || r.packet.Head != r.head(ctx) {
		return refusal.Newf("not-started", "Review has not started for this build of %s.", r.t.ID).
			Then("Run: mach review start " + r.t.ID)
	}
	return nil
}

func (r *round) requireOpen() error {
	var d Decision
	if found, _ := store.ReadOr(filepath.Join(r.folder, "decision.json"), &d); found {
		return refusal.Newf("already-tallied", "This round was already decided: %s. Its record is kept as it is; a new round follows a new build or a new verification.", d.Outcome)
	}
	return nil
}

// limit is the ticket's rounds: review.max_loops and the rounds a person granted, read live from rounds.json.
func (r *round) limit() int { return r.t.Allowance().Limit(r.cfg) }

// counted is a round's number as it counts against the ticket's limit, read live: a person's start or carry-on made
// while the review was under way counts at the tally and the send-back, not the packet's copy from the start.
func (r *round) counted(n int) int { return n - r.t.Allowance().RoundsBase }

// votes are the votes cast in the round, in the panel's order.
func (r *round) votes() []castVote {
	var out []castVote
	if r.packet == nil {
		return nil
	}
	for _, seat := range r.packet.Panel {
		var v Vote
		if found, err := store.ReadOr(filepath.Join(r.folder, "votes", seat.Role+".json"), &v); found && err == nil {
			out = append(out, castVote{seat.Role, &v, seat.Advisory})
		}
	}
	return out
}

type castVote struct {
	role     string
	vote     *Vote
	advisory bool // the project's advisory seat (0.52.0): shown, never counted
}

// counting are the votes that count: every seat's but an advisory seat's, and only a vote (plain words alone are not one).
func counting(votes []castVote) []castVote {
	var out []castVote
	for _, v := range votes {
		if !v.advisory && v.vote.Voted() {
			out = append(out, v)
		}
	}
	return out
}

func voteOf(votes []castVote, role string) *Vote {
	for _, v := range votes {
		if v.role == role {
			return v.vote
		}
	}
	return nil
}

// stageTo sets the ticket's stage and its review outcome (cell.json "review") together.
func (r *round) stageTo(stage work.Stage, outcome string) error {
	cell, err := r.t.Update(func(c *work.Cell) error {
		c.Stage = stage
		c.Review = outcome
		if r.pass != nil {
			c.NotesPass = r.pass
		}
		return nil
	})
	if err == nil {
		r.cell = cell
	}
	return err
}

// writeDecision writes the round's decision and the latest one, review/decision.json, alike.
func (r *round) writeDecision(folder string, d *Decision) error {
	if err := store.Write(filepath.Join(folder, "decision.json"), d); err != nil {
		return err
	}
	return store.Write(r.t.Path("review", "decision.json"), d)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func gitOut(ctx context.Context, dir string, args ...string) string {
	res, err := gitx.At(dir).Run(ctx, args...)
	if err != nil || !res.OK() {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

func gitRaw(ctx context.Context, dir string, args ...string) string {
	res, err := gitx.At(dir).Run(ctx, args...)
	if err != nil || !res.OK() {
		return ""
	}
	return res.Stdout
}

func words(s string) string { return strings.Join(strings.Fields(s), " ") }

func str(s string) *string { return &s }

func val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
