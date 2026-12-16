package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// CommandLine is the argument vector after the mach program for one operation's argv:
// `studio <argv> --app --json --project <root>`. The common flags follow the verb's words (mach reads
// a command's words only up to its first flag) and come before any `--`, after which every word is
// the operation's own (idea add's title).
//
// --app: the program words what a person reads for the app (no terminal commands); decisions and
// artifacts are the same as in the terminal. --json: every answer, and every refusal, is one JSON
// object on stdout.
func CommandLine(argv []string, project string) []string {
	common := []string{"--app", "--json", "--project", project}
	line := []string{"studio"}
	for i, word := range argv {
		if word == "--" {
			line = append(append(line, argv[:i]...), common...)
			return append(line, argv[i:]...)
		}
	}
	return append(append(line, argv...), common...)
}

// mapResult is the contract's envelope mapping. mach's exit codes: 0 the answer (one JSON object);
// 1 a refusal, {"refused": {code, message}} on stdout; 2 the command line was not understood, the
// reason on stderr's first line; 3 the program itself failed, {"fault": {message}} on stdout.
//
// A report that finds problems is an answer, not a refusal: validate answers valid: false, slice
// check ready: false, and an import or imports ready that stopped part way complete: false, each
// with exit 0.
func mapResult(op Operation, argv []string, code int, stdout, stderr []byte) Envelope {
	switch code {
	case 0:
		if isObject(stdout) {
			return OK(json.RawMessage(bytes.TrimSpace(stdout)))
		}
		return Fail(KindInternal, "The product engine replied with something that is not JSON.")
	case 1:
		if r, ok := readRefusal(stdout); ok {
			env := Fail(KindRefused, r.Message)
			env.Error.Hint = refusalHint(op, argv, r)
			return env
		}
	case 2:
		// The program did not accept the arguments: its own one-line reason, not its help text.
		if reason, ok := usageError(stderr); ok {
			return Fail(KindInvalid, "The product engine did not accept the arguments: "+reason)
		}
		return Fail(KindInvalid, "The product engine did not accept the arguments.")
	case 3:
		// A fault of the program itself, which it records. Never shown as a refusal.
		return Fail(KindInternal, "The product engine failed unexpectedly. MACH recorded what happened.")
	}
	return Fail(KindInternal, fmt.Sprintf("The product engine failed unexpectedly (exit code %d).", code))
}

func isObject(out []byte) bool {
	trimmed := bytes.TrimSpace(out)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}

// refusal is a refusal as mach prints it with --json. With --app its next step is already the end
// of the message, in the app's words, and `next` is left out.
type refusal struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// readRefusal reads {"refused": {code, message}} from stdout. The message is written for a person
// and is passed on whole.
func readRefusal(stdout []byte) (refusal, bool) {
	if !isObject(stdout) {
		return refusal{}, false
	}
	var answer struct {
		Refused *refusal `json:"refused"`
	}
	if json.Unmarshal(bytes.TrimSpace(stdout), &answer) != nil || answer.Refused == nil {
		return refusal{}, false
	}
	message := strings.TrimSpace(answer.Refused.Message)
	if message == "" {
		return refusal{}, false
	}
	return refusal{Code: answer.Refused.Code, Message: truncate(strings.ToValidUTF8(message, "?"), 8192)}, true
}

// usageError is mach's reason for not understanding a command line: stderr's first line,
// "mach: <reason>", before the command's help.
func usageError(stderr []byte) (string, bool) {
	first, _, _ := strings.Cut(strings.TrimSpace(string(stderr)), "\n")
	reason, found := strings.CutPrefix(strings.TrimSpace(first), "mach: ")
	if reason = strings.TrimSpace(reason); !found || reason == "" {
		return "", false
	}
	return truncate(strings.ToValidUTF8(reason, "?"), 512), true
}

// ---- refusal hints ----

// hinted are the refusal codes the app routes on: the hint's kind is the code with "-" written "_".
// The rest carry no hint.
var hinted = map[string]bool{
	"reopen-slice": true, "mark-ready": true, "define-project": true, "edit-project": true, "start-anyway": true,
	"ready-without-mocks": true, "renumber-slice": true, "renumber-epic": true, "finish-ready": true, "reconcile": true,
	// 0.53.0: sharing stopped part way; sharing again finishes it, and nothing is made twice.
	"share-stopped": true,
}

// noTarget: the project as a whole, or a choice about this act; the hint names nothing.
var noTarget = map[string]bool{"define-project": true, "edit-project": true, "start-anyway": true, "share-stopped": true}

var (
	dependsOn = regexp.MustCompile(`depends on (SLICE-[0-9]{3,})`)
	anEpic    = regexp.MustCompile(`EPIC-[0-9]{3,}`)
	nowCalled = regexp.MustCompile(`SLICE-[0-9]{3,} is now (SLICE-[0-9]{3,})`)
)

// refusalHint is {kind, target} for a refusal the app routes on, nil for any other. mach's refusal
// carries no target, so it is the act's own subject (the slice, or what a reconcile is about),
// except where the refusal is about something else, which its message names:
//
//   - mark-ready: the dependency that is not ready ("<SLICE> depends on <DEP>, which is not ready yet").
//   - renumber-epic: the slice's epic, the first epic the message names; none when it names none.
//   - renumber-slice, finish-ready: the slice under its number now, when it was renumbered earlier in
//     the same act ("<OLD> is now <NEW>").
func refusalHint(op Operation, argv []string, r refusal) json.RawMessage {
	if !hinted[r.Code] {
		return nil
	}
	var target *string
	if !noTarget[r.Code] {
		if subject := subjectOf(op.Name, argv); subject != "" {
			target = &subject
		}
		pick := func(re *regexp.Regexp, group int) bool {
			if found := re.FindStringSubmatch(r.Message); found != nil {
				target = &found[group]
				return true
			}
			return false
		}
		switch r.Code {
		case "mark-ready":
			pick(dependsOn, 1)
		case "renumber-epic":
			if !pick(anEpic, 0) {
				target = nil
			}
		case "renumber-slice", "finish-ready":
			pick(nowCalled, 1)
		}
	}
	hint, err := json.Marshal(struct {
		Kind   string  `json:"kind"`
		Target *string `json:"target"`
	}{strings.ReplaceAll(r.Code, "-", "_"), target})
	if err != nil {
		return nil
	}
	return hint
}

// subjectOf is the one artifact an operation acts on, from its argument vector: the slice of a
// slice act (and of policy accept, request link and a PRD's drafted answers), and the target of a
// reconcile. "" when it has none.
func subjectOf(name string, argv []string) string {
	at := func(i int) string {
		if i < len(argv) && argv[i] != "" && !strings.HasPrefix(argv[i], "-") {
			return argv[i]
		}
		return ""
	}
	switch {
	case name == "reconcile":
		return at(1)
	case name == "slice.mock.add", name == "slice.mock.remove":
		return at(3)
	case name == "request.link":
		return at(3)
	case strings.HasPrefix(name, "slice."), name == "policy.accept", name == "prd.draft", name == "prd.confirm":
		return at(2)
	}
	return ""
}
