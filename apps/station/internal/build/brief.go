package build

// The ADRs a ticket is held to, and the build brief (0.38.0): build-brief.md, one short file per ticket that every builder
// of the ticket reads once instead of every ADR, the whole plan and every contract. It never decides anything.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"mach/station/internal/adr"
	"mach/station/internal/pyjson"
)

// ScanEnabled is scan_enabled(config): security.scan.enabled; anything but an explicit false is on.
func ScanEnabled(config *pyjson.Map) bool {
	section := pyjson.Dict(config.Get("security"))
	settings := pyjson.Dict(section.Get("scan"))
	return settings.Get("enabled") != false
}

// AdrFolder is adr_folder(cell): the ADR folder relative to the repository root.
func AdrFolder(cell *Cell) string {
	folder, _ := adr.FolderOf(cell.Config)
	return folder
}

// AdrsInForce is adrs_in_force(cell): the accepted ADRs the plan was made under that apply to it (each with the copy of
// its text kept in the cell), the exceptions a person recorded, and this ticket's own proposals. The error is the
// TypeError adr.exceptions raises for a record that is not a list (build.py catches it nowhere).
func AdrsInForce(cell *Cell) (*pyjson.Map, error) {
	record := adr.PlannedRecord(cell.Info)
	applied := pyList(record.Get("applied"))
	apply := []any{}
	for _, raw := range pyList(record.Get("planned_under")) {
		item := pyjson.Dict(raw)
		if item == nil || !(containsValue(applied, item.Get("id")) || pyjson.Equal(item.Get("origin"), "ticket")) {
			continue
		}
		var read any
		if pyjson.Truthy(item.Get("copy")) {
			read = pyjson.Join(cell.Root, pyjson.PyStr(item.Get("copy")))
		}
		apply = append(apply, pyjson.M("id", item.Get("id"), "title", item.Get("title"), "read", read, "file", item.Get("file"), "digest", item.Get("digest")))
	}
	excepted, err := adr.Exceptions(cell.Info)
	if err != nil {
		return nil, err
	}
	exceptions := []any{}
	for _, item := range excepted {
		exceptions = append(exceptions, pick(item, "adr", "by", "reason", "at"))
	}
	proposed := []any{}
	for _, raw := range pyList(record.Get("proposed")) {
		if item := pyjson.Dict(raw); item != nil {
			proposed = append(proposed, pick(item, "id", "file", "title"))
		}
	}
	return pyjson.M("apply", apply, "exceptions", exceptions, "proposed", proposed,
		"note", adr.DataNote+" No gate override covers an ADR, and no task changes an ADR file."), nil
}

// pick is {key: item.get(key) for key in keys}.
func pick(item *pyjson.Map, keys ...string) *pyjson.Map {
	out := pyjson.NewMap()
	for _, k := range keys {
		out.Set(k, item.Get(k))
	}
	return out
}

const (
	Brief              = "build-brief.md"
	BriefADRLines      = 12 // lines of one ADR's decision in the brief, fewer when the ticket has many ADRs
	BriefADRChars      = 1200
	BriefTaskLines     = 4 // lines of one ADR's decision in `next`'s adrs_for_task
	BriefTaskChars     = 500
	BriefSectionLines  = 20 // the plan's Engineering decisions
	BriefContractCount = 15 // BRIEF_CONTRACTS (brief_contracts is the function BriefContracts)
)

var BriefRules = []string{
	"Test first: a [test] task writes only the test, and `build.py red` must see it fail before any code is written.",
	"Do one task's worth: never write a later task's tests or code early.",
	"A committed test is frozen: if it fails, the code is wrong.",
	"Change only the files `build.py next` names for the task.",
	"The station makes every commit: never commit, stage, stash or switch branches yourself.",
	"One plain `build.py` command per call; never run the project's whole test command yourself: `build.py try` runs a task's tests alone.",
	"Every ADR in this brief binds exactly as its file says, and no override covers one. Never change a file in the ADR folder.",
	"Never commit a credential: read a real one at run time, and build a fake one in a test at run time.",
	"The spec is the truth: assert its exact messages. If it or the plan cannot be followed, stop and report a spec or plan defect.",
}

