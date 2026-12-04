// Package provenance is what an unattended execution was started with: a small, immutable snapshot taken once, at
// start, after the decision to start it was made and before the process is launched. It is stored on the execution's
// ledger record and on its execution.started event and never recomputed.
//
// It records digests, versions, identifiers, numbers and booleans only. Never a prompt, a command line, a path, a tool
// input, an environment value or a credential. The allowed-tool list is recorded as a digest and a count. It decides
// nothing: any failure yields {"provenance": null, "provenance_reason": "capture-failed"} and the execution starts
// exactly as it would have without it.
//
//	{"schema": 1,
//	 "mach":   {"version", "install": "project", "commit": null},
//	 "line":   {"digest", "count", "files": {"skill:<name>" | "agent:<name>" | "workflow:<name>": sha256}},
//	 "config": {"recorded", "digest", "models", "review": {"max_loops", "security_veto", "tiers"}, "max_parallel"},
//	 "policy": {"autonomy", "max_risk", "allow_merge", "max_parallel", "allowed_tools_digest", "allowed_tools_count"},
//	 "ticket": {"risk", "app_type"},
//	 "source": {"commit", "slice_revision", "slice_digest", "spec_sha256"},
//	 "config_id"}
//
// config_id is the SHA-256 of the canonical JSON of {line digest, config, policy}: two executions with the same
// config_id ran the same MACH files under the same configuration and policy. Numbers are canonical (2 and 2.0 are the
// same).
package provenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/store"
)

// Schema is the snapshot's version.
const Schema = 1

// Reason is what a failed capture records.
const Reason = "capture-failed"

// Bounds: what one capture may read. MACH's own files are a few hundred small ones.
const (
	MaxFiles     = 5000
	MaxEntries   = 20000 // every directory entry listed, kept or skipped
	MaxBytes     = 64 << 20
	Deadline     = 1500 * time.Millisecond
	maxSmallFile = 1 << 20
)

