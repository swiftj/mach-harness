package build

// build.py's "gates and runs": the ticket's labels, the audit gate, the project's commands and their output.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/auditstate"
	"mach/station/internal/pyjson"
)

var (
	frontMatterRe = regexp.MustCompile(`\A---\n((?s:.*?))\n---`)
	labelsLineRe  = regexp.MustCompile(`(?m)^labels:` + S + `*(.*)$`)
	labelItemRe   = regexp.MustCompile(`"([^"]*)"|([^` + pyjson.SpaceClass + `,\[\]"]+)`)
)

// TicketLabels is ticket_labels(cell): the inbox record's labels, then those of the local ticket file's front matter.
// Each is as the record holds it (not always a string).
func TicketLabels(cell *Cell) ([]any, error) {
	inbox := LoadJSON(pyjson.Join(cell.Project, ".factory", "inbox", cell.TicketID+".json"), pyjson.NewMap())
	labels := pyList(OrEmpty(inbox).Get("labels"))
	local := pyjson.Join(cell.Project, ".factory", "tickets", cell.TicketID+".md")
	if pyjson.IsFile(local) {
		text, err := pyjson.ReadText(local)
		if err != nil {
			return nil, err
		}
		if front := frontMatterRe.FindStringSubmatch(text); front != nil {
			if line := labelsLineRe.FindStringSubmatch(front[1]); line != nil {
				for _, m := range labelItemRe.FindAllStringSubmatch(line[1], -1) {
					if m[1] != "" {
						labels = append(labels, m[1])
					} else {
						labels = append(labels, m[2])
					}
				}
			}
		}
	}
	return labels, nil
}

// pyList is list(v or []): a list's items, a string's characters, a dict's keys; anything else truthy is the TypeError
// Python raises.
func pyList(v any) []any {
	out := []any{}
	switch x := v.(type) {
	case nil:
	case []any:
		out = append(out, x...)
	case string:
		for _, r := range x {
			out = append(out, string(r))
		}
	case *pyjson.Map:
		for _, k := range x.Keys() {
			out = append(out, k)
		}
	default:
		if pyjson.Truthy(v) {
			Raise(&ValueError{Msg: "TypeError: " + pyjson.PyRepr(v) + " is not iterable"})
		}
	}
	return out
}

func containsValue(list []any, value any) bool {
	for _, item := range list {
		if pyjson.Equal(item, value) {
			return true
		}
	}
	return false
}

// AuditGate is audit_gate(cell): the audit station's judgement through the shared rule; Bronze blocks everything but
// repository hardening.
func AuditGate(cell *Cell) (*pyjson.Map, error) {
	judged := auditstate.State(cell.Project, cell.Config, nil)
	state := judged.Get("state")
	if pyjson.Equal(state, "off") {
		return pyjson.M("tier", nil, "human_review_required", false, "note", "The audit gate is switched off in .factory/config.json."), nil
	}
	labels, err := TicketLabels(cell)
	if err != nil {
		return nil, err
	}
	hardening := containsValue(labels, HardeningLabel)
	if pyjson.Equal(state, "missing") {
		return nil, Refuse("There is no audit report. Run the audit skill in the project's own folder first; building is gated on it.", "audit-missing")
	}
	if pyjson.Equal(state, "stale") {
		return nil, Refuse(pyjson.PyStr(judged.Get("reason"))+" Run the audit skill in the project's own folder, then start the build.", "audit-stale")
	}
	tier := judged.Get("tier")
	if !pyjson.Equal(tier, "Gold") && !pyjson.Equal(tier, "Silver") {
		if !hardening {
			var blockers []string
			for _, item := range pyList(judged.Get("blockers")) {
				blockers = append(blockers, pyjson.PyStr(item))
			}
			return nil, Refuse("The repository's readiness tier is Bronze, so autonomous building is blocked: "+strings.Join(blockers, " ")+
				" Only tickets labelled '"+HardeningLabel+"' may be built until it is hardened.", "audit-bronze")
		}
		return pyjson.M("tier", tier, "human_review_required", true, "note", "Bronze repository: allowed because this is a hardening ticket. A person must review it."), nil
	}
	silver := pyjson.Equal(tier, "Silver")
	note := "Gold."
	if silver {
		note = "Silver: a person must review before merge."
	}
	return pyjson.M("tier", tier, "human_review_required", silver, "note", note), nil
}

