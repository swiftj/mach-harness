package build

// A small argparse: the parts of Python 3.15's argparse.ArgumentParser that build_parser uses, ported from its
// _parse_known_args so that every argv parses to the same namespace, or fails with the same message and exit code 2.
// Option strings are classified as argparse does (exact, --name=value, unique abbreviations, negative numbers and
// strings with spaces as positionals, '--'), positionals and optionals are consumed alternately with argparse's own
// nargs patterns, and the sub-command's parser runs on everything after the command's name. Usage and help texts are
// Python's, kept in usage_text.go.

import (
	"fmt"
	"regexp"
	"strings"

	"mach/station/internal/pyjson"
)

const (
	nargsOne      = ""
	nargsOptional = "?"
	nargsAny      = "*"
	nargsSome     = "+"
	nargsParser   = "A..."
	nargsNone     = "0"
)

type action struct {
	flags    []string // option strings; none for a positional
	dest     string
	kind     string // "store", "store_true", "append", "help", "parsers"
	nargs    string
	choices  []string
	typ      string // "", "int", "path"
	required bool
	def      any
	metavar  string
	group    int // the mutually exclusive group (from 1); 0 for none
}

type argParser struct {
	prog     string
	actions  []*action
	defaults map[string]any
	subs     map[string]*argParser // for the "parsers" action
	subOrder []string
	optMap   map[string]*action // _option_string_actions
	optOrder []string
}

func newParser(prog string) *argParser {
	p := &argParser{prog: prog, defaults: map[string]any{}, optMap: map[string]*action{}}
	p.add(&action{flags: []string{"-h", "--help"}, dest: "help", kind: "help", nargs: nargsNone})
	return p
}

func (p *argParser) add(a *action) *action {
	if a.kind == "" {
		a.kind = "store"
	}
	if len(a.flags) == 0 && a.kind == "store" && a.nargs != nargsOptional && a.nargs != nargsAny {
		a.required = true
	}
	if a.kind == "store_true" {
		a.nargs, a.def = nargsNone, false
	}
	p.actions = append(p.actions, a)
	for _, flag := range a.flags {
		p.optMap[flag] = a
		p.optOrder = append(p.optOrder, flag)
	}
	return a
}

// argError is argparse.ArgumentError: "argument <name>: <message>", or the message alone.
type argError struct {
	action *action
	msg    string
}

func (e *argError) Error() string {
	if e.action == nil {
		return e.msg
	}
	return "argument " + actionName(e.action) + ": " + e.msg
}

func actionName(a *action) string {
	switch {
	case len(a.flags) > 0:
		return strings.Join(a.flags, "/")
	case a.metavar != "":
		return a.metavar
	default:
		return a.dest
	}
}

// exitRequest is how a parser ends the program as argparse's sys.exit does: the code, and what was already printed.
type exitRequest struct{ code int }

type optionTuple struct {
	action   *action
	flag     string
	sep      *string
	explicit *string
}

func strp(s string) *string { return &s }

var negativeNumberRe = regexp.MustCompile(`\A-` + D + `+\n?\z|\A-` + D + `*\.` + D + `+\n?\z`)

func (p *argParser) parseOptional(arg string) []optionTuple {
	if arg == "" || arg[0] != '-' {
		return nil
	}
	if a, ok := p.optMap[arg]; ok {
		return []optionTuple{{action: a, flag: arg}}
	}
	if len([]rune(arg)) == 1 {
		return nil
	}
	if name, value, found := strings.Cut(arg, "="); found {
		if a, ok := p.optMap[name]; ok {
			return []optionTuple{{action: a, flag: name, sep: strp("="), explicit: strp(value)}}
		}
	}
	if tuples := p.optionTuples(arg); len(tuples) > 0 {
		return tuples
	}
	if negativeNumberRe.MatchString(arg) {
		return nil // the parser has no option that looks like a negative number
	}
	if strings.Contains(arg, " ") {
		return nil
	}
	return []optionTuple{{flag: arg}}
}

