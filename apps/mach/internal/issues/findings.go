package issues

import (
	"context"
	"encoding/csv"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"mach/internal/gitx"
	"mach/internal/issues/rules"
)

// A security scanner's findings export read as data. Two formats: SARIF 2.1.0 (the fields named below, each as the
// specification defines it, with its section number), and a CSV with a header row naming rule or title, severity,
// file, line and description (confidence, finding ID and status optional). Everything taken from the file is
// untrusted: each text is cleaned, checked line by line for secret shapes (any value found removed from every field),
// redacted and bounded. A secret is reported by its kind and place only. The code snippet a scanner quotes is used,
// scrubbed, only inside the fingerprint and is never written anywhere.

const (
	ScanLabel          = "security-scan"
	DefaultMinSeverity = "medium"
	scanTitleLimit     = 160
	scanRuleLimit      = 200
	scanFileLimit      = 400
	scanDescLimit      = 4000
	scanSnippetLimit   = 4000
)

// Severities in rising order.
var Severities = []string{"info", "low", "medium", "high", "critical"}

var (
	levelSeverity = map[string]string{"error": "high", "warning": "medium", "note": "low", "none": "info"}
	severityWords = map[string]string{"critical": "critical", "crit": "critical", "high": "high", "error": "high", "medium": "medium", "moderate": "medium",
		"med": "medium", "warning": "medium", "low": "low", "note": "low", "info": "info", "informational": "info", "none": "info"}
	csvColumns = [][2]any{
		{"title", []string{"rule", "title", "name", "rule id", "ruleid", "check"}},
		{"severity", []string{"severity", "level"}},
		{"file", []string{"file", "file path", "filepath", "path", "location"}},
		{"line", []string{"line", "line number", "start line", "startline"}},
		{"description", []string{"description", "message", "details"}},
		{"confidence", []string{"confidence", "precision"}},
		{"finding_id", []string{"finding id", "findingid", "id"}},
		{"status", []string{"status", "state"}},
	}
	csvRequired    = []string{"title", "severity", "file", "line", "description"}
	closedStatuses = []string{"dismissed", "closed", "resolved", "fixed", "false positive", "suppressed"}
	sourceRE       = regexp.MustCompile(`[^a-z0-9-]+`)
	fingerprintRE  = regexp.MustCompile(`\A[0-9a-f]{16}\z`)
	schemaFileRE   = regexp.MustCompile(`(?i)(?:^|/)(?:schema\.prisma|schema\.rb|structure\.sql|[^/]*\.sql)$`)
	authWordRE     = regexp.MustCompile(`(?i)\A(?:auth[a-z]*|login|logout|sign-?in|sign-?up|sessions?|passwords?|oauth[0-9]?|sso|saml|openid|permissions?|rbac|acls?|roles?|credentials?|access[-_]?control)\z`)
	billingWordRE  = regexp.MustCompile(`(?i)\A(?:billing|payments?|invoices?|invoicing|checkout|subscriptions?|stripe|charges?|refunds?|pricing|wallets?|ledger)\z`)
)

// scanError is a problem with the findings file; nothing was filed.
type scanError struct{ msg string }

func (e *scanError) Error() string { return e.msg }

func scanErrorf(format string, args ...any) error { return &scanError{fmt.Sprintf(format, args...)} }

// finding is one finding as the file gave it.
type finding struct {
	tool, rule, title, severity, confidence, file string
	line                                          *int
	description, snippet, partial, findingID      string
}

func scoreSeverity(score float64) string {
	switch {
	case !(score > 0 && score <= 10):
		return ""
	case score >= 9:
		return "critical"
	case score >= 7:
		return "high"
	case score >= 4:
		return "medium"
	}
	return "low"
}

// severityWord is a severity from a word, or from a 0-10 score banded as GitHub code scanning bands security-severity.
func severityWord(v jsontext.Value) string {
	if f, ok := rules.Number(v); ok {
		return scoreSeverity(f)
	}
	return severityText(pyStr(v))
}