// BoundedLines is bounded_lines(text, lines, chars, rest): at most `lines` lines and `chars` characters, with `rest` said
// where it was cut.
func BoundedLines(text string, lines, chars int, rest string) string {
	clean := strings.Trim(adr.Bounded(text, 1000000), "\n")
	kept := strings.Split(clean, "\n")
	cut := len(kept) > lines || pyjson.Len(clean) > chars
	shown := pyjson.RStrip(pyjson.Slice(strings.Join(kept[:min(lines, len(kept))], "\n"), 0, chars))
	if cut {
		shown += "\n[cut here; " + rest + "]"
	}
	return shown
}

var backticksRe = regexp.MustCompile("`+")

// DataFence is data_fence(text): a fence no run of backticks in text can close.
func DataFence(text string) string {
	longest := 0
	for _, run := range backticksRe.FindAllString(text, -1) {
		longest = max(longest, len(run))
	}
	return strings.Repeat("`", max(3, longest+1))
}

// BriefADRRecords is brief_adr_records(cell): the ADRs the brief shows, each read from the copy kept in the ticket's folder,
// with its decision (and the points settled with the engineer), its applies-to and the copy's path. The error is a copy
// that is not UTF-8 (ValueError) or adrs_in_force's.
func BriefADRRecords(cell *Cell) ([]*pyjson.Map, error) {
	inForce, err := AdrsInForce(cell)
	if err != nil {
		return nil, err
	}
	found := []*pyjson.Map{}
	for _, raw := range pyjson.List(inForce.Get("apply")) {
		item := pyjson.Dict(raw)
		copyPath := ""
		if read := item.Get("read"); pyjson.Truthy(read) {
			copyPath = pyjson.Path(pyjson.PyStr(read))
		}
		text := ""
		if copyPath != "" {
			text, err = pyjson.ReadText(copyPath)
			if err != nil {
				if !IsOSError(err) {
					return nil, err
				}
				text = ""
			}
		}
		var record *pyjson.Map
		if text != "" {
			file := ""
			if pyjson.Truthy(item.Get("file")) {
				file = pyjson.PyStr(item.Get("file"))
			}
			record = adr.Parse(text, file)
		} else {
			record = pyjson.M("applies_to", []any{"all"})
		}
		var decision any
		if text != "" {
			var parts *adr.Parts
			if Catch(func() error {
				var err error
				parts, err = adr.DecisionParts(text)
				return err
			}) == nil && parts != nil {
				said := parts.Decision
				if len(parts.Settled) > 0 {
					points := make([]string, len(parts.Settled))
					for i, point := range parts.Settled {
						points[i] = "- " + point
					}
					said += "\n" + adr.SettledMark + "\n" + strings.Join(points, "\n")
				}
				decision = said
			}
		}
		var shownCopy any
		if copyPath != "" {
			if rel, ok := relativeTo(copyPath, cell.Root); ok {
				shownCopy = rel
			} else {
				shownCopy = copyPath
			}
		}
		title := item.Get("title")
		if !pyjson.Truthy(title) {
			title = record.Get("title")
		}
		if !pyjson.Truthy(title) {
			title = ""
		}
		appliesTo := record.Get("applies_to")
		if !pyjson.Truthy(appliesTo) {
			appliesTo = []any{"all"}
		}
		found = append(found, pyjson.M("id", item.Get("id"), "title", adr.Bounded(title, 200), "file", item.Get("file"), "copy", shownCopy,
			"applies_to", pyList(appliesTo), "binding", true, "decision", decision))
	}
	return found, nil
}