func (p *argParser) optionTuples(arg string) []optionTuple {
	var out []optionTuple
	runes := []rune(arg)
	prefix, value, found := strings.Cut(arg, "=")
	var sep, explicit *string
	if found {
		sep, explicit = strp("="), strp(value)
	}
	if len(runes) > 1 && runes[1] == '-' {
		for _, flag := range p.optOrder {
			if strings.HasPrefix(flag, prefix) {
				out = append(out, optionTuple{action: p.optMap[flag], flag: flag, sep: sep, explicit: explicit})
			}
		}
		return out
	}
	short, shortExplicit := string(runes[:2]), string(runes[2:])
	for _, flag := range p.optOrder {
		if flag == short {
			out = append(out, optionTuple{action: p.optMap[flag], flag: flag, sep: strp(""), explicit: strp(shortExplicit)})
		} else if strings.HasPrefix(flag, prefix) {
			out = append(out, optionTuple{action: p.optMap[flag], flag: flag, sep: sep, explicit: explicit})
		}
	}
	return out
}

func nargsPattern(a *action) string {
	option := len(a.flags) > 0
	switch a.nargs {
	case nargsOne:
		if option {
			return "(A)"
		}
		return "(-*A-*)"
	case nargsOptional:
		if option {
			return "(A?)"
		}
		return "(-*A?-*)"
	case nargsAny:
		if option {
			return "(A*)"
		}
		return "(-*[A-]*)"
	case nargsSome:
		if option {
			return "(A+)"
		}
		return "(-*A[A-]*)"
	case nargsParser:
		if option {
			return "(A[AO]*)"
		}
		return "(-*A[-AO]*)"
	}
	if option {
		return "()"
	}
	return "(-*)"
}

func (p *argParser) matchArgument(a *action, pattern string) (int, error) {
	m := regexp.MustCompile(`\A` + nargsPattern(a)).FindStringSubmatch(pattern)
	if m == nil {
		msg := map[string]string{nargsOne: "expected one argument", nargsOptional: "expected at most one argument", nargsSome: "expected at least one argument"}[a.nargs]
		return 0, &argError{a, msg}
	}
	return len(m[1]), nil
}

func (p *argParser) matchPartial(actions []*action, pattern string) []int {
	for i := len(actions); i > 0; i-- {
		var b strings.Builder
		for _, a := range actions[:i] {
			b.WriteString(nargsPattern(a))
		}
		re := regexp.MustCompile(`\A` + b.String())
		m := re.FindStringSubmatchIndex(pattern)
		if m == nil {
			continue
		}
		result := make([]int, i)
		for k := 0; k < i; k++ {
			result[k] = m[2*k+3] - m[2*k+2]
		}
		if m[1] < len(pattern) && pattern[m[1]] == 'O' {
			for len(result) > 0 && result[len(result)-1] == 0 {
				result = result[:len(result)-1]
			}
		}
		return result
	}
	return nil
}

// parseArgs is parse_args: the namespace, or the printed error and an exitRequest (2; 0 after --help).
func (p *argParser) parseArgs(args []string) (map[string]any, error) {
	ns, extras, err := p.parseKnownArgs(args, nil)
	if err != nil {
		return nil, err
	}
	if len(extras) > 0 {
		return nil, p.fail("unrecognized arguments: " + strings.Join(extras, " "))
	}
	return ns, nil
}

// fail is parser.error(message): the usage and the message on stderr, exit code 2.
func (p *argParser) fail(message string) error {
	Warn(strings.TrimRight(usageOf(p.prog), "\n"))
	_, _ = fmt.Fprintf(Stderr, "%s: error: %s\n", p.prog, message)
	return &exitRequest{code: 2}
}

func (e *exitRequest) Error() string { return fmt.Sprintf("exit %d", e.code) }

func (p *argParser) parseKnownArgs(args []string, ns map[string]any) (map[string]any, []string, error) {
	if ns == nil {
		ns = map[string]any{}
	}
	for _, a := range p.actions {
		if a.kind == "help" {
			continue
		}
		if _, ok := ns[a.dest]; !ok {
			ns[a.dest] = a.def
		}
	}
	for dest, value := range p.defaults {
		if _, ok := ns[dest]; !ok {
			ns[dest] = value
		}
	}
	extras, err := p.parse(args, ns)
	if err != nil {
		if exit, ok := err.(*exitRequest); ok {
			return nil, nil, exit
		}
		return nil, nil, p.fail(err.Error())
	}
	if more, ok := ns[unrecognized].([]string); ok {
		extras = append(extras, more...)
		delete(ns, unrecognized)
	}
	return ns, extras, nil
}