func severityText(s string) string {
	text := strings.ToLower(rules.OneLine(s))
	if text == "" {
		return ""
	}
	if w, ok := severityWords[text]; ok {
		return w
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		return scoreSeverity(f)
	}
	return ""
}

// textOf is the text of a SARIF message (3.11, 3.12): its text, else its markdown.
func textOf(v jsontext.Value) string {
	if o := rules.Object(v); o != nil {
		if s, ok := o.Str("text"); ok {
			return s
		}
		return o.S("markdown")
	}
	s, _ := rules.String(v)
	return s
}

// normalPath is a file location as a project-relative path where it can be: file:// removed, percent-decoding undone,
// ./ dropped.
func normalPath(uri string) string {
	text := strings.TrimSpace(uri)
	if strings.HasPrefix(strings.ToLower(text), "file:") {
		if u, err := url.Parse(text); err == nil {
			text = u.EscapedPath()
		}
	}
	if un, err := url.PathUnescape(text); err == nil {
		text = un
	}
	text = strings.ReplaceAll(text, `\`, "/")
	for strings.HasPrefix(text, "./") {
		text = text[2:]
	}
	return text
}

func sarifFindings(data jsontext.Value) ([]finding, []string, string, error) {
	top := rules.Object(data)
	if top == nil || top.S("version") != "2.1.0" || rules.Kind(top["runs"]) != '[' {
		return nil, nil, "", scanErrorf(`This is not a SARIF 2.1.0 log: its top level must have "version": "2.1.0" and a "runs" array (SARIF 3.13).`)
	}
	var found []finding
	var skipped []string
	tool := ""
	for _, runValue := range top.Arr("runs") {
		run := rules.Object(runValue)
		if run == nil {
			skipped = append(skipped, "a run that is not an object")
			continue
		}
		driver := run.Obj("tool").Obj("driver")
		name := driver.S("name") // 3.19.8
		if tool == "" {
			tool = name
		}
		ruleList := driver.Arr("rules") // 3.19.23
		results, has := run["results"]
		if !has || rules.Kind(results) == 'n' {
			continue
		}
		if rules.Kind(results) != '[' {
			skipped = append(skipped, "a run whose results are not an array")
			continue
		}
		for _, resultValue := range rules.Array(results) {
			result := rules.Object(resultValue)
			if result == nil {
				skipped = append(skipped, "a result that is not an object")
				continue
			}
			kind := "fail" // 3.27.9: absent means fail
			if result.Has("kind") {
				kind = pyStr(result["kind"])
			}
			if kind != "fail" {
				skipped = append(skipped, "not a failing result (kind "+rules.Cut(kind, 20)+")")
				continue
			}
			suppressed := false
			for _, s := range result.Arr("suppressions") {
				suppressed = suppressed || rules.Object(s).S("status") == "accepted"
			}
			if suppressed {
				skipped = append(skipped, "suppressed in the scanner (a suppression with status accepted, SARIF 3.35.3)")
				continue
			}
			if result.S("baselineState") == "absent" {
				skipped = append(skipped, "no longer present (baselineState absent)")
				continue
			}
			reference := result.Obj("rule")
			var descriptor rules.Raw
			index, iok := result.Int("ruleIndex") // 3.27.6, 3.27.7
			if !result.Has("ruleIndex") {
				index, iok = reference.Int("index")
			}
			if iok && index >= 0 && int(index) < len(ruleList) {
				descriptor = rules.Object(ruleList[index])
			}
			ruleID := pyStr(first(result["ruleId"], reference["id"], descriptor["id"])) // 3.27.5
			if descriptor == nil && ruleID != "" {
				for _, r := range ruleList {
					if o := rules.Object(r); o != nil && o.S("id") == ruleID {
						descriptor = o
						break
					}
				}
			}
			if _, isString := rules.String(first(result["ruleId"], reference["id"], descriptor["id"])); !isString || strings.TrimSpace(ruleID) == "" {
				skipped = append(skipped, "a result that names no rule")
				continue
			}
			level := pyStr(first(result["level"], descriptor.Obj("defaultConfiguration")["level"])) // 3.27.10
			if level == "" {
				level = "warning"
			}
			props, ruleProps := result.Obj("properties"), descriptor.Obj("properties")
			score := props["security-severity"]
			if !props.Has("security-severity") {
				score = ruleProps["security-severity"]
			}
			severity := ""
			if rules.Kind(score) != 0 && rules.Kind(score) != 'n' {
				severity = severityWord(score)
			}
			if severity == "" {
				severity = levelSeverity[level]
			}
			if severity == "" {
				skipped = append(skipped, "a result whose level is not error, warning, note or none")
				continue
			}
			var location rules.Raw
			for _, l := range result.Arr("locations") { // 3.27.12
				if location = rules.Object(l); location != nil {
					break
				}
			}
			physical := location.Obj("physicalLocation")
			region := physical.Obj("region")
			f := finding{tool: name, rule: ruleID, severity: severity, file: normalPath(physical.Obj("artifactLocation").S("uri")),
				description: textOf(result["message"]), snippet: textOf(region["snippet"]), findingID: result.S("guid")}
			f.title = textOf(descriptor["shortDescription"])
			if f.title == "" {
				f.title = pyStr(descriptor["name"])
			}
			if f.title == "" {
				f.title = ruleID
			}
			f.confidence = ruleProps.S("precision")
			if n, ok := region.Int("startLine"); ok && n > 0 { // 3.30.5
				line := int(n)
				f.line = &line
			}
			if partial := result.Obj("partialFingerprints"); len(partial) > 0 { // 3.27.17
				var pairs [][2]string
				for k, v := range partial {
					pairs = append(pairs, [2]string{k, pyStr(v)})
				}
				f.partial = rules.PyPairs(pairs)
			}
			found = append(found, f)
		}
	}
	return found, skipped, tool, nil
}

func headerKey(name string) string {
	return strings.ToLower(rules.OneLine(strings.NewReplacer("_", " ", "-", " ").Replace(name)))
}

func csvFindings(text string) ([]finding, []string, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, scanErrorf("The CSV file is empty: it needs a header row.")
	}
	if err != nil {
		return nil, nil, scanErrorf("The CSV file cannot be read: %v", err)
	}
	keys := make([]string, len(header))
	for i, h := range header {
		keys[i] = headerKey(h)
	}
	columns := map[string]int{}
	for _, c := range csvColumns {
		field, aliases := c[0].(string), c[1].([]string)
	alias:
		for _, a := range aliases {
			for i, k := range keys {
				if k == a {
					columns[field] = i
					break alias
				}
			}
		}
	}
	var missing []string
	for _, field := range csvRequired {
		if _, ok := columns[field]; !ok {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return nil, nil, scanErrorf("The CSV header has no column for: %s. It needs rule or title, severity, file, line and description "+
			"(confidence, finding ID and status are optional).", strings.Join(missing, ", "))
	}
	var found []finding
	var skipped []string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line, _ := r.FieldPos(0)
			return nil, nil, scanErrorf("The CSV file cannot be read past row %d: %v", line, err)
		}
		blank := true
		for _, cell := range row {
			blank = blank && strings.TrimSpace(cell) == ""
		}
		if blank {
			continue
		}
		cell := func(field string) string {
			if i, ok := columns[field]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		if status := strings.ToLower(cell("status")); contains(closedStatuses, status) {
			skipped = append(skipped, "marked "+rules.Cut(status, 20)+" in the export")
			continue
		}
		severity := severityText(cell("severity"))
		if severity == "" {
			skipped = append(skipped, "a row whose severity is not understood")
			continue
		}
		if cell("title") == "" || cell("file") == "" {
			skipped = append(skipped, "a row with no rule or title, or no file")
			continue
		}
		f := finding{rule: cell("title"), title: cell("title"), severity: severity, confidence: cell("confidence"), file: normalPath(cell("file")),
			description: cell("description"), findingID: cell("finding_id")}
		if n, err := strconv.Atoi(cell("line")); err == nil && n > 0 && strings.Trim(cell("line"), "0123456789") == "" {
			f.line = &n
		}
		found = append(found, f)
	}
	return found, skipped, nil
}

// readFindings is (format, findings, reasons any were set aside, tool name) from a file's bytes.
func (s *Station) readFindings(raw []byte, format, name string) (string, []finding, []string, string, error) {
	if len(raw) > s.Limits.MaxBytes {
		return "", nil, nil, "", scanErrorf("The file is %d bytes; the limit is %d. Nothing was read. Export fewer findings, or split the file.", len(raw), s.Limits.MaxBytes)
	}
	text := strings.ToValidUTF8(strings.TrimPrefix(string(raw), "\uFEFF"), "\uFFFD")
	if format == "" {
		lower := strings.ToLower(name)
		switch {
		case strings.HasSuffix(lower, ".csv"):
			format = "csv"
		case strings.HasSuffix(lower, ".sarif") || strings.HasSuffix(lower, ".json") || strings.HasPrefix(strings.TrimLeft(text, " \t\r\n"), "{"):
			format = "sarif"
		default:
			format = "csv"
		}
	}
	var found []finding
	var skipped []string
	tool := ""
	var err error
	if format == "sarif" {
		v := jsontext.Value(text)
		if !v.IsValid() {
			return "", nil, nil, "", scanErrorf("The SARIF file is not valid JSON.")
		}
		found, skipped, tool, err = sarifFindings(v)
	} else {
		found, skipped, err = csvFindings(text)
	}
	if err != nil {
		return "", nil, nil, "", err
	}
	if len(found) > s.Limits.MaxFindings {
		for range len(found) - s.Limits.MaxFindings {
			skipped = append(skipped, "beyond the first "+itoa(s.Limits.MaxFindings)+" findings in one file")
		}
		found = found[:s.Limits.MaxFindings]
	}
	return format, found, skipped, tool, nil
}

// secretValues are the values and kinds of every secret shape in these texts, line by line.
func (s *Station) secretValues(texts []string, path string) ([]string, []string) {
	var values, kinds []string
	for _, text := range texts {
		for _, line := range rules.SplitLines(rules.CleanText(text)) {
			for _, found := range s.Needs.secrets(path, line) {
				kinds = append(kinds, found.Kind)
				if len([]rune(found.Value)) >= 4 {
					values = append(values, found.Value)
				}
			}
		}
	}
	values = unique(values)
	// longest first, so a value inside another is never left half replaced
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && (len(values[j]) > len(values[j-1]) || len(values[j]) == len(values[j-1]) && values[j] < values[j-1]); j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
	return values, sortedUnique(kinds)
}

func unique(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range items {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func sortedUnique(items []string) []string {
	out := unique(items)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// scrub is text from the file made safe to store: every secret value found anywhere in the finding removed, any line
// that still has a secret's shape replaced by its kind, then cleaned, redacted and bounded.
func (s *Station) scrub(text string, values []string, path string, limit int, oneLine bool) string {
	text = rules.Cut(rules.CleanText(text), limit*4)
	for _, v := range values {
		text = strings.ReplaceAll(text, v, "<redacted>")
	}
	lines := rules.SplitLines(text)
	if len(lines) == 0 {
		lines = []string{""}
	}
	for i, line := range lines {
		if found := s.Needs.secrets(path, line); len(found) > 0 {
			lines[i] = "[a " + found[0].Kind + " was here; the value is not shown]"
		}
	}
	return rules.Bounded(strings.Join(lines, "\n"), limit, oneLine)
}

// scanFinding is a finding as MACH keeps it: identifiers and redacted, bounded text, its secret kinds, and its
// fingerprint.
type scanFinding struct {
	Source, Rule, Title, Severity, Confidence, File string
	Line                                            *int
	Description                                     string
	SecretKinds                                     []string
	Fingerprint                                     string
}

// SafeSource is a scanner's name as a label: lower case, letters, digits and hyphens.
func SafeSource(value string) string {
	s := strings.Trim(sourceRE.ReplaceAllString(strings.ToLower(value), "-"), "-")
	s = rules.Cut(s, 40)
	if s == "" {
		return "scanner"
	}
	return s
}

func (s *Station) prepare(f finding, source string) scanFinding {
	rawPath := normalPath(f.file)
	values, kinds := s.secretValues([]string{f.title, f.description, f.snippet, f.rule}, rawPath)
	path := s.scrub(rawPath, values, rawPath, scanFileLimit, true)
	rule := s.scrub(f.rule, values, rawPath, scanRuleLimit, true)
	// What locates the finding within its file, most stable first: the scrubbed snippet with its whitespace folded,
	// the scanner's partial fingerprints, its finding ID, else the line.
	region := "line:"
	if f.line != nil {
		region += itoa(*f.line)
	}
	if snippet := rules.OneLine(s.scrub(f.snippet, values, rawPath, scanSnippetLimit, false)); snippet != "" {
		region = "snippet:" + snippet
	} else if f.partial != "" {
		region = "partial:" + f.partial
	} else if f.findingID != "" {
		region = "id:" + f.findingID
	}
	return scanFinding{Source: source, Rule: rule, Title: s.scrub(f.title, values, rawPath, scanTitleLimit, true), Severity: f.severity,
		Confidence: s.scrub(f.confidence, values, rawPath, 40, true), File: path, Line: f.line,
		Description: s.scrub(f.description, values, rawPath, scanDescLimit, false), SecretKinds: kinds,
		Fingerprint: rules.PyListDigest(source, rule, path, region)[:16]}
}

// RiskFor is the tier a security finding at a file of the project starts from, and why: riskFor without a tracker.
// The intent station's small-change rules use it to tell a High-risk file (0.38.1: small.py loads scans.py risk_for).
func (s *Station) RiskFor(ctx context.Context, project, path string) (string, string) {
	t := &Tracker{ctx: ctx, Project: project, st: s}
	return t.riskFor(path)
}

// riskFor is the tier a finding at this file starts from, and why. Security findings are never below Medium; a file
// under what the intent station raises to High (sign-in or permissions, billing, a database schema, an existing
// contract) is High. Grooming may raise the tier further and never lowers it.
func (t *Tracker) riskFor(path string) (string, string) {
	n := t.st.Needs
	if n.contract(path) {
		present := false
		repo := gitx.At(t.Project)
		if repo.Has(t.ctx, "cat-file", "-e", "HEAD:"+path) {
			present = true
		} else if repo.Head(t.ctx) == "" {
			present = isFile(t.Project + "/" + path)
		}
		if present {
			return "High", "The finding is in a contract file that already exists in the project's own folder; changing it is High risk."
		}
	}
	tokens := strings.FieldsFunc(path, func(r rune) bool { return strings.ContainsRune("/_.-", r) })
	has := func(re *regexp.Regexp) bool {
		for _, tok := range tokens {
			if re.MatchString(tok) {
				return true
			}
		}
		return false
	}
	schema := schemaFileRE.MatchString(path)
	for _, tok := range tokens {
		schema = schema || strings.EqualFold(tok, "schema")
	}
	switch {
	case n.migration(strings.ToLower(path)) || schema:
		return "High", "The finding is in a database schema or migration file; a schema change is High risk."
	case has(authWordRE) || authAcrossSeparator(path):
		return "High", "The finding is in code for sign-in or permissions, which is High risk."
	case has(billingWordRE):
		return "High", "The finding is in code for billing or payments, which is High risk."
	}
	return "Medium", "A security finding is never handled below Medium risk."
}

// authAcrossSeparator catches the sign-in words 0.38.1 matched with a hyphen or underscore inside them (sign-in,
// sign_up, access-control), which splitting the path at those characters breaks apart.
func authAcrossSeparator(path string) bool {
	lower := "/" + strings.ToLower(path) + "/"
	for _, word := range []string{"sign-in", "sign-up", "access-control", "access_control"} {
		for _, sep := range []string{"/", "_", ".", "-"} {
			for _, end := range []string{"/", "_", ".", "-"} {
				if strings.Contains(lower, sep+word+end) {
					return true
				}
			}
		}
	}
	return false
}
