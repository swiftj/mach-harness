package adr

// ---------------------------------------------------------------- parsing (adr.py's "parsing" section)

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mach/station/internal/pyjson"
)

// The patterns of adr.py, with Python's Unicode `\s` and `\d` and its end-of-text `$` written out (see py.go).
var (
	fileRE       = regexp.MustCompile(`^(` + digit + `{4})-([a-z0-9]+(?:-[a-z0-9]+)*)\.md` + eos)
	supersededRE = regexp.MustCompile(`(?i)^superseded by \[?(ADR-` + digit + `{4})\]?(?:\([^()` + wsClass + `]*\))?` + eos)
	topicRE      = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*` + eos)
	keyRE        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*` + eos)
	servesRE     = regexp.MustCompile(`^(TN-` + digit + `{2,})@([1-9]` + digit + `*)` + eos)
	itemIndentRE = regexp.MustCompile(`^` + ws + `+-` + ws + `+(.+)$`)
	itemRE       = regexp.MustCompile(`^-` + ws + `+(.+)$`)
	pairRE       = regexp.MustCompile(`^([^:` + wsClass + `][^:]*):(?:` + ws + `+(.*))?$`)
	fenceRE      = regexp.MustCompile(`^` + ws + `*(` + "```" + `|~~~)`)
	headingRE    = regexp.MustCompile(`^#` + ws + `+(` + nonWS + `.*?)` + ws + `*$`)
)

func scalar(raw string) string {
	value := strip(raw)
	if len(value) >= 2 && value[0] == value[len(value)-1] && (value[0] == '\'' || value[0] == '"') {
		return value[1 : len(value)-1]
	}
	return value
}

// FrontMatter is front_matter(text): the header's fields (each a string or a []any of strings, in the order first
// named), the body after it, and every problem found.
func FrontMatter(text string) (*pyjson.Map, string, []string) {
	problems := []string{}
	text = strings.TrimLeft(text, "\ufeff")
	lines := strings.Split(text, "\n")
	if strings.TrimRight(lines[0], "\r") != "---" {
		return pyjson.NewMap(), text, []string{"it has no header: the file must start with a '---' line, then 'status: ...', then '---'"}
	}
	end := -1
	for index := 1; index < len(lines); index++ {
		if strings.TrimRight(lines[index], "\r") == "---" {
			end = index
			break
		}
	}
	if end < 0 {
		return pyjson.NewMap(), text, []string{"its header is not closed: add a '---' line after the last field"}
	}
	fields := pyjson.NewMap()
	current, hasCurrent := "", false
	for i, raw := range lines[1:end] {
		number := i + 2
		line := strings.TrimRight(raw, "\r")
		if strings.Contains(line, "\t") {
			problems = append(problems, fmt.Sprintf("header line %d has a tab; use spaces", number))
			continue
		}
		if strip(line) == "" || strings.HasPrefix(lstrip(line), "#") {
			continue
		}
		item := itemIndentRE.FindStringSubmatch(line)
		if item == nil {
			item = itemRE.FindStringSubmatch(line)
		}
		if item != nil {
			list, isList := fields.Get(current).([]any)
			if !hasCurrent || !isList {
				problems = append(problems, fmt.Sprintf("header line %d is a list item that belongs to no field", number))
			} else {
				fields.Set(current, append(list, scalar(item[1])))
			}
			continue
		}
		pair := pairRE.FindStringSubmatch(line)
		first := []rune(line)[0]
		if pair == nil || isSpace(first) || !keyRE.MatchString(strip(pair[1])) {
			problems = append(problems, fmt.Sprintf("header line %d is not 'key: value' or a '  - item' line", number))
			hasCurrent = false
			continue
		}
		key, value := strip(pair[1]), strip(pair[2])
		if fields.Has(key) {
			problems = append(problems, fmt.Sprintf("the header names '%s' twice", key))
		}
		switch {
		case value == "":
			fields.Set(key, []any{})
		case strings.HasPrefix(value, "["):
			if !strings.HasSuffix(value, "]") {
				problems = append(problems, fmt.Sprintf("header line %d: a list in brackets must end with ']'", number))
				fields.Set(key, []any{})
			} else {
				inner := strip(value[1 : len(value)-1])
				list := []any{}
				if inner != "" {
					for _, part := range strings.Split(inner, ",") {
						list = append(list, scalar(part))
					}
				}
				fields.Set(key, list)
			}
		default:
			fields.Set(key, scalar(value))
		}
		current, hasCurrent = key, true
	}
	return fields, strings.Join(lines[end+1:], "\n"), problems
}

// header values are a string or a []any of strings: the items as a list of strings (`[value]` for a string).
func headerItems(value any) []string {
	switch x := value.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = pyStr(e)
		}
		return out
	case []string:
		return x
	}
	return nil
}

// CheckApplies is check_applies(value): the applies-to items as given, and the problems with them.
func CheckApplies(value any) ([]string, []string) {
	items := headerItems(value)
	problems := []string{}
	if len(items) == 0 {
		problems = append(problems, "'applies-to' is empty: list at least one of path:<glob>, app:<type>, topic:<word> or all, or leave the field out to mean all")
	}
	out := make([]string, 0, len(items))
	for _, raw := range items {
		item := strip(raw)
		out = append(out, item)
		kind, rest, _ := strings.Cut(item, ":")
		if item == "all" {
			continue
		}
		switch {
		case kind == "path" && rest != "":
			if problem := GlobProblem(rest); problem != "" {
				problems = append(problems, fmt.Sprintf("'applies-to' item '%s': %s", cut(item, 80), problem))
			}
		case kind == "app" && rest != "":
			if !slices.Contains(AppTypes, rest) {
				problems = append(problems, fmt.Sprintf("'applies-to' item '%s': the app type must be one of %s", cut(item, 80), strings.Join(AppTypes, ", ")))
			}
		case kind == "topic" && rest != "":
			if !topicRE.MatchString(rest) {
				problems = append(problems, fmt.Sprintf("'applies-to' item '%s': a topic is one lowercase word, or words joined by '-'", cut(item, 80)))
			}
		default:
			problems = append(problems, fmt.Sprintf("'applies-to' item '%s' is not path:<glob>, app:<type>, topic:<word> or all", cut(item, 80)))
		}
	}
	return out, problems
}

