package rules

import (
	"encoding/json/jsontext"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A published set is a fixed section of the project's issue body with a hidden marker carrying the set's revision and
// the SHA-256 of its items as canonical JSON, and an approval comment from a fixed template that repeats both and
// names the product manager. The product principles and the technical needs are each published this way. The SHA-256
// is over the items, not the section's text, so the folder form and the issue section are checked the same way.

// PublishedSet is what differs between the sets: the marker word, the heading, the items' shape and the lines each is
// written as. Extra is a set's part outside its items and its hash (the needs' kinds answered "nothing to say").
type PublishedSet[T any] struct {
	Name, Heading, Words, Short string

	problems      func([]T) []string
	canonical     func([]T) string
	sorted        func([]T) []T
	itemLines     func(T) []string
	readItem      func(lines []string, i int) (T, int, bool)
	decode        func(jsontext.Value) ([]T, bool) // the folder form's items, exactly in their shape
	extraLines    func([]string) []string
	readExtra     func(lines []string, i int) ([]string, int)
	extraProblems func([]T, []string) []string

	markerRE, approvalRE *regexp.Regexp
}

func newSet[T any](s PublishedSet[T]) *PublishedSet[T] {
	s.markerRE = regexp.MustCompile(`\A<!-- mach:` + s.Name + ` revision=([0-9]{1,6}) sha256=([0-9a-f]{64}) -->\z`)
	s.approvalRE = regexp.MustCompile(`<!-- mach:` + s.Name + `-approval revision=([0-9]{1,6}) by=(` + LoginPattern + `) sha256=([0-9a-f]{64}) -->`)
	if s.extraLines == nil {
		s.extraLines = func([]string) []string { return nil }
	}
	if s.readExtra == nil {
		s.readExtra = func(_ []string, i int) ([]string, int) { return nil, i }
	}
	if s.extraProblems == nil {
		s.extraProblems = func([]T, []string) []string { return nil }
	}
	return &s
}

// SHA256 is the digest of the items.
func (s *PublishedSet[T]) SHA256(items []T) string { return SHA256Hex(s.canonical(items)) }

// Problems says why items are not in the shape Product Studio writes.
func (s *PublishedSet[T]) Problems(items []T) []string { return s.problems(items) }

// Section is the fixed section of the project's body that holds the published set.
func (s *PublishedSet[T]) Section(revision int, items []T, extra []string) (string, error) {
	problems := append(s.problems(items), s.extraProblems(items, extra)...)
	if len(problems) > 0 || revision < 1 || revision >= 1_000_000 {
		if len(problems) > 3 {
			problems = problems[:3]
		}
		if len(problems) == 0 {
			problems = []string{"a revision of 1 or more"}
		}
		return "", errors.New(strings.ToLower(s.Words) + " to publish must be in Product Studio's shape: " + strings.Join(problems, "; "))
	}
	lines := []string{s.Heading, "", "<!-- mach:" + s.Name + " revision=" + itoa(revision) + " sha256=" + s.SHA256(items) + " -->", ""}
	for _, item := range s.sorted(items) {
		lines = append(append(lines, s.itemLines(item)...), "")
	}
	return strings.Join(append(lines, s.extraLines(extra)...), "\n"), nil
}

// Parsed is a set's section read back from a project body. Items and Extra are given only when it is intact: exactly
// what Product Studio writes for those items, with their SHA-256 matching the marker.
type Parsed[T any] struct {
	Revision int
	SHA256   string
	Items    []T
	Extra    []string
	Intact   bool
}

// Parse reads the set's section of a project body; nil when the body has none.
func (s *PublishedSet[T]) Parse(body string) *Parsed[T] {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for at := 2; at < len(lines); at++ {
		m := s.markerRE.FindStringSubmatch(lines[at])
		if m == nil || lines[at-2] != s.Heading || lines[at-1] != "" {
			continue
		}
		revision, _ := strconv.Atoi(m[1])
		digest := m[2]
		var items []T
		index := len(lines)
		if at+1 < len(lines) && lines[at+1] == "" {
			index = at + 2
		}
		for index < len(lines) {
			item, used, ok := s.readItem(lines, index)
			if !ok {
				break
			}
			items = append(items, item)
			index += used
			if index < len(lines) && lines[index] == "" {
				index++
			}
		}
		extra, end := s.readExtra(lines, index)
		text := strings.TrimRight(strings.Join(lines[at-2:end], "\n"), "\n")
		intact := false
		if revision >= 1 && len(items) > 0 && len(s.problems(items)) == 0 && len(s.extraProblems(items, extra)) == 0 && s.SHA256(items) == digest {
			section, err := s.Section(revision, items, extra)
			intact = err == nil && strings.TrimRight(section, "\n") == text
		}
		p := &Parsed[T]{Revision: revision, SHA256: digest, Intact: intact}
		if intact {
			p.Items, p.Extra = items, extra
			if p.Extra == nil {
				p.Extra = []string{}
			}
		}
		return p
	}
	return nil
}

// ApprovalComment is the comment that records a product manager's approval of one revision of the set.
func (s *PublishedSet[T]) ApprovalComment(revision int, login, sha256 string) (string, error) {
	if !IsLogin(login) || revision < 1 || revision >= 1_000_000 || !Hex64RE.MatchString(sha256) {
		return "", errors.New("an approval of the " + strings.ToLower(s.Words) + " names a revision, a GitHub account and the SHA-256")
	}
	return s.Words + " approved in MACH Product Studio by " + login + ": revision " + itoa(revision) + ".\n\n" +
		"- " + s.Short + " SHA-256: `" + sha256 + "`\n\n" +
		"<!-- mach:" + s.Name + "-approval revision=" + itoa(revision) + " by=" + login + " sha256=" + sha256 + " -->", nil
}

// SetApproval is one approval marker of a set.
type SetApproval struct {
	Revision int    `json:"revision"`
	By       string `json:"by"`
	SHA256   string `json:"sha256"`
}

// Approvals is every approval marker for the set in the bodies, in order.
func (s *PublishedSet[T]) Approvals(bodies ...string) []SetApproval {
	var found []SetApproval
	for _, body := range bodies {
		for _, m := range s.approvalRE.FindAllStringSubmatch(body, -1) {
			rev, _ := strconv.Atoi(m[1])
			found = append(found, SetApproval{Revision: rev, By: m[2], SHA256: m[3]})
		}
	}
	return found
}

func (s *PublishedSet[T]) approves(c Comment, p *Parsed[T]) bool {
	for _, a := range s.Approvals(c.Body) {
		if a.By == c.Login && a.Revision == p.Revision && a.SHA256 == p.SHA256 {
			return true
		}
	}
	return false
}

// TakeCheck is, for Product Studio, whether the set on a project's issue can be taken into a workspace. Problem is
// "none", "edited", "no_approval" or "". Whether the approval was edited is not checked here (the Factory checks it);
// the SHA-256 already binds the items.
type TakeCheck[T any] struct {
	Problem    string
	Revision   int
	SHA256     string
	ApprovedBy string
	Items      []T
	Extra      []string
}

func (s *PublishedSet[T]) TakeCheck(body string, comments []Comment) TakeCheck[T] {
	p := s.Parse(body)
	if p == nil {
		return TakeCheck[T]{Problem: "none"}
	}
	t := TakeCheck[T]{Revision: p.Revision, SHA256: p.SHA256}
	if !p.Intact {
		t.Problem = "edited"
		return t
	}
	by := ""
	for _, c := range comments {
		if s.approves(c, p) {
			by = c.Login
		}
	}
	if by == "" {
		t.Problem = "no_approval"
		return t
	}
	t.ApprovedBy, t.Items, t.Extra = by, p.Items, p.Extra
	return t
}

// Approvers are, for the Factory, the accounts whose role must be asked, in order: each wrote, as a person and
// unedited, an approval naming themselves for exactly the revision and SHA-256 the project's issue holds.
func (s *PublishedSet[T]) Approvers(body string, comments []Comment) []string {
	p := s.Parse(body)
	if p == nil || !p.Intact {
		return nil
	}
	var found []string
	for _, c := range comments {
		if c.App || c.Type != "User" || !Unedited(c) || contains(found, c.Login) {
			continue
		}
		if s.approves(c, p) {
			found = append(found, c.Login)
		}
	}
	return found
}

// FolderResult is the folder form checked: accepted only when its SHA-256 is that of its items.
type FolderResult[T any] struct {
	State    string
	Reason   string
	Revision *int
	SHA256   *string
	Items    []T
	Extra    []string
}

// FolderCheck checks the folder form, product/ready/<KEY>/<key>.json: {schema_version, revision, sha256, <key>[,
// <extraKey>]}, and nothing else.
func (s *PublishedSet[T]) FolderCheck(record jsontext.Value, key, extraKey string) FolderResult[T] {
	r := FolderResult[T]{State: "not_accepted"}
	upper := strings.ToUpper(key)
	raw := Object(record)
	want := []string{"schema_version", "revision", "sha256", key}
	if extraKey != "" {
		want = append(want, extraKey)
	}
	var items []T
	var extra []string
	ok := raw != nil && len(raw) == len(want)
	for _, k := range want {
		ok = ok && raw.Has(k)
	}
	version, vok := raw.Int("schema_version")
	revision, rok := raw.Int("revision")
	digest, _ := raw.Str("sha256")
	ok = ok && vok && version == 1 && rok && revision >= 1 && Hex64RE.MatchString(digest)
	if ok {
		items, ok = s.decode(raw[key])
	}
	if ok && extraKey != "" {
		extra, ok = stringList(raw[extraKey])
	}
	if !ok || len(s.problems(items)) > 0 || extraKey != "" && len(s.extraProblems(items, extra)) > 0 {
		r.Reason = "Not accepted: product/ready/" + upper + "/" + key + ".json is not in the form Product Studio writes."
		return r
	}
	rev := int(revision)
	r.Revision, r.SHA256 = &rev, &digest
	if s.SHA256(items) != digest {
		r.Reason = "Not accepted: the " + key + " in product/ready/" + upper + " are not the ones that were approved (their SHA-256 does not match)."
		return r
	}
	r.State, r.Items, r.Extra = "accepted", items, extra
	return r
}

func stringList(v jsontext.Value) ([]string, bool) {
	arr := Array(v)
	if arr == nil && Kind(v) != '[' {
		return nil, false
	}
	out := []string{}
	for _, item := range arr {
		s, ok := String(item)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// exactKeys reads an object with exactly these members, in any order.
func exactKeys(v jsontext.Value, keys ...string) (Raw, bool) {
	r := Object(v)
	if r == nil || len(r) != len(keys) {
		return nil, false
	}
	for _, k := range keys {
		if !r.Has(k) {
			return nil, false
		}
	}
	return r, true
}

func oneLineText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && s == OneLine(s) && Runes(s) <= limit
}

// sortByID orders items by ID, shorter IDs first, as their canonical text is.
func sortByID[T any](items []T, id func(T) string) []T {
	sorted := append([]T(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := id(sorted[i]), id(sorted[j])
		if Runes(a) != Runes(b) {
			return Runes(a) < Runes(b)
		}
		return a < b
	})
	return sorted
}
