package decide

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// The records this area owns, all on this machine alone (.factory/local, never shared):
//
//	answers/<ticket>.json   a person's answers to the spec's open questions, for the next grooming; private to this user
//	decided.json            the last decision on each ticket, for a second person deciding at once; private to this user
//	decide.lock             one decision at a time on this project

const (
	answersLimit = 256 * 1024
	answerLimit  = 4000
	leaveOpen    = "leave open"
)

// Answer is one of a person's answers, exactly as written.
type Answer struct {
	N         int    `json:"n"`
	Question  string `json:"question"`
	Answer    string `json:"answer,omitzero"`
	LeaveOpen bool   `json:"leave_open,omitzero"`
}

// Answers is .factory/local/answers/<ticket>.json: a person's answers, for the spec as it was when they gave them.
type Answers struct {
	TicketID   string     `json:"ticket_id"`
	By         string     `json:"by"`
	Via        string     `json:"via"`
	At         string     `json:"at"`
	SpecSHA256 *string    `json:"spec_sha256"`
	Answers    []Answer   `json:"answers"`
	Note       string     `json:"note"`
	Rest       store.Rest `json:"-"`
}

func answersPath(project, ticket string) string {
	return store.In(project).Local("answers", ticket+".json")
}

// recordedAnswersHash is the SHA-256 decide do recorded in the intake ledger for the ticket's answers.
func recordedAnswersHash(project, ticket string) string {
	ledger := loose.Read(filepath.Join(store.In(project).Factory(), "intake", "ledger.json"))
	return ledger.Obj("decisions").Obj("answers").Obj(ticket).S("sha256")
}