// CheckServes is check_serves(value): [{"need_id", "revision"}] and the problems with it. A revision too large for
// an int64 (Python's int has no limit) is reported as not a revision.
func CheckServes(value any) ([]*pyjson.Map, []string) {
	var raw []string
	if s, ok := value.(string); ok {
		raw = strings.Split(s, ",")
	} else {
		raw = headerItems(value)
	}
	items := []string{}
	for _, item := range raw {
		if strip(item) != "" {
			items = append(items, strip(item))
		}
	}
	if len(items) == 0 {
		return []*pyjson.Map{}, []string{"'serves' is empty: name each technical need at its revision, such as TN-01@2, or leave the field out"}
	}
	served := []*pyjson.Map{}
	problems := []string{}
	for _, item := range items {
		match := servesRE.FindStringSubmatch(item)
		var revision int64
		ok := match != nil
		if ok {
			revision, ok = atoi(match[2])
		}
		if !ok {
			problems = append(problems, fmt.Sprintf("'serves' item '%s' is not a technical need at a revision, such as TN-01@2", cut(item, 80)))
			continue
		}
		twice := false
		for _, entry := range served {
			if entry.Get("need_id") == match[1] {
				twice = true
			}
		}
		if twice {
			problems = append(problems, fmt.Sprintf("'serves' names %s twice", match[1]))
		} else {
			served = append(served, pyjson.M("need_id", match[1], "revision", revision))
		}
	}
	return served, problems
}

func anyList[T any](items []T) []any {
	out := make([]any, len(items))
	for i, e := range items {
		out[i] = e
	}
	return out
}

// Parse is parse(text, name): one ADR file as a record, with the keys in adr.py's order (id, number, file, title,
// status, superseded_by, applies_to, applies_to_given, digest, problems, binding, text, and serves when the header
// names it). A record with any problem never binds.
func Parse(text, name string) *pyjson.Map {
	base := name[strings.LastIndex(name, "/")+1:]
	match := fileRE.FindStringSubmatch(base)
	record := pyjson.NewMap()
	if match != nil {
		number, _ := atoi(match[1])
		record.Set("id", fmt.Sprintf("ADR-%04d", number)).Set("number", number)
	} else {
		record.Set("id", nil).Set("number", nil)
	}
	record.Set("file", name).Set("title", nil).Set("status", nil).Set("superseded_by", nil).
		Set("applies_to", []any{"all"}).Set("applies_to_given", false).Set("digest", Digest(text)).
		Set("problems", []any{}).Set("binding", false).Set("text", text)
	problems := []string{}
	if match == nil {
		problems = append(problems, "the file name must be NNNN-title.md: four digits, then lowercase words joined by '-'")
	}
	if len(text) > MaxBytes {
		problems = append(problems, fmt.Sprintf("the file is larger than %d KB", MaxBytes/1000))
	}
	fields, body, headerProblems := FrontMatter(text)
	problems = append(problems, headerProblems...)
	for _, wrong := range []string{"applies_to", "appliesTo", "applies to", "Applies-To"} {
		if fields.Has(wrong) {
			problems = append(problems, fmt.Sprintf("the header names '%s': MACH reads 'applies-to'", wrong))
		}
	}
	status := fields.Get("status")
	if !fields.Has("status") && len(headerProblems) == 0 {
		problems = append(problems, "the header has no 'status' field")
	} else if fields.Has("status") {
		value := ""
		if s, ok := status.(string); ok {
			value = strip(s)
		}
		if superseded := supersededRE.FindStringSubmatch(value); superseded != nil {
			record.Set("status", "superseded").Set("superseded_by", strings.ToUpper(superseded[1]))
		} else if value != "superseded" && slices.Contains(Statuses, value) {
			record.Set("status", value)
		} else {
			problems = append(problems, fmt.Sprintf("status '%s' is not one of: proposed, accepted, deprecated, rejected, superseded by ADR-NNNN", cut(pyStr(status), 60)))
		}
	}
	if fields.Has("applies-to") {
		applies, appliesProblems := CheckApplies(fields.Get("applies-to"))
		record.Set("applies_to", anyList(applies)).Set("applies_to_given", true)
		problems = append(problems, appliesProblems...)
	}
	if fields.Has("serves") {
		served, servesProblems := CheckServes(fields.Get("serves"))
		record.Set("serves", anyList(served))
		problems = append(problems, servesProblems...)
	}
	fenced := false
	for _, line := range strings.Split(body, "\n") {
		if fenceRE.MatchString(line) {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if heading := headingRE.FindStringSubmatch(line); heading != nil {
			record.Set("title", cut(heading[1], 200))
			break
		}
	}
	if record.Get("title") == nil {
		problems = append(problems, "it has no title: the first heading after the header must be '# <the decision>'")
	}
	record.Set("problems", anyList(problems))
	record.Set("binding", record.Get("status") == "accepted" && len(problems) == 0)
	return record
}