const unrecognized = "_UNRECOGNIZED_ARGS_ATTR"

func (p *argParser) parse(args []string, ns map[string]any) ([]string, error) {
	conflicts := map[*action][]*action{}
	for _, a := range p.actions {
		if a.group == 0 {
			continue
		}
		for _, b := range p.actions {
			if b != a && b.group == a.group {
				conflicts[a] = append(conflicts[a], b)
			}
		}
	}
	options := map[int][]optionTuple{}
	var pattern strings.Builder
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			pattern.WriteByte('-')
			for i++; i < len(args); i++ {
				pattern.WriteByte('A')
			}
			break
		}
		if tuples := p.parseOptional(args[i]); tuples != nil {
			options[i] = tuples
			pattern.WriteByte('O')
		} else {
			pattern.WriteByte('A')
		}
	}
	patternText := pattern.String()
	seen := map[*action]bool{}
	seenNonDefault := map[*action]bool{}

	takeAction := func(a *action, strs []string, flag string) error {
		seen[a] = true
		value, err := p.values(a, strs)
		if err != nil {
			return err
		}
		if len(a.flags) > 0 || len(strs) > 0 {
			seenNonDefault[a] = true
			for _, other := range conflicts[a] {
				if seenNonDefault[other] {
					return &argError{a, "not allowed with argument " + actionName(other)}
				}
			}
		}
		switch a.kind {
		case "store":
			ns[a.dest] = value
		case "store_true":
			ns[a.dest] = true
		case "append":
			items, _ := ns[a.dest].([]string)
			ns[a.dest] = append(append([]string{}, items...), value.(string))
		case "help":
			_, _ = fmt.Fprint(Stdout, helpOf(p.prog))
			return &exitRequest{code: 0}
		case "parsers":
			values := value.([]string)
			name := values[0]
			ns[a.dest] = name
			sub := p.subs[name]
			subNS, more, err := sub.parseKnownArgs(values[1:], nil)
			if err != nil {
				return err
			}
			for k, v := range subNS {
				ns[k] = v
			}
			if len(more) > 0 {
				existing, _ := ns[unrecognized].([]string)
				ns[unrecognized] = append(existing, more...)
			}
		}
		return nil
	}

	var extras []string
	consumeOptional := func(start int) (int, error) {
		tuples := options[start]
		if len(tuples) > 1 {
			var names []string
			for _, t := range tuples {
				names = append(names, t.flag)
			}
			return 0, &argError{nil, "ambiguous option: " + args[start] + " could match " + strings.Join(names, ", ")}
		}
		t := tuples[0]
		a, flag, sep, explicit := t.action, t.flag, t.sep, t.explicit
		type taken struct {
			a    *action
			strs []string
			flag string
		}
		var actions []taken
		stop := start + 1
		for {
			if a == nil {
				extras = append(extras, args[start])
				return start + 1, nil
			}
			if explicit != nil {
				count, err := p.matchArgument(a, "A")
				if err != nil {
					return 0, err
				}
				if count == 0 && flag[1] != '-' && *explicit != "" {
					if (sep != nil && *sep != "") || (*explicit)[0] == '-' {
						return 0, &argError{a, "ignored explicit argument " + pyjson.PyRepr(*explicit)}
					}
					actions = append(actions, taken{a, nil, flag})
					rest := []rune(*explicit)
					flag = "-" + string(rest[0])
					if next, ok := p.optMap[flag]; ok {
						a = next
						left := string(rest[1:])
						switch {
						case left == "":
							sep, explicit = nil, nil
						case left[0] == '=':
							sep, explicit = strp("="), strp(left[1:])
						default:
							sep, explicit = strp(""), strp(left)
						}
						continue
					}
					extras = append(extras, "-"+*explicit)
					stop = start + 1
					break
				} else if count == 1 {
					actions = append(actions, taken{a, []string{*explicit}, flag})
					stop = start + 1
					break
				}
				return 0, &argError{a, "ignored explicit argument " + pyjson.PyRepr(*explicit)}
			}
			from := start + 1
			count, err := p.matchArgument(a, patternText[from:])
			if err != nil {
				return 0, err
			}
			stop = from + count
			actions = append(actions, taken{a, args[from:stop], flag})
			break
		}
		for _, item := range actions {
			if err := takeAction(item.a, item.strs, item.flag); err != nil {
				return 0, err
			}
		}
		return stop, nil
	}

	var positionals []*action
	for _, a := range p.actions {
		if len(a.flags) == 0 {
			positionals = append(positionals, a)
		}
	}
	consumePositionals := func(start int) (int, error) {
		counts := p.matchPartial(positionals, patternText[start:])
		for k, count := range counts {
			a := positionals[k]
			strs := append([]string{}, args[start:start+count]...)
			if a.nargs == nargsParser {
				if patternText[start] == '-' {
					strs = removeFirst(strs, "--")
				}
			} else if strings.Contains(patternText[start:start+count], "-") {
				strs = removeFirst(strs, "--")
			}
			start += count
			if err := takeAction(a, strs, ""); err != nil {
				return 0, err
			}
		}
		positionals = positionals[len(counts):]
		return start, nil
	}

	start := 0
	maxOption := -1
	for i := range options {
		maxOption = max(maxOption, i)
	}
	for start <= maxOption {
		next := start
		for next <= maxOption {
			if _, ok := options[next]; ok {
				break
			}
			next++
		}
		if start != next {
			end, err := consumePositionals(start)
			if err != nil {
				return nil, err
			}
			if end > start {
				start = end
				continue
			}
			start = end
		}
		if _, ok := options[start]; !ok {
			extras = append(extras, args[start:next]...)
			start = next
		}
		var err error
		if start, err = consumeOptional(start); err != nil {
			return nil, err
		}
	}
	stop, err := consumePositionals(start)
	if err != nil {
		return nil, err
	}
	extras = append(extras, args[stop:]...)

	var required []string
	for _, a := range p.actions {
		if !seen[a] && a.required {
			required = append(required, actionName(a))
		}
	}
	if len(required) > 0 {
		return nil, &argError{nil, "the following arguments are required: " + strings.Join(required, ", ")}
	}
	return extras, nil
}