// relativeTo is str(Path(p).relative_to(base)), false where Python raises ValueError: the paths are compared part by part.
func relativeTo(p, base string) (string, bool) {
	pp, bp := pathPartsAny(p), pathPartsAny(base)
	if len(pp) < len(bp) {
		return "", false
	}
	for i := range bp {
		if pp[i] != bp[i] {
			return "", false
		}
	}
	if len(pp) == len(bp) {
		return ".", true
	}
	return strings.Join(pp[len(bp):], "/"), true
}

func pathPartsAny(p string) []string {
	p = pyjson.Path(p)
	var out []string
	if strings.HasPrefix(p, "/") {
		out = append(out, "/")
	}
	for _, part := range strings.Split(p, "/") {
		if part != "" && part != "." {
			out = append(out, part)
		}
	}
	return out
}

// RelativeTo is Path(p).relative_to(base) for the other authors: false where Python raises ValueError.
func RelativeTo(p, base string) (string, bool) { return relativeTo(p, base) }

var commentRe = regexp.MustCompile(`(?s)<!--.*?-->`)

// PlanSection is plan_section(text, heading): the text under `## <heading>` (case ignored) up to the next `## ` heading,
// without HTML comments, stripped. The Python pattern,
// rf"^##\s+{re.escape(heading)}\s*$(.*?)(?=^##\s|\Z)" with MULTILINE, DOTALL and IGNORECASE, has a look-ahead Go cannot
// write, so the search is done by hand: the first `^##\s+<heading>` whose following whitespace reaches the end of a line
// (the greedy \s* backs off to the last line end in it), then the body up to the first line that starts with "##" and a
// whitespace character, or the end.
func PlanSection(text, heading string) string {
	head := regexp.MustCompile(`(?mi)^##` + S + `+` + caseless(heading))
	for _, at := range head.FindAllStringIndex(text, -1) {
		end := at[1]
		ws := end
		for ws < len(text) {
			r, w := utf8.DecodeRuneInString(text[ws:])
			if !pyjson.IsSpace(r) {
				break
			}
			ws += w
		}
		// the longest \s* after which `$` holds: the end of the text, or just before a "\n" ("\n" is never inside a character)
		start := -1
		for p := ws; p >= end; p-- {
			if p == len(text) || text[p] == '\n' {
				start = p
				break
			}
		}
		if start < 0 {
			continue
		}
		stop := len(text)
		for p := start; p <= len(text); p++ {
			if p == len(text) {
				stop = p
				break
			}
			if (p == 0 || text[p-1] == '\n') && strings.HasPrefix(text[p:], "##") && p+2 < len(text) {
				if r, _ := utf8.DecodeRuneInString(text[p+2:]); pyjson.IsSpace(r) {
					stop = p
					break
				}
			}
		}
		return pyjson.Strip(commentRe.ReplaceAllString(text[start:stop], ""))
	}
	return ""
}

