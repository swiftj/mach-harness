package product

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/issues/rules"
)

// MaxJSONBytes is the most a product file may hold; a larger one is refused as invalid, never parsed.
const MaxJSONBytes = 1024 * 1024

// Report is the structural check of a product memory. It is only structural: a report that is valid never
// authorizes the Factory to do anything (factory_authorized is always false).
type Report struct {
	Counts            Counts   `json:"counts"`
	Errors            []string `json:"errors"`
	FactoryAuthorized bool     `json:"factory_authorized"`
	ProjectID         *string  `json:"project_id"`
	Valid             bool     `json:"valid"`
	ValidationScope   string   `json:"validation_scope"`
	// LocalPolicy is the Factory's local policy as it reads here, when asked for (--policy).
	LocalPolicy *LocalPolicy `json:"local_policy,omitzero"`
}

// Counts is how many epics and slices were found.
type Counts struct {
	Epics  int `json:"epics"`
	Slices int `json:"slices"`
}

type obj map[string]jsontext.Value

var shapes = map[string][]string{
	"project": {"schema_version", "project_id", "name", "revision", "status", "vision", "outcomes"},
	"epic":    {"schema_version", "epic_id", "project_id", "revision", "title", "status", "acceptance_criteria"},
	"slice":   {"schema_version", "slice_id", "project_id", "epic_id", "revision", "title", "status", "dependencies", "open_questions", "spec_path", "spec_sha256"},
}

// Fields an artifact may carry or leave out.
var optional = map[string][]string{
	"slice": {"origin", "source", "tracking", "mocks", "serves", "kind", "small", "widened", "adopted"},
	"epic":  {"tracking", "serves", "for", "demo"},
}

var enums = map[string]map[string][]string{
	"project": {"status": ProjectStatuses},
	"epic":    {"status": EpicStatuses},
	"slice":   {"status": SliceStatuses},
}