func removeFirst(items []string, value string) []string {
	for i, item := range items {
		if item == value {
			return append(items[:i:i], items[i+1:]...)
		}
	}
	return items
}

// values is _get_values: the strings converted by the action's type and checked against its choices.
func (p *argParser) values(a *action, strs []string) (any, error) {
	switch {
	case len(strs) == 0 && a.nargs == nargsOptional:
		return a.def, nil
	case len(strs) == 0 && a.nargs == nargsAny && len(a.flags) == 0:
		if a.def != nil {
			return a.def, nil
		}
		return []string{}, nil
	case len(strs) == 1 && (a.nargs == nargsOne || a.nargs == nargsOptional):
		value, err := convert(a, strs[0])
		if err != nil {
			return nil, err
		}
		return value, checkChoice(p, a, strs[0])
	case a.nargs == nargsParser:
		return strs, checkChoice(p, a, strs[0])
	case a.nargs == nargsNone:
		return nil, nil
	}
	for _, s := range strs {
		if err := checkChoice(p, a, s); err != nil {
			return nil, err
		}
	}
	return append([]string{}, strs...), nil
}

func convert(a *action, s string) (any, error) {
	switch a.typ {
	case "int":
		n, ok := pyjson.ParseInt(s)
		if !ok {
			return nil, &argError{a, "invalid int value: " + pyjson.PyRepr(s)}
		}
		return n, nil
	case "path":
		return pyjson.Path(s), nil
	}
	return s, nil
}

func checkChoice(p *argParser, a *action, value string) error {
	choices := a.choices
	if a.kind == "parsers" {
		choices = p.subOrder
	}
	if choices == nil {
		return nil
	}
	for _, choice := range choices {
		if choice == value {
			return nil
		}
	}
	quoted := make([]string, len(choices))
	for i, choice := range choices {
		quoted[i] = pyjson.PyRepr(choice)
	}
	msg := "invalid choice: " + pyjson.PyRepr(value)
	if close := closeMatches(value, choices); close != "" {
		msg += ", maybe you meant " + pyjson.PyRepr(close) + "?"
	}
	return &argError{a, msg + " (choose from " + strings.Join(quoted, ", ") + ")"}
}