// MarkAuditDue is mark_audit_due(cell, code): the tests failed in the cell before any change, so the audit is due again.
func MarkAuditDue(cell *Cell, code string) {
	if v := cell.Section("build").Get("require_audit"); v != false {
		auditstate.MarkDue(cell.Project, code, cell.TicketID, "A build's tests failed on its branch before any change.")
	}
}

// FindCommand is find_command(cell, kind, given): the command given, else build.commands / audit.commands in the
// settings, else the audit report's (not a builtin: one). "" is None, for given and for the answer.
func FindCommand(cell *Cell, kind, given string) string {
	if given != "" {
		return given
	}
	for _, section := range []string{"build", "audit"} {
		if commands := pyjson.Dict(cell.Section(section).Get("commands")); commands != nil {
			if command, ok := commands.Get(kind).(string); ok && pyjson.Strip(command) != "" {
				return command
			}
		}
	}
	report := LoadJSON(pyjson.Join(cell.Project, ".factory", "audit-report.json"), pyjson.NewMap())
	command := OrEmpty(OrEmpty(OrEmpty(report).Get("commands")).Get(kind)).Get("command")
	if s, ok := command.(string); ok && !strings.HasPrefix(s, "builtin:") {
		return s
	}
	return ""
}

// What a failing command's output shows the builder (OutputExcerpt).
const (
	ExcerptLimit     = 4000
	ExcerptHeadLines = 12
	ExcerptTailLines = 40
	ExcerptLineChars = 400
)

// i is Python's IGNORECASE "i": re matches i, I, the dotless ı and the dotted İ alike, where Go's (?i) folds only i and I.
const ciI = `[iIıİ]`

var (
	excerptMarkRe = regexp.MustCompile(`(?i)error|warn|fa` + ciI + `l|not perm` + ciI + `tted|traceback|except` + ciI + `on|pan` + ciI + `c|fatal|^` + S + `*E` + S + `{2,}`)
	// Known environment noise, dropped from the excerpt (never from the full output).
	excerptNoiseRe = regexp.MustCompile(`(?i)couldn't create cache f` + ciI + `le .*xcrun_db|xcrun_db-[^` + pyjson.SpaceClass + `]*.*Operat` + ciI + `on not perm` + ciI + `tted`)
)