// trustedAnswers is a person's answers waiting to be folded into the spec as it is now, or nil. Trusted only when the
// file is a regular file whose SHA-256 is the one decide do recorded in the intake ledger: a file put there any other
// way is ignored.
func trustedAnswers(project, ticket, specSHA string) *Answers {
	path := answersPath(project, ticket)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2*answersLimit {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	sum := sha256.Sum256(raw)
	if want := recordedAnswersHash(project, ticket); want == "" || hex.EncodeToString(sum[:]) != want {
		return nil
	}
	var a Answers
	if store.Unmarshal(raw, &a) != nil || specSHA == "" || a.SpecSHA256 == nil || *a.SpecSHA256 != specSHA {
		return nil
	}
	return &a
}

// TrustedAnswersPath is the file holding a person's answers to the open questions of the spec whose SHA-256 is specSHA,
// when decide do recorded its hash; "" when there is none or it is not trusted. For the belt's next step.
// 0.38.1: act.trusted_answers with act.answers_path.
func TrustedAnswersPath(project, ticket, specSHA string) string {
	if trustedAnswers(project, ticket, specSHA) == nil {
		return ""
	}
	return answersPath(project, ticket)
}

func refuse(code, format string, args ...any) error { return refusal.Newf(code, format, args...) }

// readAnswers is a person's answers file, one entry per question, exactly as written. Refused, with what to change,
// unless every question is answered or left open and at least one is answered.
func readAnswers(path string, questions []Question) ([]Answer, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, refuse("answers-unreadable", "The answers file cannot be read. Give the path of a JSON file with --answers-file. Nothing was recorded.")
	}
	if !info.Mode().IsRegular() { // a FIFO or a device would hang the read, or never end
		return nil, refuse("answers-unreadable", "The answers file is not a regular file. Give the path of a JSON file with --answers-file. Nothing was recorded.")
	}
	if info.Size() > answersLimit {
		return nil, refuse("answers-too-large", "The answers file is larger than %d KB; keep each answer to the point. Nothing was recorded.", answersLimit/1024)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, refuse("answers-unreadable", "The answers file cannot be read. Give the path of a JSON file with --answers-file. Nothing was recorded.")
	}
	shape := `[{"n": 1, "answer": "..."}, {"n": 2, "leave_open": true}]`
	var top any
	if store.Unmarshal(raw, &top) != nil {
		return nil, refuse("answers-not-json", "The answers file is not JSON. It holds %s. Nothing was recorded.", shape)
	}
	if m, ok := top.(map[string]any); ok {
		top = m["answers"]
	}
	list, ok := top.([]any)
	if !ok {
		return nil, refuse("answers-not-a-list", "The answers file holds a list: %s. Nothing was recorded.", shape)
	}
	byNumber := map[int]Question{}
	for _, q := range questions {
		byNumber[q.N] = q
	}
	given := map[int]Answer{}
	for _, entry := range list {
		e, _ := entry.(map[string]any)
		f, isNum := e["n"].(float64)
		n := int(f)
		if !isNum || f != float64(n) || byNumber[n].N == 0 {
			shown, _ := store.Marshal(e["n"])
			return nil, refuse("answers-numbering", "Each answer names its question by number, 1 to %d; one does not (%s). Nothing was recorded.",
				len(questions), strings.TrimSpace(string(shown)))
		}
		if _, twice := given[n]; twice {
			return nil, refuse("answers-twice", "Question %d is answered twice: keep one answer. Nothing was recorded.", n)
		}
		answer, isText := e["answer"].(string)
		if e["leave_open"] == true || (isText && strings.ToLower(strings.TrimSpace(answer)) == leaveOpen) {
			given[n] = Answer{N: n, Question: byNumber[n].Text, LeaveOpen: true}
			continue
		}
		if !isText || strings.TrimSpace(answer) == "" {
			return nil, refuse("answers-missing", "Question %d has no answer: answer it, or mark it leave open. Nothing was recorded.", n)
		}
		if len([]rune(answer)) > answerLimit || strings.ContainsRune(answer, 0) {
			return nil, refuse("answers-too-long", "The answer to question %d is longer than %d characters or not plain text. Nothing was recorded.", n, answerLimit)
		}
		given[n] = Answer{N: n, Question: byNumber[n].Text, Answer: strings.TrimSpace(answer)}
	}
	var missing []string
	for _, q := range questions {
		if _, ok := given[q.N]; !ok {
			missing = append(missing, strconv.Itoa(q.N))
		}
	}
	if len(missing) > 0 {
		return nil, refuse("answers-missing", "%s %s %s no answer: answer each, or mark it leave open. Nothing was recorded.",
			explain.Plural(len(missing), "Question", "Questions"), strings.Join(missing, ", "), explain.Plural(len(missing), "has", "have"))
	}
	out := make([]Answer, 0, len(questions))
	anyAnswered := false
	for _, q := range questions {
		out = append(out, given[q.N])
		anyAnswered = anyAnswered || !given[q.N].LeaveOpen
	}
	if !anyAnswered {
		return nil, refuse("answers-all-open", "Every question is left open, so nothing would change. Answer at least one, or skip this ticket for now. Nothing was recorded.")
	}
	return out, nil
}

// writeAnswers writes the answers privately under .factory/local/answers/, then has their SHA-256 recorded in the
// intake ledger.
func (d *doer) writeAnswers(t *work.Ticket, answers []Answer, name, via string) (string, error) {
	if d.n.RecordAnswers == nil {
		return "", notJoined("the intake ledger, where a person's answers are recorded")
	}
	project := d.c.Project
	path := answersPath(project, t.ID)
	for _, folder := range []string{store.In(project).Factory(), store.In(project).Local(), filepath.Dir(path)} {
		if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", refuse("answers-link", "%s is a symbolic link, so the answers were not written through it. Nothing was recorded.", folder)
		}
	}
	cell := loose.Read(t.Path("cell.json"))
	record := Answers{TicketID: t.ID, By: name, Via: via, At: d.stamp(), Answers: answers,
		Note: "A person's answers to the spec's open questions. Data for the next grooming: each is that person's answer to its question."}
	if sha, ok := cell.Str("spec_sha256"); ok {
		record.SpecSHA256 = &sha
	}
	data, err := store.Marshal(&record)
	if err != nil {
		return "", err
	}
	if err := writePrivate(path, data); err != nil {
		return "", fmt.Errorf("writing the answers: %w", err)
	}
	sum := sha256.Sum256(data)
	if err := d.n.RecordAnswers(d.c, t.ID, AnswersEntry{SHA256: hex.EncodeToString(sum[:]), By: name, Via: via, At: record.At}); err != nil {
		return "", err
	}
	return path, nil
}