var timestampRE = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})T([0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$`)

// IsTimestamp reports whether a value is an RFC 3339 date-time with a zone, as the records hold them.
func IsTimestamp(value string) bool {
	m := timestampRE.FindStringSubmatch(value)
	if m == nil {
		return false
	}
	if _, err := time.Parse("2006-01-02 15:04:05", m[1]+" "+m[2]); err != nil {
		return false
	}
	zone := m[3]
	if zone == "Z" {
		return true
	}
	h, _ := strconv.Atoi(zone[1:3])
	mi, _ := strconv.Atoi(zone[4:6])
	return h < 24 && mi < 60
}

// ---- reading raw JSON as 0.38.1's validator saw it ----

func (o obj) has(key string) bool { _, ok := o[key]; return ok }

func (o obj) str(key string) (string, bool) {
	v, ok := o[key]
	if !ok || v.Kind() != '"' {
		return "", false
	}
	var s string
	return s, json.Unmarshal(v, &s) == nil
}

// integer is a JSON number written as a whole number (Python's int, never a bool or 1.0).
func integer(v jsontext.Value) (int, bool) {
	if v.Kind() != '0' {
		return 0, false
	}
	n, err := strconv.Atoi(string(v))
	return n, err == nil
}

func (o obj) integer(key string) (int, bool) {
	v, ok := o[key]
	if !ok {
		return 0, false
	}
	return integer(v)
}

func isNull(v jsontext.Value) bool { return v.Kind() == 'n' }

func asObj(v jsontext.Value) (obj, bool) {
	if v.Kind() != '{' {
		return nil, false
	}
	var o obj
	return o, json.Unmarshal(v, &o) == nil
}

func asList(v jsontext.Value) ([]jsontext.Value, bool) {
	if v.Kind() != '[' {
		return nil, false
	}
	var l []jsontext.Value
	return l, json.Unmarshal(v, &l) == nil
}

func asStr(v jsontext.Value) (string, bool) {
	if v.Kind() != '"' {
		return "", false
	}
	var s string
	return s, json.Unmarshal(v, &s) == nil
}

func (o obj) keys() []string {
	out := make([]string, 0, len(o))
	for k := range o {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sameKeys(o obj, want ...string) bool {
	if len(o) != len(want) {
		return false
	}
	for _, k := range want {
		if !o.has(k) {
			return false
		}
	}
	return true
}

type checker struct{ errors []string }

func (c *checker) add(location, message string) { c.errors = append(c.errors, location+": "+message) }

func readObj(file, root string, c *checker) obj {
	location := filepath.ToSlash(relTo(root, file))
	info, err := os.Lstat(file)
	switch {
	case err != nil:
		c.add(location, err.Error())
		return nil
	case info.Mode()&os.ModeSymlink != 0:
		c.add(location, "symlink not permitted")
		return nil
	case info.Size() > MaxJSONBytes:
		c.add(location, fmt.Sprintf("larger than %d bytes; not read", MaxJSONBytes))
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		c.add(location, err.Error())
		return nil
	}
	v := jsontext.Value(data)
	if err := v.Compact(); err != nil {
		c.add(location, "not valid JSON")
		return nil
	}
	o, ok := asObj(v)
	if !ok {
		c.add(location, "expected JSON object")
		return nil
	}
	return o
}

func relTo(root, file string) string {
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return file
	}
	return rel
}

func isOrigin(v jsontext.Value) bool {
	o, ok := asObj(v)
	if !ok || !sameKeys(o, "kind", "repository", "number") {
		return false
	}
	kind, _ := o.str("kind")
	repo, rok := o.str("repository")
	n, nok := o.integer("number")
	return kind == "github_issue" && rok && RepositoryRE.MatchString(repo) && nok && n >= 1
}

func isSource(v jsontext.Value) bool {
	o, ok := asObj(v)
	if !ok || !sameKeys(o, "kind", "prd_id", "sha256", "lines", "map_slice") {
		return false
	}
	kind, _ := o.str("kind")
	prd, pok := o.str("prd_id")
	sha, sok := o.str("sha256")
	ms, mok := o.str("map_slice")
	if kind != "prd" || !pok || !PRDRE.MatchString(prd) || !sok || !HexRE.MatchString(sha) || !mok || !MapSliceRE.MatchString(ms) {
		return false
	}
	lines, ok := asList(o["lines"])
	if !ok || len(lines) < 1 || len(lines) > 200 {
		return false
	}
	for _, r := range lines {
		pair, ok := asList(r)
		if !ok || len(pair) != 2 {
			return false
		}
		a, aok := integer(pair[0])
		b, bok := integer(pair[1])
		if !aok || !bok || a < 1 || a > b {
			return false
		}
	}
	return true
}

func isServes(v jsontext.Value) bool {
	o, ok := asObj(v)
	if !ok || !sameKeys(o, "idea", "outcomes") {
		return false
	}
	idea, iok := o.str("idea")
	if !iok || !IdeaRE.MatchString(idea) {
		return false
	}
	list, ok := asList(o["outcomes"])
	if !ok || len(list) < 1 || len(list) > 50 {
		return false
	}
	last := 0
	for _, item := range list {
		s, ok := asStr(item)
		if !ok || !OutcomeRE.MatchString(s) {
			return false
		}
		n, _ := strconv.Atoi(s[2:])
		if n <= last {
			return false // in order, each once
		}
		last = n
	}
	return true
}

func isSmall(v jsontext.Value) bool {
	o, ok := asObj(v)
	if !ok || !sameKeys(o, "change", "shipped_rule") {
		return false
	}
	change, _ := o.str("change")
	if !slices.Contains(SmallChanges, change) {
		return false
	}
	if change == "adjustment" {
		return isNull(o["shipped_rule"])
	}
	rule, ok := o.str("shipped_rule")
	return ok && ShippedRuleRE.MatchString(rule)
}

func isWidened(v jsontext.Value) bool {
	o, ok := asObj(v)
	if !ok || !sameKeys(o, "at", "reason", "rule") {
		return false
	}
	at, aok := o.str("at")
	reason, rok := o.str("reason")
	if !aok || !IsTimestamp(at) || !rok || strings.TrimSpace(reason) == "" || len([]rune(reason)) > 1000 {
		return false
	}
	if isNull(o["rule"]) {
		return true
	}
	rule, ok := o.str("rule")
	return ok && SmallRuleRE.MatchString(rule)
}

func isMocks(v jsontext.Value) bool {
	list, ok := asList(v)
	if !ok || len(list) < 1 || len(list) > 4 {
		return false
	}
	var names []string
	for _, item := range list {
		o, ok := asObj(item)
		if !ok || !sameKeys(o, "sha256", "format", "width", "height", "bytes", "for", "binding", "note") {
			return false
		}
		sha, sok := o.str("sha256")
		format, _ := o.str("format")
		if !sok || !HexRE.MatchString(sha) || (format != "png" && format != "jpeg") {
			return false
		}
		for _, key := range []string{"width", "height", "bytes"} {
			if n, ok := o.integer(key); !ok || n < 1 {
				return false
			}
		}
		forNull := isNull(o["for"])
		if !forNull {
			f, ok := o.str("for")
			if !ok || !ScenarioRE.MatchString(f) {
				return false
			}
		}
		binding := o["binding"]
		if binding.Kind() != 't' && binding.Kind() != 'f' {
			return false
		}
		if binding.Kind() == 't' && forNull {
			return false
		}
		if !isNull(o["note"]) {
			note, ok := o.str("note")
			if !ok || note == "" || len([]rune(note)) > 200 {
				return false
			}
		}
		names = append(names, sha)
	}
	for i := 1; i < len(names); i++ {
		if names[i] <= names[i-1] {
			return false
		}
	}
	return true
}

func nonEmptyText(o obj, key string) bool {
	s, ok := o.str(key)
	return ok && strings.TrimSpace(s) != ""
}

func checkShape(kind string, o obj, location string, c *checker) {
	required := shapes[kind]
	var missing, unexpected []string
	for _, k := range required {
		if !o.has(k) {
			missing = append(missing, k)
		}
	}
	for _, k := range o.keys() {
		if !slices.Contains(required, k) && !slices.Contains(optional[kind], k) {
			unexpected = append(unexpected, k)
		}
	}
	sort.Strings(missing)
	for _, k := range missing {
		c.add(location, fmt.Sprintf("missing field '%s'", k))
	}
	for _, k := range unexpected {
		c.add(location, fmt.Sprintf("unexpected field '%s'", k))
	}
	if n, ok := o.integer("schema_version"); !ok || n != 1 {
		c.add(location, "schema_version must be integer 1")
	}
	if n, ok := o.integer("revision"); !ok || n < 1 {
		c.add(location, "revision must be a positive integer")
	}
	for key, re := range map[string]*regexp.Regexp{"project_id": ProjectRE, "epic_id": EpicRE, "slice_id": SliceRE} {
		if slices.Contains(required, key) {
			if s, ok := o.str(key); !ok || !re.MatchString(s) {
				c.add(location, "invalid "+key)
			}
		}
	}
	for _, key := range []string{"name", "title", "vision"} {
		if slices.Contains(required, key) && !nonEmptyText(o, key) {
			c.add(location, key+" must be nonempty text")
		}
	}
	for key, allowed := range enums[kind] {
		if s, ok := o.str(key); !ok || !slices.Contains(allowed, s) {
			c.add(location, "invalid "+key)
		}
	}
	for _, key := range []string{"outcomes", "acceptance_criteria", "dependencies", "open_questions"} {
		if !slices.Contains(required, key) {
			continue
		}
		list, ok := asList(o[key])
		good := ok
		var items []string
		for _, item := range list {
			s, sok := asStr(item)
			if !sok || strings.TrimSpace(s) == "" {
				good = false
			}
			items = append(items, s)
		}
		switch {
		case !good:
			c.add(location, key+" must be a list of nonempty strings")
		case key == "dependencies" && len(items) != len(unique(items)):
			c.add(location, key+" contains duplicate IDs")
		case key == "outcomes" && len(items) == 0:
			c.add(location, "outcomes must not be empty")
		}
	}
	if kind == "slice" {
		if v, ok := o["spec_path"]; ok && !isNull(v) && v.Kind() != '"' {
			c.add(location, "spec_path must be text or null")
		}
		if v, ok := o["spec_sha256"]; ok && !isNull(v) {
			if s, ok := asStr(v); !ok || !HexRE.MatchString(s) {
				c.add(location, "spec_sha256 must be lowercase 64-character SHA-256 or null")
			}
		}
		if o.has("origin") && !isOrigin(o["origin"]) {
			c.add(location, "origin must be {kind: github_issue, repository: OWNER/REPO, number: a positive integer}")
		}
		if o.has("source") && !isSource(o["source"]) {
			c.add(location, "source must be {kind: prd, prd_id: PRD-NN, sha256, lines: [[first, last], ...], map_slice}")
		}
		if o.has("mocks") && !isMocks(o["mocks"]) {
			c.add(location, "mocks must be 1 to 4 pictures in SHA-256 order, each {sha256, format: png or jpeg, width, height, bytes, for, binding, note}")
		}
		kindValue, _ := o.str("kind")
		if (o.has("kind") || o.has("small") || o.has("widened")) && (kindValue != KindSmall || !o.has("small")) {
			c.add(location, "a small change has kind 'small' and its small record; widened only with them")
		}
		if o.has("small") && !isSmall(o["small"]) {
			c.add(location, "small must be {change: fix with shipped_rule SLICE-NNN/FR-NN, or adjustment with shipped_rule null}")
		}
		if o.has("widened") && !isWidened(o["widened"]) {
			c.add(location, "widened must be {at: a date-time, reason: nonempty text, rule: a rule code or null}")
		}
	}
	if kind == "epic" {
		for _, key := range []string{"for", "demo"} {
			if o.has(key) && !nonEmptyText(o, key) {
				c.add(location, key+" must be nonempty text when it is given")
			}
		}
	}
	if o.has("serves") && !isServes(o["serves"]) {
		c.add(location, "serves must be {idea: IDEA-NNN, outcomes: [O-N, ...] in order, each once}")
	}
	if o.has("tracking") {
		t, ok := asObj(o["tracking"])
		jira, jok := t.str("jira")
		if !ok || !sameKeys(t, "jira") || !jok || !JiraRE.MatchString(jira) {
			c.add(location, "tracking must be {jira: a Jira issue key such as ABC-123}")
		}
	}
}

func unique(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// projectList is the frame principles.json and needs.json share: exactly schema_version 1, the project's ID, the list
// under key and the lists named in also. The list, or nil and false when the frame is wrong.
func projectList(o obj, projectID *string, c *checker, key string, also ...string) ([]jsontext.Value, bool) {
	location := "product/" + key + ".json"
	if o == nil {
		return nil, false
	}
	want := append([]string{"schema_version", "project_id", key}, also...)
	if n, ok := o.integer("schema_version"); !sameKeys(o, want...) || !ok || n != 1 {
		c.add(location, "must hold exactly schema_version 1, project_id and "+strings.Join(append([]string{key}, also...), " and "))
		return nil, false
	}
	if id, ok := o.str("project_id"); !ok || projectID == nil || id != *projectID {
		c.add(location, "project_id does not match project.json")
	}
	for _, name := range append([]string{key}, also...) {
		if _, ok := asList(o[name]); !ok {
			c.add(location, name+" must be a list")
			return nil, false
		}
	}
	list, _ := asList(o[key])
	return list, true
}

var principleFields = []string{"id", "title", "statement", "reason", "status", "revision"}

func checkPrinciples(o obj, projectID *string, c *checker) {
	const location = "product/principles.json"
	items, ok := projectList(o, projectID, c, "principles")
	if !ok {
		return
	}
	seen := map[string]bool{}
	for _, raw := range items {
		item, ok := asObj(raw)
		id, idok := item.str("id")
		if !ok || !sameKeys(item, principleFields...) || !idok || !PrincipleRE.MatchString(id) {
			c.add(location, "each principle needs exactly: "+strings.Join(principleFields, ", "))
			continue
		}
		if seen[id] {
			c.add(location, "duplicate principle "+id)
		}
		seen[id] = true
		status, _ := item.str("status")
		rev, rok := item.integer("revision")
		if (status != PrincipleActive && status != PrincipleRetired) || !rok || rev < 1 {
			c.add(location, id+" needs status active or retired and a positive revision")
		}
		for _, key := range []string{"title", "statement", "reason"} {
			if !nonEmptyText(item, key) {
				c.add(location, fmt.Sprintf("%s %s must be nonempty text", id, key))
			}
		}
	}
}

var needFields = []string{"need_id", "kind", "statement", "why", "status", "revision"}

func checkNeeds(o obj, projectID *string, c *checker) {
	const location = "product/needs.json"
	items, ok := projectList(o, projectID, c, "needs", "none")
	if !ok {
		return
	}
	seen := map[string]bool{}
	for _, raw := range items {
		item, isObj := asObj(raw)
		kind, _ := item.str("kind")
		fields := needFields
		if isObj && kind == "given" {
			fields = append(append([]string{}, needFields...), "said_by", "said_on")
		}
		id, idok := item.str("need_id")
		if !isObj || !sameKeys(item, fields...) || !idok || !NeedRE.MatchString(id) {
			c.add(location, "each need needs exactly: "+strings.Join(fields, ", "))
			continue
		}
		if seen[id] {
			c.add(location, "duplicate need "+id)
		}
		seen[id] = true
		if !slices.Contains(NeedKinds, kind) {
			c.add(location, fmt.Sprintf("%s kind must be one of %s", id, strings.Join(NeedKinds, ", ")))
		}
		status, _ := item.str("status")
		rev, rok := item.integer("revision")
		if (status != PrincipleActive && status != PrincipleRetired) || !rok || rev < 1 {
			c.add(location, id+" needs status active or retired and a positive revision")
		}
		keys := []string{"statement", "why"}
		if kind == "given" {
			keys = append(keys, "said_by", "said_on")
		}
		for _, key := range keys {
			if !nonEmptyText(item, key) {
				c.add(location, fmt.Sprintf("%s %s must be nonempty text", id, key))
			}
		}
	}
	none, _ := asList(o["none"])
	var kinds []string
	good := true
	for _, v := range none {
		s, ok := asStr(v)
		if !ok || !slices.Contains(NeedKinds, s) {
			good = false
		}
		kinds = append(kinds, s)
	}
	if !good || len(unique(kinds)) != len(kinds) {
		c.add(location, "none must list distinct kinds: "+strings.Join(NeedKinds, ", "))
	}
}

// safeSpec checks a slice's spec_path: inside specs/slices/, named for the slice, a real file.
func safeSpec(root, value, sliceID string) (string, string) {
	if strings.ContainsAny(value, "\\\x00") || strings.Contains(value, "//") {
		return "", "unsafe spec_path"
	}
	parts := strings.Split(value, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", "unsafe spec_path"
		}
	}
	if path.IsAbs(value) || len(parts) != 3 || parts[0] != "specs" || parts[1] != "slices" {
		return "", "spec_path must point into specs/slices/"
	}
	if m := SpecNameRE.FindStringSubmatch(parts[2]); m == nil || m[1] != sliceID {
		return "", "spec_path must match the slice ID and MACH spec naming convention"
	}
	full := filepath.Join(root, filepath.FromSlash(value))
	if IsLink(full) || !IsFile(full) {
		return "", "spec_path must be a real existing file (not a symlink)"
	}
	return full, ""
}

func cycleNodes(graph map[string][]string) []string {
	visiting, visited := map[string]bool{}, map[string]bool{}
	var cycle []string
	var visit func(node string, stack []string)
	visit = func(node string, stack []string) {
		if cycle != nil || visited[node] {
			return
		}
		if visiting[node] {
			at := slices.Index(stack, node)
			cycle = append(append([]string{}, stack[at:]...), node)
			return
		}
		visiting[node] = true
		for _, dep := range graph[node] {
			if _, ok := graph[dep]; ok {
				visit(dep, append(append([]string{}, stack...), dep))
			}
		}
		delete(visiting, node)
		visited[node] = true
	}
	var nodes []string
	for n := range graph {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, n := range nodes {
		visit(n, []string{n})
		if cycle != nil {
			break
		}
	}
	return cycle
}

// Validate is the structural check of the product memory whose draft folder is root (the folder holding product/): the
// shape of each record and how they refer to each other. It never judges a spec (the slice package does) and never
// authorizes the Factory. 0.38.1: product.py validate_workspace.
func Validate(root string) Report {
	root, _ = filepath.Abs(root)
	c := &checker{}
	report := Report{ValidationScope: ValidationScope, FactoryAuthorized: false}
	if IsLink(filepath.Join(root, "product")) {
		report.Errors = []string{"product: symlinked artifact directory is not permitted"}
		return report
	}
	project := readObj(filepath.Join(root, "product", "project.json"), root, c)
	if project != nil {
		checkShape("project", project, "product/project.json", c)
	}
	var projectID *string
	if id, ok := project.str("project_id"); ok {
		projectID = &id
	}
	docs := map[string]map[string]obj{}
	for _, kind := range []struct{ kind, folder, prefix, key string }{
		{"epic", "epics", "EPIC-", "epic_id"}, {"slice", "slices", "SLICE-", "slice_id"},
	} {
		entries := map[string]obj{}
		folder := filepath.Join(root, "product", kind.folder)
		if IsLink(folder) {
			c.add(filepath.ToSlash(relTo(root, folder)), "symlinked artifact directory is not permitted")
			continue
		}
		names, _ := filepath.Glob(filepath.Join(folder, kind.prefix+"*.json"))
		sort.Strings(names)
		re := EpicRE
		if kind.kind == "slice" {
			re = SliceRE
		}
		for _, name := range names {
			location := filepath.ToSlash(relTo(root, name))
			o := readObj(name, root, c)
			if o == nil {
				continue
			}
			checkShape(kind.kind, o, location, c)
			id, ok := o.str(kind.key)
			if !ok || !re.MatchString(id) {
				continue
			}
			if strings.TrimSuffix(filepath.Base(name), ".json") != id {
				c.add(location, "filename must match "+kind.key)
			}
			if _, dup := entries[id]; dup {
				c.add(location, "duplicate "+kind.key)
			}
			entries[id] = o
			if pid, ok := o.str("project_id"); !ok || projectID == nil || pid != *projectID {
				c.add(location, "project_id does not match project.json")
			}
		}
		docs[kind.kind] = entries
	}
	epics, slicesFound := docs["epic"], docs["slice"]
	graph := map[string][]string{}
	var ids []string
	for id := range slicesFound {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		entry := slicesFound[id]
		location := "product/slices/" + id + ".json"
		if epic, ok := entry.str("epic_id"); !ok || epics[epic] == nil {
			c.add(location, "epic_id is unknown")
		}
		deps, _ := asList(entry["dependencies"])
		graph[id] = []string{}
		for _, raw := range deps {
			dep, ok := asStr(raw)
			if ok {
				graph[id] = append(graph[id], dep)
			}
			if !ok || slicesFound[dep] == nil {
				c.add(location, fmt.Sprintf("unknown dependency '%s'", strings.Trim(string(raw), `"`)))
			}
			if dep == id {
				c.add(location, "self-dependency")
			}
		}
		if status, _ := entry.str("status"); status == Approved {
			if q, ok := asList(entry["open_questions"]); !ok || len(q) != 0 {
				c.add(location, "approved slice must have no open questions")
			}
			specPath, pok := entry.str("spec_path")
			sha, sok := entry.str("spec_sha256")
			if !pok || !sok || !HexRE.MatchString(sha) {
				c.add(location, "approved slice needs spec_path and spec_sha256")
			} else if target, issue := safeSpec(root, specPath, id); issue != "" {
				c.add(location, issue)
			} else if data, err := os.ReadFile(target); err == nil {
				sum := sha256.Sum256(data)
				if hex.EncodeToString(sum[:]) != sha {
					c.add(location, "spec_sha256 does not match spec content")
				}
			}
		}
	}
	if cycle := cycleNodes(graph); cycle != nil {
		c.add("product/slices", "dependency cycle: "+strings.Join(cycle, " -> "))
	}
	for _, file := range []struct {
		name  string
		check func(obj, *string, *checker)
	}{{"principles.json", checkPrinciples}, {"needs.json", checkNeeds}} {
		path := filepath.Join(root, "product", file.name)
		if _, err := os.Lstat(path); err == nil {
			file.check(readObj(path, root, c), projectID, c)
		}
	}
	report.ProjectID = projectID
	report.Counts = Counts{Epics: len(epics), Slices: len(slicesFound)}
	report.Errors = unique(c.errors)
	sort.Strings(report.Errors)
	if report.Errors == nil {
		report.Errors = []string{}
	}
	report.Valid = len(report.Errors) == 0
	return report
}

