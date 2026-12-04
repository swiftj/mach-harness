package executor

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/factory/supervise/models"
	"mach/internal/store"
)

// WorkflowTicket is the belt workflow's own summary of where one ticket stopped; never free text.
type WorkflowTicket struct {
	Ticket     string `json:"ticket,omitzero"`
	Outcome    string `json:"outcome,omitzero"`
	Stage      string `json:"stage,omitzero"`
	WaitingFor string `json:"waiting_for,omitzero"`
}

// WorkflowResult is what the belt workflow returned.
type WorkflowResult struct {
	Tickets []WorkflowTicket `json:"tickets"`
	Error   *string          `json:"error"`
}

// ModelRefused is why a run ended because a model was refused or not available: Model is the one model the error
// names, "" when it names none. The error's words are never kept.
type ModelRefused struct {
	Code  string `json:"code"`
	Why   string `json:"why"`
	Model string `json:"model"`
}

// Reason is a code and its sentence.
type Reason struct {
	Code string `json:"code"`
	Why  string `json:"why"`
}

// Outcome is what is known about an execution from the files it left: started or not, ended or not, and Claude's own
// report.
type Outcome struct {
	ExecutionID  string          `json:"execution_id"`
	Started      bool            `json:"started"`
	Ended        bool            `json:"ended"`
	WrapperPid   *int            `json:"wrapper_pid"`
	StartedAt    *string         `json:"started_at"`
	How          string          `json:"how"`
	ExitCode     *int            `json:"exit_code"`
	EndedAt      string          `json:"ended_at"`
	SessionID    string          `json:"session_id"`
	IsError      *bool           `json:"is_error"`
	Subtype      string          `json:"subtype"`
	CostUSD      *float64        `json:"cost_usd"`
	RefusedTools []string        `json:"refused_tools"`
	Workflow     *WorkflowResult `json:"workflow"`
	ModelRefused *ModelRefused   `json:"model_refused"`
	NotTheWork   string          `json:"not_the_work"` // pickup's code: the ending was not about the ticket's work
	Initialized  bool            `json:"initialized"`  // Claude Code started and said how: the execution really started
	CannotStart  *Reason         `json:"cannot_start"`
	Seconds      *int            `json:"seconds"`
}

// streamEvent is the part of one stream-json event read here.
type streamEvent struct {
	Type              string           `json:"type"`
	Subtype           string           `json:"subtype"`
	SessionID         string           `json:"session_id"`
	ToolName          string           `json:"tool_name"`
	ToolInput         jsontext.Value   `json:"tool_input"`
	IsError           bool             `json:"is_error"`
	TotalCostUSD      *float64         `json:"total_cost_usd"`
	Result            jsontext.Value   `json:"result"`
	Error             jsontext.Value   `json:"error"`
	Message           jsontext.Value   `json:"message"`
	PermissionDenials []jsontext.Value `json:"permission_denials"`
}

var (
	envPrefixRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	subcommandRE = regexp.MustCompile(`^[a-z][a-z-]{1,20}$`)
	toolCleanRE  = regexp.MustCompile(`[^A-Za-z0-9_:.-]`)
	apiErrorRE   = regexp.MustCompile(`API Error|not_found_error|rate_limit_error|overloaded_error`)
	withSub      = map[string]bool{"git": true, "gh": true, "npm": true, "pnpm": true, "yarn": true, "make": true, "cargo": true, "go": true, "docker": true, "pip": true, "uv": true}
)

// ToolSummary is enough of a refused request for a person to recognise it, and no more: the program a shell command
// would have run, and its subcommand if it has one. Never arguments, paths, variables or file contents.
func ToolSummary(name string, input jsontext.Value) string {
	if name == "Bash" {
		var in struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(input, &in) == nil {
			words := strings.Fields(in.Command)
			for len(words) > 0 && envPrefixRE.MatchString(words[0]) {
				words = words[1:] // VAR=value prefixes can carry anything
			}
			if len(words) == 0 {
				return "Bash"
			}
			program := cutTo(path.Base(words[0]), 30)
			sub := ""
			if len(words) > 1 && subcommandRE.MatchString(words[1]) && withSub[program] {
				sub = words[1]
			}
			return strings.TrimSpace("Bash: " + program + " " + sub)
		}
	}
	return cutTo(toolCleanRE.ReplaceAllString(name, ""), 60)
}

func cutTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func asString(v jsontext.Value) (string, bool) {
	var s string
	return s, len(v) > 0 && json.Unmarshal(v, &s) == nil
}

// apiErrors is the words of an API error in one stream event: an assistant message Claude Code wrote for a failed
// request, its error field, or a failed result. Nothing else in the stream is read for this.
func apiErrors(e streamEvent) []string {
	var found []string
	if s, ok := asString(e.Error); ok {
		found = append(found, cutTo(s, 500))
	}
	if e.Type == "result" && e.IsError {
		if s, ok := asString(e.Result); ok {
			found = append(found, cutTo(s, 2000))
		}
	}
	if e.Type == "assistant" {
		var msg struct {
			Content []struct {
				Text *string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(e.Message, &msg) == nil {
			for _, item := range msg.Content {
				if item.Text != nil && apiErrorRE.MatchString(*item.Text) {
					found = append(found, cutTo(*item.Text, 2000))
				}
			}
		}
	}
	return found
}

func stderrTail(home string) string {
	data, err := os.ReadFile(filepath.Join(home, "stderr.log"))
	if err != nil {
		return ""
	}
	text := strings.ToValidUTF8(string(data), "�")
	if len(text) > 4000 {
		text = text[len(text)-4000:]
	}
	return text
}

// ReadOutcome reads what an execution left. notTheWork is pickup's classifier (0.38.1 pickup.classify): the code for
// an error's words when they say the ending was not about the work, "" otherwise; nil reads none.
func ReadOutcome(project, id string, notTheWork func(string) string) Outcome {
	o := Outcome{ExecutionID: id, RefusedTools: []string{}}
	home, err := Folder(project, id)
	if err != nil {
		return o
	}
	var started Started
	if store.Read(filepath.Join(home, "started.json"), &started) == nil {
		o.Started = true
		pid, at := started.WrapperPid, started.StartedAt
		o.WrapperPid, o.StartedAt = &pid, &at
	}
	var result Result
	if store.Read(filepath.Join(home, "result.json"), &result) == nil {
		o.Ended, o.How, o.ExitCode, o.EndedAt, o.Seconds = true, result.Ended, result.ExitCode, result.EndedAt, result.Seconds
		if result.Ended == CouldNotStart {
			why := result.Error
			if why == "" {
				why = "no reason given"
			}
			o.CannotStart = &Reason{Code: "claude-not-started", Why: "Claude Code could not be started for the Factory's executions here: " + cutTo(why, 300) + "."}
		}
	}
	// The wrapper was not asked to stop, but Claude Code ended on a signal: something killed it. 0.38.1's wrapper wrote
	// -N; this one writes 128+N, as a shell does.
	if o.How == Exited && o.ExitCode != nil && (*o.ExitCode < 0 || *o.ExitCode > 128 && *o.ExitCode < 160) {
		o.How = Killed
	}
	var errs []string
	refused := map[string]bool{}
	var last *streamEvent
	if f, err := os.Open(filepath.Join(home, "stream.jsonl")); err == nil {
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
		for scan.Scan() {
			var e streamEvent
			if json.Unmarshal(scan.Bytes(), &e) != nil {
				continue
			}
			if o.SessionID == "" {
				o.SessionID = e.SessionID
			}
			if e.Type == "system" && e.Subtype == "init" {
				o.Initialized = true
			}
			if e.Type == "system" && e.Subtype == "permission_denied" {
				refused[ToolSummary(e.ToolName, e.ToolInput)] = true
			}
			if e.Type == "result" {
				event := e
				last = &event
				for _, d := range e.PermissionDenials {
					var item struct {
						ToolName  string         `json:"tool_name"`
						ToolInput jsontext.Value `json:"tool_input"`
					}
					if json.Unmarshal(d, &item) == nil {
						refused[ToolSummary(item.ToolName, item.ToolInput)] = true
					}
				}
			}
			errs = append(errs, apiErrors(e)...)
		}
		f.Close()
	}
	for t := range refused {
		o.RefusedTools = append(o.RefusedTools, t)
	}
	sort.Strings(o.RefusedTools)
	if last != nil {
		isErr := last.IsError
		o.IsError, o.Subtype, o.CostUSD = &isErr, last.Subtype, last.TotalCostUSD
		if text, ok := asString(last.Result); ok {
			o.Workflow = workflowOf(text)
		}
	}
	tail := stderrTail(home)
	o.ModelRefused = modelRefusal(o, errs, tail)
	o.NotTheWork = notTheWorkOf(o, errs, tail, notTheWork)
	if o.CannotStart == nil {
		o.CannotStart = cannotStartOf(o, errs, tail)
	}
	return o
}

// workflowOf reads only the workflow's own summary of where each ticket stopped from Claude's final answer.
func workflowOf(text string) *WorkflowResult {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return nil
	}
	var parsed struct {
		Tickets []map[string]jsontext.Value `json:"tickets"`
		Error   jsontext.Value              `json:"error"`
	}
	if json.Unmarshal([]byte(text[start:end+1]), &parsed) != nil {
		return nil
	}
	w := &WorkflowResult{Tickets: []WorkflowTicket{}}
	for _, item := range parsed.Tickets {
		field := func(key string) string {
			v, ok := item[key]
			if !ok || string(v) == "null" {
				return ""
			}
			if s, ok := asString(v); ok {
				return cutTo(s, 200)
			}
			return cutTo(string(v), 200)
		}
		w.Tickets = append(w.Tickets, WorkflowTicket{Ticket: field("ticket"), Outcome: field("outcome"), Stage: field("stage"), WaitingFor: field("waiting_for")})
	}
	if s, ok := asString(parsed.Error); ok && s != "" {
		s = cutTo(s, 300)
		w.Error = &s
	} else if len(parsed.Error) > 0 && string(parsed.Error) != "null" && string(parsed.Error) != "false" && string(parsed.Error) != `""` {
		s := cutTo(string(parsed.Error), 300)
		w.Error = &s
	}
	return w
}

func failedRun(o Outcome) bool {
	return o.IsError != nil && *o.IsError || o.How == Exited && o.ExitCode != nil && *o.ExitCode != 0
}

func modelRefusal(o Outcome, errs []string, tail string) *ModelRefused {
	workflowErr := o.Workflow != nil && o.Workflow.Error != nil
	if !failedRun(o) && !workflowErr {
		return nil
	}
	texts := append([]string{}, errs...)
	if workflowErr {
		texts = append(texts, *o.Workflow.Error)
	}
	texts = append(texts, tail)
	for _, text := range texts {
		if code, why := models.Classify(text); code != "" {
			return &ModelRefused{Code: code, Why: why, Model: models.NamedIn(text)}
		}
	}
	return nil
}

func notTheWorkOf(o Outcome, errs []string, tail string, classify func(string) string) string {
	if o.Workflow != nil {
		for _, t := range o.Workflow.Tickets {
			if t.Outcome == "interrupted" {
				return "no-answer"
			}
		}
	}
	if o.How == Killed || o.How == Interrupted {
		return "cut-off"
	}
	if !failedRun(o) || classify == nil {
		return ""
	}
	for _, text := range append(append([]string{}, errs...), tail) {
		if code := classify(text); code != "" {
			return code
		}
	}
	return ""
}

func cannotStartOf(o Outcome, errs []string, tail string) *Reason {
	if o.Initialized || !o.Ended {
		return nil
	}
	for _, text := range append(append([]string{}, errs...), tail) {
		if r := CannotStartReason(text); r != nil {
			return r
		}
	}
	return nil
}

// ---- an execution that cannot start here ----
//
// Some reasons an execution cannot start will stop the next one the same way: the organization's settings switch off
// --plugin-dir (every execution loads MACH with it), this Claude Code lacks a flag the boundary needs, or Claude Code
// cannot be started at all. One such ending is recorded in .factory/local/executions-cannot-start.json. While it is
// there, pull runs its batch in the conversation, and a supervisor that has tickets gives them back to the engineer
// and stops. It is removed when an execution next starts for real, or when the check with Claude Code passes.

var (
	pluginDirRefusedRE = regexp.MustCompile(`(?i)disableSideloadFlags|plugin-dir (?:is |has been )?(?:disabled|not allowed|not permitted)|` +
		`--plugin-dir\b[^\n]{0,80}\b(?:disabled|not allowed|not permitted|switched off)`)
	unknownFlagRE = regexp.MustCompile(`(?i)unknown option '?(--[a-zA-Z][\w-]*)'?`)
)

// CannotStartReason is the reason when these words say no execution can start here for a reason the next one would
// meet too; nil otherwise. Only the reason's own sentence is kept, never the words.
func CannotStartReason(text string) *Reason {
	if text == "" {
		return nil
	}
	if pluginDirRefusedRE.MatchString(text) {
		return &Reason{Code: "plugin-dir-refused", Why: "Claude Code refused --plugin-dir, which the Factory uses to load MACH into each execution: the organization's " +
			"settings switch it off on this computer."}
	}
	if m := unknownFlagRE.FindStringSubmatch(text); m != nil {
		for _, f := range RequiredFlags {
			if f == m[1] {
				return &Reason{Code: "flag-missing", Why: "This Claude Code does not offer " + f + ", which every Factory execution needs."}
			}
		}
	}
	return nil
}

// CannotStart is .factory/local/executions-cannot-start.json.
type CannotStart struct {
	At          string     `json:"at"`
	Code        string     `json:"code"`
	Why         string     `json:"why"`
	SeenIn      string     `json:"seen_in"` // "execution", "probe" or "managed-settings"
	ExecutionID string     `json:"execution_id,omitzero"`
	GivenBack   []string   `json:"given_back,omitzero"`
	GivenBackAt string     `json:"given_back_at,omitzero"`
	Told        *bool      `json:"told,omitzero"`
	Rest        store.Rest `json:"-"`
}

func cannotStartPath(project string) string {
	return store.In(project).Local("executions-cannot-start.json")
}

// ReadCannotStart is the record that no execution can start here, or nil.
func ReadCannotStart(project string) *CannotStart {
	path := cannotStartPath(project)
	if isLink(path) {
		return nil
	}
	var c CannotStart
	if store.Read(path, &c) != nil || c.Code == "" || c.Why == "" {
		return nil
	}
	return &c
}

// RecordCannotStart writes the record (machine-local, private); an earlier record's given-back tickets are kept unless
// change sets them. Never fails loudly.
func RecordCannotStart(project, code, why, seenIn string, now time.Time, change func(*CannotStart)) *CannotStart {
	earlier := ReadCannotStart(project)
	if seenIn != "probe" && seenIn != "managed-settings" {
		seenIn = "execution"
	}
	c := &CannotStart{At: stampZ(now), Code: cutTo(code, 40), Why: cutTo(why, 600), SeenIn: seenIn}
	if earlier != nil {
		c.GivenBack, c.GivenBackAt, c.Told = earlier.GivenBack, earlier.GivenBackAt, earlier.Told
	}
	if change != nil {
		change(c)
	}
	path := cannotStartPath(project)
	if !isLink(filepath.Dir(path)) && !isLink(path) {
		if store.Write(path, c) == nil {
			_ = os.Chmod(path, 0o600)
		}
	}
	return c
}

// ClearCannotStart removes the record: an execution started for real, or the check with Claude Code passed. True when
// there was one.
func ClearCannotStart(project string) bool { return os.Remove(cannotStartPath(project)) == nil }

// ManagedRefusal is the sentence that says the organization's managed settings switch off --plugin-dir here: the
// doctor's own reading of those settings (0.38.1 doctor.sideload_switched_off), so the doctor, pull and the supervisor
// never disagree. path is the settings file that says so; "" for none.
func ManagedRefusal(path, key string) string {
	if path == "" {
		return ""
	}
	return "Your organization's managed settings switch off --plugin-dir (" + key + " in " + path + "), which the Factory uses to load " +
		"MACH into each execution, so no execution can start here."
}

// CannotStartHere is whether a Factory execution is known to be unable to start on this machine, without starting
// one: managed is the managed settings' sentence (ManagedRefusal; "" when they do not say so), recorded with seen_in
// "managed-settings"; or an execution or a check with Claude Code recorded it. A record only the settings made goes
// once they no longer say so. Never runs Claude Code.
func CannotStartHere(project, managed string, now time.Time) *CannotStart {
	found := ReadCannotStart(project)
	if managed != "" {
		if found == nil || found.SeenIn != "managed-settings" || found.Why != managed {
			found = RecordCannotStart(project, "plugin-dir-refused", managed, "managed-settings", now, nil)
		}
		return found
	}
	if found != nil && found.SeenIn == "managed-settings" {
		ClearCannotStart(project)
		return nil
	}
	return found
}