// writePrivate writes a file only this user can read, in a folder only this user can open.
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return store.WriteFile(path, data, 0o600)
}

// Decided is one ticket's last decision, in .factory/local/decided.json.
type Decided struct {
	Option string     `json:"option"`
	By     string     `json:"by"`
	Via    string     `json:"via"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

const decidedWithin = time.Hour // a decision this recent is said to a second person whose decision it made moot

func decidedPath(project string) string { return store.In(project).Local("decided.json") }

// remember keeps this decision as the ticket's last, on this machine, so a second person deciding at once is told of
// it. At most one entry per ticket, and none older than a day. A failure to keep it changes nothing.
func (d *doer) remember(ticket, key, by, via string) {
	path := decidedPath(d.c.Project)
	if info, err := os.Lstat(filepath.Dir(path)); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	var all map[string]Decided
	_ = store.Update(path, &all, func(m *map[string]Decided) error {
		kept := map[string]Decided{}
		for name, e := range *m {
			if then, ok := store.Time(e.At); ok && d.now.Sub(then) < 24*time.Hour {
				kept[name] = e
			}
		}
		kept[ticket] = Decided{Option: key, By: by, Via: via, At: d.stamp()}
		*m = kept
		return nil
	})
	_ = os.Chmod(path, 0o600)
}

// lastDecided is the decision recorded on this ticket in the last hour, if any.
func lastDecided(project, ticket string, now time.Time) *Decided {
	var all map[string]Decided
	if store.Read(decidedPath(project), &all) != nil {
		return nil
	}
	e, ok := all[ticket]
	if !ok || decidedWords[e.Option] == "" {
		return nil
	}
	then, ok := store.Time(e.At)
	if !ok {
		return nil
	}
	if age := now.Sub(then); age < -time.Minute || age >= decidedWithin {
		return nil
	}
	return &e
}

// workAtStake is what abandoning the ticket deletes that is nowhere else: its branch's commits the project's own
// folder's HEAD does not have, and the uncommitted files in its working copy. Read-only Git queries; nil when they
// cannot be counted.
func workAtStake(ctx context.Context, t *work.Ticket) *AtStake {
	cell := loose.Read(t.Path("cell.json"))
	if len(cell) == 0 {
		return nil
	}
	if cell.S("isolation") != "worktree" {
		return &AtStake{}
	}
	stake := &AtStake{}
	if branch := cell.S("branch"); branch != "" {
		out, err := gitx.At(t.Project).Out(ctx, "rev-list", "--count", "refs/heads/"+branch, "^HEAD")
		n, convErr := strconv.Atoi(out)
		if err != nil || convErr != nil {
			return nil
		}
		stake.UnmergedCommits = n
	}
	if info, err := os.Stat(t.Path("repo")); err == nil && info.IsDir() {
		if lines, err := gitx.At(t.Path("repo")).Lines(ctx, "status", "--porcelain", "--untracked-files=all"); err == nil {
			stake.UncommittedFiles = len(lines)
		}
	}
	return stake
}

// deciding holds the decision lock, .factory/local/decide.lock, from reading what is on offer until the station has
// answered: one decision at a time on this project. Not the intake lock, which the stations take themselves. It waits
// up to wait, telling onWait once when it has to; held is false when another decision held it for longer.
func deciding(ctx context.Context, project string, wait time.Duration, onWait func()) (release func(), held bool, err error) {
	path := store.In(project).Local("decide.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	deadline := time.Now().Add(wait)
	told := false
	for {
		unlock, busy, err := store.TryLock(path)
		if err != nil {
			return nil, false, err
		}
		if !busy {
			return unlock, true, nil
		}
		if !told && onWait != nil {
			told = true
			onWait()
		}
		if time.Now().After(deadline) {
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
