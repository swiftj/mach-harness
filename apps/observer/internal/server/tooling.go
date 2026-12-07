package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"mach/observer/internal/artifact"
	"mach/observer/internal/redact"
)

// Tooling changes (MACH 0.50.2): GET /api/v1/tooling serves the changes to the project's tooling (ignore files, lint and
// format settings, build scripts, CI) that `mach tooling land` landed without a ticket. Each landing appends one line to
// .factory/tooling.jsonl; the observer reads that file on request, read-only, newest first, at most maxToolingItems of
// them, from at most the file's last maxToolingBytes. A missing file is no changes; a torn or malformed line is skipped
// and counted.
//
// Codes, paths and the commit are served only when they are what they say they are. The person's name is served the way
// a parker's is (parked.go): a placeholder in the view, replaced by the name after the recorder's last filter ran
// (servingNames), and declared in display_policy.named. What the change does, the person's reason for landing it with a
// check not passing, and MACH's next step are free text: scrubbed, bounded and declared in display_policy.free_text.

const (
	maxToolingItems = 50
	maxToolingBytes = 1 << 20
	maxToolingFiles = 50
	toolingWhyMax   = 600
	toolingWordsMax = 2000
	toolingNextMax  = 600
)

var (
	toolingCheckRe  = regexp.MustCompile(`^(pass|fail|missing|unavailable|timeout)$`)
	toolingBranchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	// A pull request's address: https, a host, a path of plain characters; no credentials, query or fragment.
	toolingPullRe = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~-]+)+$`)
)

// toolingNamed and toolingFreeText join display_policy.named and display_policy.free_text.
var toolingNamed = map[string]any{"route": "/api/v1/tooling", "path": "items[].by", "from": ".factory/tooling.jsonl by",
	"max": artifact.MaxApproverName, "why": "the person who landed the tooling change, as MACH recorded them"}

var toolingFreeText = []map[string]any{
	{"route": "/api/v1/tooling", "path": "items[].why", "from": ".factory/tooling.jsonl why: what the change does, in the person's words", "max": toolingWhyMax},
	{"route": "/api/v1/tooling", "path": "items[].anyway", "from": ".factory/tooling.jsonl anyway: the person's reason to land it with a check not passing", "max": toolingWordsMax},
	{"route": "/api/v1/tooling", "path": "items[].next", "from": ".factory/tooling.jsonl next: what MACH said to do next", "max": toolingNextMax},
}

// toolingBasis is what every tooling reply says it was read from.
const toolingBasis = "Read from .factory/tooling.jsonl, which mach tooling land writes: one line for each change to the project's tooling landed without a ticket. Newest first."

type toolingView struct {
	At          *string  `json:"at"`
	Files       []string `json:"files"`
	FilesHidden int      `json:"files_hidden"`
	Why         *string  `json:"why"`
	By          *string  `json:"by"`
	Commit      *string  `json:"commit"`
	Branch      *string  `json:"branch"`
	Lint        *string  `json:"lint"`
	Test        *string  `json:"test"`
	Anyway      *string  `json:"anyway"`
	PullRequest *string  `json:"pull_request"`
	Next        *string  `json:"next"`
}

// ToolingRead is what readTooling found: the changes, newest first, and what it could not serve.
type ToolingRead struct {
	Items      []toolingView
	Unreadable int  // lines that are torn or not a change's record
	More       bool // older changes are in the file and not served
	names      map[string]string
}

// tailOf reads at most max bytes from the end of a plain file; cut is true when the file is longer.
func tailOf(p string, max int64) ([]byte, bool, bool) {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false, false
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, false, false
	}
	defer f.Close()
	size, cut := info.Size(), false
	if size > max {
		if _, err := f.Seek(size-max, io.SeekStart); err != nil {
			return nil, false, false
		}
		cut = true
	}
	b, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return nil, false, false
	}
	if cut {
		// The first line is part of an older one: dropped.
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			b = nil
		}
	}
	return b, cut, true
}

// readTooling reads root/.factory/tooling.jsonl. The served names are placeholders; names maps each to its name.
func readTooling(root string) ToolingRead {
	out := ToolingRead{Items: []toolingView{}}
	if root == "" {
		return out
	}
	b, cut, found := tailOf(filepath.Join(root, ".factory", "tooling.jsonl"), maxToolingBytes)
	if !found {
		return out
	}
	out.More = cut
	type line struct {
		At          any `json:"at"`
		Files       any `json:"files"`
		Why         any `json:"why"`
		By          any `json:"by"`
		Commit      any `json:"commit"`
		Branch      any `json:"branch"`
		Lint        any `json:"lint"`
		Test        any `json:"test"`
		Anyway      any `json:"anyway"`
		PullRequest any `json:"pull_request"`
		Next        any `json:"next"`
	}
	var lines []line
	for _, raw := range bytes.Split(b, []byte("\n")) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		var l line
		if raw[0] != '{' || json.Unmarshal(raw, &l) != nil {
			out.Unreadable++
			continue
		}
		lines = append(lines, l)
	}
	// Newest first: the file is appended to.
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	if len(lines) > maxToolingItems {
		lines, out.More = lines[:maxToolingItems], true
	}
	// Every name is learnt before any words are served, so words that name a person say "a person" there.
	people := redact.PeopleFor(root)
	names := make([]*string, len(lines))
	for i, l := range lines {
		if n := artifact.NameOf(l.By); n != nil {
			people.Learn(*n)
			names[i] = n
		}
	}
	nonce := make([]byte, 12)
	rand.Read(nonce)
	tag := hex.EncodeToString(nonce)
	text := func(v any, max int) *string {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil
		}
		if t, _ := bounded(s, root, max, true); t != "" {
			return &t
		}
		return nil
	}
	matched := func(re *regexp.Regexp, v any) *string {
		s, ok := v.(string)
		if !ok || !re.MatchString(s) || redact.Sensitive(s) {
			return nil
		}
		return &s
	}
	for i, l := range lines {
		v := toolingView{Files: []string{}, Why: text(l.Why, toolingWhyMax), Anyway: text(l.Anyway, toolingWordsMax), Next: text(l.Next, toolingNextMax),
			Commit: matched(releaseCommitRe, l.Commit), Lint: matched(toolingCheckRe, l.Lint), Test: matched(toolingCheckRe, l.Test)}
		if t, ok := timeOrNil(l.At).(string); ok {
			v.At = &t
		}
		if br := matched(toolingBranchRe, l.Branch); br != nil && !strings.Contains(*br, "..") {
			v.Branch = br
		}
		if pr := matched(toolingPullRe, l.PullRequest); pr != nil && len(*pr) <= 300 {
			v.PullRequest = pr
		}
		files, _ := l.Files.([]any)
		for _, f := range files {
			if p, ok := redact.RelPath(f); ok && len(v.Files) < maxToolingFiles {
				v.Files = append(v.Files, p)
			} else {
				v.FilesHidden++
			}
		}
		if names[i] != nil {
			token := "mach-tooling-" + tag + "-" + strconv.Itoa(i)
			out.names = setName(out.names, token, *names[i])
			v.By = &token
		}
		out.Items = append(out.Items, v)
	}
	return out
}

// tooling serves GET /api/v1/tooling: the recent tooling changes, newest first.
func (s *Server) tooling(w http.ResponseWriter, r *http.Request) {
	read := readTooling(s.opts.Root)
	if len(read.names) > 0 {
		w = servingNames(w, read.names)
	}
	writeJSON(w, http.StatusOK, ok(map[string]any{"items": read.Items, "more": read.More, "unreadable": read.Unreadable, "limit": maxToolingItems,
		"basis": toolingBasis, "render": "text only; never markup"}))
}