var (
	hexRE     = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	digestRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionRE = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
	partRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	tierRE    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	modelRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,63}$`)
)

var errTooLarge = errors.New("more to read than a capture may")

// budget is what one capture may still do.
type budget struct {
	files, entries int
	bytes          int64
	deadline       time.Time
}

func newBudget() *budget { return &budget{deadline: time.Now().Add(Deadline)} }

func (b *budget) spend(entries, files int, size int64) error {
	b.entries += entries
	b.files += files
	b.bytes += size
	if b.entries > MaxEntries || b.files > MaxFiles || b.bytes > MaxBytes || time.Now().After(b.deadline) {
		return errTooLarge
	}
	return nil
}

func sha(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }

func fileDigest(path string, b *budget) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if err := b.spend(0, 1, info.Size()); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// folderDigest is one digest over a folder's files: each file's relative name and SHA-256, in name order. Symbolic
// links, compiled Python and caches are not part of what a run loads, and are skipped; every entry listed counts.
func folderDigest(folder string, b *budget) (string, error) {
	var found []string
	err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err // an unreadable folder fails the capture: a digest that skipped it would look complete
		}
		if path != folder {
			if err := b.spend(1, 0, 0); err != nil {
				return err
			}
		}
		if d.IsDir() {
			if path != folder && (d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".pyc") || !d.Type().IsRegular() {
			return nil
		}
		found = append(found, path)
		return nil
	})
	if err != nil {
		return "", err
	}
	rel := func(p string) string { r, _ := filepath.Rel(folder, p); return filepath.ToSlash(r) }
	sort.Slice(found, func(i, j int) bool { return rel(found[i]) < rel(found[j]) })
	h := sha256.New()
	for _, path := range found {
		d, err := fileDigest(path, b)
		if err != nil {
			return "", err
		}
		raw, _ := hex.DecodeString(d)
		h.Write(append(append([]byte(rel(path)), 0), raw...))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Line is a digest per skill, agent and workflow of MACH's own that the run loads, and one over them all, named by role
// and name as installed ("skill:mach-build", "agent:mach-builder", "workflow:mach-belt"), never by path. Up to 0.38.1
// the names were the plugin's ("skill:build") and a plugin manifest was counted.
type Line struct {
	Digest string            `json:"digest"`
	Count  int               `json:"count"`
	Files  map[string]string `json:"files"`
}

// LineOf measures MACH's own files in the folder a run loads (the project's .claude): the skills mach and mach-*, the
// agents mach-*.md and the workflows mach-*.js. A person's own skills, agents and workflows there are not MACH's line.
func LineOf(dir string) (Line, error) {
	b := newBudget()
	files := map[string]string{}
	listed, _ := os.ReadDir(filepath.Join(dir, "skills"))
	if err := b.spend(len(listed), 0, 0); err != nil {
		return Line{}, err
	}
	for _, e := range listed {
		if e.IsDir() && e.Type()&fs.ModeSymlink == 0 && partRE.MatchString(e.Name()) && machsOwn(e.Name()) {
			d, err := folderDigest(filepath.Join(dir, "skills", e.Name()), b)
			if err != nil {
				return Line{}, err
			}
			files["skill:"+e.Name()] = d
		}
	}
	for _, kind := range []struct{ name, sub, suffix string }{{"agent", "agents", ".md"}, {"workflow", "workflows", ".js"}} {
		listed, _ := os.ReadDir(filepath.Join(dir, kind.sub))
		if err := b.spend(len(listed), 0, 0); err != nil {
			return Line{}, err
		}
		for _, e := range listed {
			stem, ok := strings.CutSuffix(e.Name(), kind.suffix)
			if ok && e.Type().IsRegular() && partRE.MatchString(stem) && strings.HasPrefix(stem, "mach-") {
				d, err := fileDigest(filepath.Join(dir, kind.sub, e.Name()), b)
				if err != nil {
					return Line{}, err
				}
				files[kind.name+":"+stem] = d
			}
		}
	}
	data, err := Canonical(files)
	if err != nil {
		return Line{}, err
	}
	return Line{Digest: sha(data), Count: len(files), Files: files}, nil
}

// Canonical is a value's canonical JSON: keys sorted, no spaces, ASCII only, and a whole float written as an integer,
// as 0.38.1 wrote it (json.dumps(..., sort_keys=True, separators=(",", ":"), ensure_ascii=True)).
func Canonical(v any) ([]byte, error) {
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := canonical(&out, jsontext.Value(data)); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func canonical(out *bytes.Buffer, v jsontext.Value) error {
	switch v.Kind() {
	case '{':
		var members map[string]jsontext.Value
		if err := json.Unmarshal(v, &members); err != nil {
			return err
		}
		keys := make([]string, 0, len(members))
		for k := range members {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteString(asciiString(k))
			out.WriteByte(':')
			if err := canonical(out, members[k]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	case '[':
		var items []jsontext.Value
		if err := json.Unmarshal(v, &items); err != nil {
			return err
		}
		out.WriteByte('[')
		for i, item := range items {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := canonical(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case '"':
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return err
		}
		out.WriteString(asciiString(s))
	case '0':
		n, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return err
		}
		if n == math.Trunc(n) && math.Abs(n) < 1e18 {
			out.WriteString(strconv.FormatInt(int64(n), 10))
		} else {
			out.WriteString(pyFloat(n))
		}
	default:
		out.Write(v)
	}
	return nil
}

// pyFloat writes a float as Python's repr does.
func pyFloat(n float64) string {
	s := strconv.FormatFloat(n, 'g', -1, 64)
	mant, exp, found := strings.Cut(s, "e")
	if !found {
		return s
	}
	sign, digits := exp[:1], strings.TrimLeft(exp[1:], "0") // Python writes 1e-05 and 1e+20
	if len(digits) < 2 {
		digits = strings.Repeat("0", 2-len(digits)) + digits
	}
	return mant + "e" + sign + digits
}

func asciiString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || r > 0x7e:
			if r > 0xffff {
				r -= 0x10000
				b.WriteString(`\u` + hex4(0xd800+(r>>10)) + `\u` + hex4(0xdc00+(r&0x3ff)))
			} else {
				b.WriteString(`\u` + hex4(r))
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func hex4(r rune) string {
	s := strconv.FormatInt(int64(r), 16)
	return strings.Repeat("0", 4-len(s)) + s
}

// smallJSON is a small JSON object, or nil when it is missing, unreadable, too large or not an object.
func smallJSON(path string) map[string]jsontext.Value {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSmallFile {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]jsontext.Value
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func whole(v jsontext.Value) *int64 {
	if v.Kind() != '0' {
		return nil
	}
	n, err := strconv.ParseFloat(string(v), 64)
	if err != nil || n != math.Trunc(n) {
		return nil
	}
	i := int64(n)
	return &i
}

func strOf(v jsontext.Value) (string, bool) {
	var s string
	return s, v.Kind() == '"' && json.Unmarshal(v, &s) == nil
}

// Mach is MACH as the run loads it.
type Mach struct {
	Version *string `json:"version"`
	Install *string `json:"install"`
	Commit  *string `json:"commit"`
}

// machOf is MACH as the project's install record names it: the version mach install wrote there.
func machOf(project, kind string) Mach {
	m := Mach{}
	if v, ok := strOf(smallJSON(filepath.Join(project, ".factory", ".mach-manifest.json"))["version"]); ok && versionRE.MatchString(v) {
		m.Version = &v
	}
	if kind == "project" {
		m.Install = &kind
	}
	return m
}

// machsOwn reports whether a skill folder in .claude/skills is MACH's: mach (the run skill) or mach-<station>.
func machsOwn(name string) bool { return name == "mach" || strings.HasPrefix(name, "mach-") }

// Model is a model name as configured, or its digest when it is not a plain identifier (a cloud ARN, a path).
func Model(name string) string {
	if modelRE.MatchString(name) {
		return name
	}
	return "sha256:" + sha([]byte(name))
}

// Tier is one review tier's rules, as configured.
type Tier struct {
	Approvals     *int64 `json:"approvals"`
	Reviewers     *int64 `json:"reviewers"`
	HumanApproval *bool  `json:"human_approval"`
}

// Review is the review settings a person reads.
type Review struct {
	MaxLoops     *int64          `json:"max_loops"`
	SecurityVeto *bool           `json:"security_veto"`
	Tiers        map[string]Tier `json:"tiers"`
}

// Config is .factory/config.json at this moment: a digest of all of it, and the values a person reads, as configured.
// A key the file does not set is null; no default is filled in.
type Config struct {
	Recorded    bool              `json:"recorded"`
	Digest      *string           `json:"digest"`
	Models      map[string]string `json:"models"`
	Review      *Review           `json:"review"`
	MaxParallel *int64            `json:"max_parallel"`
}

func boolOf(v jsontext.Value) *bool {
	if v.Kind() == 't' || v.Kind() == 'f' {
		b := v.Kind() == 't'
		return &b
	}
	return nil
}

// ConfigOf reads the project's settings for the snapshot.
func ConfigOf(project string) Config {
	data := smallJSON(store.In(project).Config())
	if data == nil {
		return Config{}
	}
	c := Config{Recorded: true}
	if raw, err := Canonical(data); err == nil {
		d := sha(raw)
		c.Digest = &d
	}
	var models map[string]jsontext.Value
	if data["models"].Kind() == '{' && json.Unmarshal(data["models"], &models) == nil {
		c.Models = map[string]string{}
		for _, tier := range sortedKeys(models, 16) {
			if name, ok := strOf(models[tier]); ok && tierRE.MatchString(tier) {
				c.Models[tier] = Model(name)
			}
		}
	}
	var review map[string]jsontext.Value
	if data["review"].Kind() == '{' && json.Unmarshal(data["review"], &review) == nil {
		r := &Review{Tiers: map[string]Tier{}, MaxLoops: whole(review["max_loops"]), SecurityVeto: boolOf(review["security_veto"])}
		for _, tier := range sortedKeys(review, 16) {
			var rules map[string]jsontext.Value
			if tierRE.MatchString(tier) && review[tier].Kind() == '{' && json.Unmarshal(review[tier], &rules) == nil {
				r.Tiers[tier] = Tier{Approvals: whole(rules["approvals"]), Reviewers: whole(rules["reviewers"]), HumanApproval: boolOf(rules["human_approval"])}
			}
		}
		c.Review = r
	}
	var factory map[string]jsontext.Value
	if data["factory"].Kind() == '{' && json.Unmarshal(data["factory"], &factory) == nil {
		c.MaxParallel = whole(factory["max_parallel"])
	}
	return c
}

func sortedKeys(m map[string]jsontext.Value, limit int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > limit {
		keys = keys[:limit]
	}
	return keys
}

// PolicyIn is the part of the effective policy a snapshot records.
type PolicyIn struct {
	Autonomy     string
	MaxRisk      string
	AllowMerge   *bool
	MaxParallel  *float64
	AllowedTools []string // nil: none recorded
}

// Policy is the effective policy's mode and the allowed-tool list's digest. The list itself is never recorded.
type Policy struct {
	Autonomy           *string  `json:"autonomy"`
	MaxRisk            *string  `json:"max_risk"`
	AllowMerge         *bool    `json:"allow_merge"`
	MaxParallel        *float64 `json:"max_parallel"`
	AllowedToolsDigest *string  `json:"allowed_tools_digest"`
	AllowedToolsCount  *int     `json:"allowed_tools_count"`
}

// project is the folder the tool list's rules name, replaced by a placeholder before it is hashed, so the digest is
// the same on every machine (0.38.1 replaced its interpreter's path the same way).
func policyOf(project string, p PolicyIn) Policy {
	out := Policy{AllowMerge: p.AllowMerge, MaxParallel: p.MaxParallel}
	if p.Autonomy == "observe" || p.Autonomy == "supervised" {
		out.Autonomy = &p.Autonomy
	}
	if p.MaxRisk == "Low" || p.MaxRisk == "Medium" || p.MaxRisk == "High" {
		out.MaxRisk = &p.MaxRisk
	}
	if p.AllowedTools != nil {
		tools := make([]string, len(p.AllowedTools))
		for i, t := range p.AllowedTools {
			if project != "" {
				t = strings.ReplaceAll(t, project, "<project>")
			}
			tools[i] = t
		}
		if data, err := Canonical(tools); err == nil {
			d, n := sha(data), len(tools)
			out.AllowedToolsDigest, out.AllowedToolsCount = &d, &n
		}
	}
	return out
}

// Ticket is the ticket's own risk and app type.
type Ticket struct {
	Risk    *string `json:"risk"`
	AppType *string `json:"app_type"`
}

func ticketOf(project, ticket string) Ticket {
	cell := smallJSON(store.In(project).Ticket(ticket, "cell.json"))
	t := Ticket{}
	if r, ok := strOf(cell["risk"]); ok && (r == "Low" || r == "Medium" || r == "High") {
		t.Risk = &r
	}
	if a, ok := strOf(cell["app_type"]); ok && tierRE.MatchString(a) {
		t.AppType = &a
	}
	return t
}

// SourceIn is where the work came from, as the intake ledger holds it.
type SourceIn struct {
	Commit     string
	Revision   *int64
	Digest     string
	SpecSHA256 string
}

// Source is that, checked.
type Source struct {
	Commit        *string `json:"commit"`
	SliceRevision *int64  `json:"slice_revision"`
	SliceDigest   *string `json:"slice_digest"`
	SpecSHA256    *string `json:"spec_sha256"`
}

func sourceOf(s SourceIn) Source {
	out := Source{SliceRevision: s.Revision}
	if hexRE.MatchString(s.Commit) {
		out.Commit = &s.Commit
	}
	if digestRE.MatchString(s.Digest) {
		out.SliceDigest = &s.Digest
	}
	if digestRE.MatchString(s.SpecSHA256) {
		out.SpecSHA256 = &s.SpecSHA256
	}
	return out
}

// Snapshot is the whole record.
type Snapshot struct {
	Schema   int    `json:"schema"`
	Mach     Mach   `json:"mach"`
	Line     Line   `json:"line"`
	Config   Config `json:"config"`
	Policy   Policy `json:"policy"`
	Ticket   Ticket `json:"ticket"`
	Source   Source `json:"source"`
	ConfigID string `json:"config_id"`
}

// Captured is the fields added to the execution's record and its execution.started event.
type Captured struct {
	Provenance       *Snapshot `json:"provenance"`
	ProvenanceReason string    `json:"provenance_reason,omitzero"`
}

// Capture takes the snapshot. It never fails: a failure is recorded as such, and the caller goes on exactly as it
// would have.
func Capture(ctx context.Context, project, dir, kind string, pol PolicyIn, ticket string, source SourceIn) (c Captured) {
	defer func() {
		if recover() != nil {
			c = Captured{ProvenanceReason: Reason}
		}
	}()
	line, err := LineOf(dir)
	if err != nil {
		return Captured{ProvenanceReason: Reason}
	}
	settings, rules := ConfigOf(project), policyOf(project, pol)
	id, err := Canonical(map[string]any{"line": line.Digest, "config": settings, "policy": rules})
	if err != nil {
		return Captured{ProvenanceReason: Reason}
	}
	return Captured{Provenance: &Snapshot{Schema: Schema, Mach: machOf(project, kind), Line: line, Config: settings, Policy: rules,
		Ticket: ticketOf(project, ticket), Source: sourceOf(source), ConfigID: sha(id)}}
}