// caseless is re.escape(heading) under IGNORECASE: Go's (?i) folds as Python does, except that Python also takes the
// dotless ı and the dotted İ for an i.
func caseless(heading string) string {
	var b strings.Builder
	for _, r := range heading {
		if r == 'i' || r == 'I' {
			b.WriteString(`[iIıİ]`)
		} else {
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	return b.String()
}

// BriefContracts is brief_contracts(cell, plan): each contract the plan lists, with its one line from '## Contracts'.
func BriefContracts(cell *Cell, plan string) [][2]string {
	lines := pyjson.Splitlines(PlanSection(plan, "Contracts"))
	out := [][2]string{}
	names := contractNames(cell)
	for _, name := range names[:min(len(names), BriefContractCount)] {
		said := ""
		for _, line := range lines {
			if strings.Contains(line, "`"+name+"`") {
				said = line
				break
			}
		}
		if said != "" {
			said = pyjson.Strip(strings.TrimLeft(strings.SplitN(said, "`"+name+"`", 2)[1], " :"))
		}
		said = pyjson.Slice(strings.Join(pyjson.Split(said), " "), 0, 200)
		if said == "" {
			said = "(the plan gives no line for it)"
		}
		out = append(out, [2]string{name, said})
	}
	return out
}

func contractNames(cell *Cell) []string {
	var names []string
	for _, item := range pyList(cell.Info.Get("contracts")) {
		if s, ok := item.(string); ok {
			names = append(names, s)
		}
	}
	return names
}

// ExceptionWords is exception_words(ident, excepted): a person's exception to one ADR, with their reason as data.
func ExceptionWords(ident string, excepted *pyjson.Map) string {
	reason := strings.Join(pyjson.Split(adr.Bounded(excepted.Get("reason"), 300)), " ")
	by := strings.Join(pyjson.Split(adr.Bounded(excepted.Get("by"), 80)), " ")
	return "Exception to " + ident + " for this ticket, recorded by " + by + ". Their reason: \"" + reason + "\" " +
		"It allows a departure only as far as that reason says."
}

// RenderBrief is render_brief(cell): the brief's text, and the IDs of the ADRs it shows. The error is what Python raises
// and ensure_brief may catch (a refusal, an OSError, a ValueError) or not (adr's TypeError).
func RenderBrief(cell *Cell) (string, []string, error) {
	plan := ""
	if path := pyjson.Join(cell.Root, "plan.md"); pyjson.IsFile(path) {
		var err error
		if plan, err = pyjson.ReadText(path); err != nil {
			return "", nil, err
		}
	}
	spec := OrEmpty(LoadJSON(pyjson.Join(cell.Root, "spec.json"), pyjson.NewMap()))
	records, err := BriefADRRecords(cell)
	if err != nil {
		return "", nil, err
	}
	excepted, err := adr.Exceptions(cell.Info)
	if err != nil {
		return "", nil, err
	}
	// {item.get("adr"): item for item in exceptions}: a later one replaces an earlier one with the same key, in its place.
	var exceptionKeys []any
	exceptionItems := []*pyjson.Map{}
	for _, item := range excepted {
		placed := false
		for i, k := range exceptionKeys {
			if pyjson.Equal(k, item.Get("adr")) {
				exceptionItems[i], placed = item, true
				break
			}
		}
		if !placed {
			exceptionKeys = append(exceptionKeys, item.Get("adr"))
			exceptionItems = append(exceptionItems, item)
		}
	}
	per := max(3, min(BriefADRLines, floorDiv(72, max(1, len(records)))))
	titleValue := spec.Get("title")
	if !pyjson.Truthy(titleValue) {
		titleValue = cell.Info.Get("slice_id")
	}
	title := ""
	if pyjson.Truthy(titleValue) {
		title = pyjson.PyStr(titleValue)
	}
	title = pyjson.Slice(strings.Join(pyjson.Split(title), " "), 0, 120)
	first := "# Build brief: " + cell.TicketID
	if title != "" {
		first += " (" + title + ")"
	}
	out := []string{first, "",
		"MACH's build station wrote this from the ticket's own files, as a reading aid. It is not the authority: plan.md, spec.json, " +
			"the contracts and the ADR copies in adrs/ are, and every gate holds as before. Every ADR below binds exactly as its file says. " +
			"Read it once at the start; read a full ADR, a contract or a plan section only when the task in hand needs it.", ""}
	out = append(out, "## Architecture decisions in force", "")
	if len(records) == 0 {
		out = append(out, "None: the plan was made under no ADR that applies to it.", "")
	} else {
		out = append(out, adr.DataNote+" Each decision below is fenced as data.", "")
	}
	for _, record := range records {
		where := record.Get("copy")
		if !pyjson.Truthy(where) {
			where = record.Get("file")
		}
		var applies []string
		for _, item := range pyjson.List(record.Get("applies_to")) {
			applies = append(applies, pyjson.PyStr(item))
		}
		out = append(out, "### "+pyjson.PyStr(record.Get("id"))+": "+pyjson.PyStr(record.Get("title")))
		out = append(out, "Applies to: "+strings.Join(applies, ", ")+". Full text: "+pyjson.PyStr(where)+".")
		if decision := record.Get("decision"); pyjson.Truthy(decision) {
			shown := BoundedLines(decision.(string), per, BriefADRChars, "read "+pyjson.PyStr(where)+" for the rest")
			fence := DataFence(shown)
			out = append(out, fence+"text", shown, fence)
		} else {
			out = append(out, "Its decision could not be read as a '## Decision Outcome' section: read "+pyjson.PyStr(where)+".")
		}
		for i, k := range exceptionKeys {
			if pyjson.Equal(k, record.Get("id")) {
				if pyjson.Truthy(exceptionItems[i]) {
					out = append(out, ExceptionWords(pyjson.PyStr(record.Get("id")), exceptionItems[i]))
				}
				exceptionKeys = append(exceptionKeys[:i:i], exceptionKeys[i+1:]...)
				exceptionItems = append(exceptionItems[:i:i], exceptionItems[i+1:]...)
				break
			}
		}
		out = append(out, "")
	}
	for i, k := range exceptionKeys {
		out = append(out, ExceptionWords(pyjson.PyStr(k), exceptionItems[i]), "")
	}
	decisions := PlanSection(plan, "Engineering decisions")
	said := "None recorded in plan.md."
	if decisions != "" {
		said = BoundedLines(decisions, BriefSectionLines, 3000, "read plan.md for the rest")
	}
	out = append(out, "## The plan's engineering decisions", "", said, "")
	contracts := BriefContracts(cell, plan)
	out = append(out, "## Contracts", "")
	if len(contracts) == 0 {
		out = append(out, "None: the plan lists no contract.")
	}
	for _, pair := range contracts {
		out = append(out, "- `"+pair[0]+"`: "+pair[1])
	}
	if more := len(contractNames(cell)) - len(contracts); more > 0 {
		out = append(out, "- and "+strconv.Itoa(more)+" more: see the plan's Contracts section.")
	}
	out = append(out, "")
	testCmd, lintCmd, formatCmd := cell.State.Get("test_cmd"), cell.State.Get("lint_cmd"), cell.State.Get("format_cmd")
	out = append(out, "## Commands", "")
	if pyjson.Truthy(testCmd) {
		out = append(out, "- Tests: `"+pyjson.PyStr(testCmd)+"` (the station runs it; never run it yourself).")
	} else {
		out = append(out, "- Tests: no test command is recorded yet.")
	}
	out = append(out, "- One task's tests alone: `build.py try "+cell.TicketID+" <task>` (in a lane, add `--lane <L>`); it records nothing.")
	if pyjson.Truthy(lintCmd) {
		out = append(out, "- Lint: `"+pyjson.PyStr(lintCmd)+"`.")
	} else {
		out = append(out, "- Lint: none recorded.")
	}
	if pyjson.Truthy(formatCmd) {
		out = append(out, "- Format: `"+pyjson.PyStr(formatCmd)+"` (`build.py format "+cell.TicketID+" <task>`).")
	}
	out = append(out, "- Each task: `build.py next "+cell.TicketID+"` names it, its files and its spec text; complete it with the step it names.", "")
	out = append(out, "## Rules a builder most often needs", "")
	for _, rule := range BriefRules {
		out = append(out, "- "+rule)
	}
	ids := make([]string, len(records))
	for i, record := range records {
		ids[i] = pyjson.PyStr(record.Get("id"))
	}
	return pyjson.RStrip(strings.Join(out, "\n")) + "\n", ids, nil
}

// EnsureBrief is ensure_brief(cell, previous): write build-brief.md when what it says has changed (or it is missing), and
// set build.json's `brief` record in cell.State (the caller saves). nil (None) when the brief cannot be made or written:
// it is a reading aid and never stops a build. An error build.py does not catch there is raised (Raise).
func EnsureBrief(cell *Cell, previous *pyjson.Map) *pyjson.Map {
	text, ids, err := RenderBrief(cell)
	if err != nil {
		if _, refused := AsBuildError(err); refused || IsOSError(err) || IsValueError(err) {
			return nil
		}
		Raise(err)
	}
	sum := sha256.Sum256([]byte(text))
	digest := hex.EncodeToString(sum[:])
	path := pyjson.Join(cell.Root, Brief)
	earlier := previous
	if earlier == nil {
		earlier = pyjson.Dict(cell.State.Get("brief"))
	}
	var onDisk any
	if pyjson.IsFile(path) {
		if data, err := os.ReadFile(path); err == nil {
			sum := sha256.Sum256(data)
			onDisk = hex.EncodeToString(sum[:])
		}
	}
	if pyjson.Truthy(earlier) && pyjson.Equal(earlier.Get("sha256"), digest) && pyjson.Equal(onDisk, digest) {
		cell.State.Set("brief", earlier)
		return earlier
	}
	if WriteText(path, text) != nil {
		return nil
	}
	record := pyjson.M("path", Brief, "sha256", digest, "at", NowISO(), "adrs", ids)
	cell.State.Set("brief", record)
	return record
}

// RefreshBrief is refresh_brief(cell): at `next` in the cell, write the brief again if what it says changed since, and
// save build.json (under the lanes' lock when the build has lanes).
func RefreshBrief(cell *Cell) (*pyjson.Map, error) {
	before := cell.State.Get("brief")
	if LaneRecord(cell) != nil {
		var record *pyjson.Map
		err := LanesLock(cell, func() error {
			record = EnsureBrief(cell, nil)
			if record != nil && !pyjson.Equal(record, before) {
				return SaveShared(cell)
			}
			return nil
		})
		return record, err
	}
	record := EnsureBrief(cell, nil)
	if record != nil && !pyjson.Equal(record, before) {
		if err := cell.Save(); err != nil {
			return record, err
		}
	}
	return record, nil
}

// BriefPath is brief_path(cell): the brief's path when it exists, else "" (None).
func BriefPath(cell *Cell) string {
	path := pyjson.Join(cell.Root, Brief)
	if pyjson.IsFile(path) {
		return path
	}
	return ""
}

// AdrsForTask is adrs_for_task(cell, task): the brief's ADRs this task falls under, by adr.select (path globs over the
// task's files, topics, app type, or all; a task that names no file may change any, so every ADR applies), each with its
// decision bounded to a few lines.
func AdrsForTask(cell *Cell, task *pyjson.Map) []*pyjson.Map {
	records, err := BriefADRRecords(cell)
	if err != nil {
		if _, refused := AsBuildError(err); refused || IsOSError(err) || IsValueError(err) {
			return []*pyjson.Map{}
		}
		Raise(err)
	}
	var files []string
	for _, item := range pyList(task.Get("files")) {
		files = append(files, pyjson.PyStr(item))
	}
	if len(files) > 0 {
		topics, err := adr.CellTopics(cell.Root)
		if err != nil {
			Raise(err)
		}
		appType, _ := cell.Info.Get("app_type").(string)
		chosen := []any{}
		for _, item := range adr.Select(records, adr.SelectOpts{Files: files, AppType: appType, Topics: topics, BindingOnly: false}) {
			chosen = append(chosen, item.Get("id"))
		}
		kept := []*pyjson.Map{}
		for _, record := range records {
			if containsValue(chosen, record.Get("id")) {
				kept = append(kept, record)
			}
		}
		records = kept
	}
	out := []*pyjson.Map{}
	for _, record := range records {
		where := record.Get("copy")
		if !pyjson.Truthy(where) {
			where = record.Get("file")
		}
		var decision string
		if d := record.Get("decision"); pyjson.Truthy(d) {
			decision = BoundedLines(d.(string), BriefTaskLines, BriefTaskChars, "read "+pyjson.PyStr(where)+" for the rest")
		} else {
			decision = "Read " + pyjson.PyStr(where) + "."
		}
		out = append(out, pyjson.M("id", record.Get("id"), "title", record.Get("title"), "decision", decision))
	}
	return out
}