// OutputExcerpt is output_excerpt(output, limit): the first lines, the last lines, and between them every line that names
// an error, each with a line either side, with markers for what was left out; at most limit characters.
func OutputExcerpt(output string, limit int) string {
	text := pyjson.Strip(output)
	all := pyjson.Splitlines(text)
	noise := 0
	for _, line := range all {
		if excerptNoiseRe.MatchString(pyjson.RStrip(line)) {
			noise++
		}
	}
	if noise == 0 && pyjson.Len(text) <= limit {
		return text
	}
	var lines []string
	for _, line := range all {
		line = pyjson.RStrip(line)
		if excerptNoiseRe.MatchString(line) {
			continue
		}
		if pyjson.Len(line) > ExcerptLineChars {
			line = pyjson.Slice(line, 0, ExcerptLineChars) + " ..."
		}
		lines = append(lines, line)
	}
	total := len(lines)
	note := ""
	if noise > 0 {
		note = "[" + strconv.Itoa(noise) + " line(s) of known environment noise left out]"
	}
	var marked []int
	for index, line := range lines {
		if excerptMarkRe.MatchString(line) {
			marked = append(marked, index)
		}
	}
	render := func(head, tail int, windows []int) string {
		keep := map[int]bool{}
		for index := 0; index < min(head, total); index++ {
			keep[index] = true
		}
		for index := max(0, total-tail); index < total; index++ {
			keep[index] = true
		}
		for _, index := range windows {
			for _, near := range []int{index - 1, index, index + 1} {
				if near >= 0 && near < total {
					keep[near] = true
				}
			}
		}
		order := make([]int, 0, len(keep))
		for index := range keep {
			order = append(order, index)
		}
		sort.Ints(order)
		var out []string
		if note != "" {
			out = append(out, note)
		}
		previous := -1
		for _, index := range order {
			if index > previous+1 {
				out = append(out, "[... "+strconv.Itoa(index-previous-1)+" line(s) left out ...]")
			}
			out = append(out, lines[index])
			previous = index
		}
		if previous < total-1 {
			out = append(out, "[... "+strconv.Itoa(total-previous-1)+" line(s) left out ...]")
		}
		return strings.Join(out, "\n")
	}
	head, tail, windows := ExcerptHeadLines, ExcerptTailLines, append([]int{}, marked...)
	shown := render(head, tail, windows)
	for pyjson.Len(shown) > limit && len(windows) > 0 { // the earliest errors are kept longest: the last ones are near the tail
		windows = windows[:len(windows)-1]
		shown = render(head, tail, windows)
	}
	for pyjson.Len(shown) > limit && (tail > 10 || head > 3) {
		tail, head = max(10, tail-10), max(3, head-3)
		shown = render(head, tail, windows)
	}
	if pyjson.Len(shown) > limit { // still too long: keep its start and its end
		marker := "\n[... part left out ...]\n"
		keep := max(limit-pyjson.Len(marker), 0)
		n := pyjson.Len(shown)
		shown = pyjson.Slice(shown, 0, floorDiv(keep, 3)) + marker + pyjson.Slice(shown, n-(keep-floorDiv(keep, 3)), pyjson.End)
	}
	return shown
}

// floorDiv is Python's a // b.
func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// RunTests is run_tests(cell, light): the whole suite, once, with the setup command first when it is due and this build's
// time limit; the run is counted in whole_suite. light (0.50.0, checkpoint_light; nil is None) is a checkpoint's plan for
// the heavy tier: its `command`, when it has one, is run instead of the test command. A run of the test command itself may
// carry the runner's report flags (report_flags); the result names the test command, and what the run printed is what it
// would have printed without them.
func RunTests(cell *Cell, light *pyjson.Map) (*pyjson.Map, error) {
	command, _ := cell.State.Get("test_cmd").(string)
	if !pyjson.Truthy(cell.State.Get("test_cmd")) {
		if pyjson.Truthy(cell.State.Get("tasks")) {
			return nil, Refuse("No test command is known for this build, so no step that runs the tests can be judged yet. Give it one, and the "+
				"build carries on from where it is, with nothing done undone: "+SetCommandsHint(cell.TicketID), "no-test-command")
		}
		return nil, Refuse(`No test command is known. Pass one to the start: build.py start `+cell.TicketID+` --test-cmd "<command>", or set `+
			"build.commands.test in .factory/config.json.", "no-test-command")
	}
	if command == "" { // a truthy test_cmd that is not a string: shlex.split fails on it as Python's does
		command = pyjson.PyStr(cell.State.Get("test_cmd"))
	}
	if _, err := EnsureSetup(cell, true, false, false); err != nil {
		return nil, err
	}
	timeout := SuiteLimit(cell)
	lighter := ""
	if light != nil {
		lighter, _ = light.Get("command").(string)
	}
	ran, report := lighter, (*pyjson.Map)(nil)
	if lighter == "" {
		ran, report = ReportFlags(cell, command)
	}
	started := WallClock()
	result, err := RunCommand(cell, ran, timeout, "")
	if err != nil {
		return nil, err
	}
	if lighter != "" {
		result.Set("command", lighter)
	} else {
		result.Set("command", command)
	}
	result.Set("limit_seconds", timeout)
	RecordWholeRun(cell, result)
	NoteSuiteRun(cell, result, report, started, light)
	return result, nil
}