// principleProblems and needProblems are the issue rules' checks of the draft lists (the form Product Studio writes).
func principleProblems(items []Principle) []string {
	return rules.PrincipleProblems(PrinciplesForRules(items))
}

func needProblems(items []Need, none []string) []string {
	r := NeedsForRules(items)
	problems := rules.NeedProblems(r)
	if len(problems) == 0 {
		problems = rules.NeedsNoneProblems(r, none)
	}
	return problems
}

// PrincipleProblems is what the issue rules find wrong with a list of principles.
func PrincipleProblems(items []Principle) []string { return principleProblems(items) }

// NeedProblems is what the issue rules find wrong with a list of needs and the kinds with nothing to say.
func NeedProblems(items []Need, none []string) []string { return needProblems(items, none) }

// LocalPolicy is the Factory's local policy (.factory/local/runner.json) as Product Studio shows it: read only, and
// "disabled" for anything it cannot use. Whether it is in force is the supervisor's check, not this reader's.
type LocalPolicy struct {
	AutoSync bool   `json:"auto_sync"`
	Autonomy string `json:"autonomy"`
	Enabled  bool   `json:"enabled"`
	Paused   bool   `json:"paused"`
	Source   string `json:"source"` // "local-file" or "default-disabled"
}

// ReadLocalPolicy reads the Factory's local policy; it fails closed. 0.38.1: product.py read_local_policy.
func ReadLocalPolicy(project string) LocalPolicy {
	def := LocalPolicy{Autonomy: "observe", Source: "default-disabled"}
	path := filepath.Join(project, ".factory", "local", "runner.json")
	if IsLink(path) || !IsFile(path) {
		return def
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	o, ok := asObj(jsontext.Value(data))
	if !ok {
		return def
	}
	flags := map[string]bool{}
	for _, key := range []string{"enabled", "paused", "auto_sync"} {
		v := o[key]
		if v.Kind() != 't' && v.Kind() != 'f' {
			return def
		}
		flags[key] = v.Kind() == 't'
	}
	autonomy, _ := o.str("autonomy")
	version, vok := o.integer("schema_version")
	switch {
	case vok && version == 2:
		if autonomy != "observe" && autonomy != "supervised" {
			return def
		}
		for _, key := range []string{"runner_id", "machine", "project_root"} {
			if s, ok := o.str(key); !ok || s == "" {
				return def
			}
		}
	case vok && version == 1 && sameKeys(o, "schema_version", "enabled", "paused", "auto_sync", "autonomy"):
		if autonomy != "observe" && autonomy != "supervised" && autonomy != "extended" {
			return def
		}
	default:
		return def
	}
	return LocalPolicy{Enabled: flags["enabled"], Paused: flags["paused"], AutoSync: flags["auto_sync"], Autonomy: autonomy, Source: "local-file"}
}
