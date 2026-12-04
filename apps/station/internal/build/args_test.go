package build

import (
	"encoding/json"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

var argvCases = [][]string{
	{}, {"strat", "1"}, {"start"}, {"start", "1"}, {"start", "1", "--test"}, {"start", "1", "--t", "x"}, {"red", "1", "T1", "--a", "x"},
	{"red", "1", "T1", "--al", "x"}, {"red", "1", "T1", "--allow-extra=", "--amend-test=a=b"}, {"add-task", "1", "--kind", "bad", "--text", "t"},
	{"add-task", "1", "--kind", "test", "--text", "t", "--file", "a", "--file=b"}, {"add-task", "1", "--text", "t"},
	{"edit-task", "1", "T1", "--text", "x"}, {"edit-task", "1", "T1"},
	{"lanes-open", "1", "--holder", "h", "--grant", "x"}, {"lanes-open", "1", "--holder", "h", "--grant", " +1_0 "},
	{"lanes-open", "1", "--holder", "h", "--carry-on-from", "a", "--carry-on-from", "b", "--take-over"}, {"lanes-open", "1"},
	{"lanes-open", "1", "--holder=h", "--grant=-3"}, {"lanes-open", "1", "--holder", "h", "--grant", "-3"},
	{"resolve-main", "1", "--done", "--abort"}, {"resolve-main", "1", "--cannot", "x", "--again"}, {"resolve-main", "1", "--done=x"},
	{"resolve-main", "1", "--person-resolved", "--by", "Ann", "--via", "floor"}, {"resolve-main", "1", "--do"},
	{"start", "1", "extra"}, {"--project"}, {"start", "1", "--project", "x"}, {"remove", "1", "T1"}, {"remove", "1", "T1", "a", "b", "--holder", "h"},
	{"install", "1", "T1"}, {"install", "1", "T1", "x", "y", "--manager", "pip"}, {"install", "1", "T1", "--manager", "pipx"},
	{"try", "1"}, {"try", "1", "T2", "--lane", "L1"}, {"finish", "1", "--entry-points", "a//b/"}, {"finish", "1", "--entry-points", ""},
	{"-h"}, {"start", "-h"}, {"--pro=x", "start", "1"}, {"--project", "a//b", "next", "1", "--lane", "L"}, {"--version"},
	{"start", "1", "--test-cmd", "-x"}, {"start", "1", "--test-cmd=-x"}, {"start", "1", "--test-cmd", "-1"}, {"start", "1", "--", "--x"},
	{"--", "start", "1"}, {"carry-on", "1", "--by", "x", "--via", "Floor"}, {"carry-on", "1", "--by", "x"}, {"carry-on", "1"},
	{"red", "1", "-T1"}, {"start", "-1"}, {"start", "a b"}, {"start", "-a b"}, {"set-commands", "1", "--reason"},
	{"set-commands", "1", "--reason", "why", "--test-cmd", "make test", "--setup-cmd", "x", "--by", "B"},
	{"hand-back", "1", "--lane", "L", "--reason", "r", "--holder", "h"}, {"hand-back", "1"}, {"status", "1", "-hx"}, {"status", "1", "-h=x"},
	{"status", "1", "--help=x"}, {"status", "1", "--h"}, {"next", "1", "--h"}, {"next", "1", "--ho", "x"}, {"lint", "1", "--lane"},
	{"format", "1", "T1"}, {"revise", "1", "--findings", "f.md"}, {"update", "1"}, {"join", "1"}, {"lanes", "1"}, {"green", "1", "T1", "--already-done", "y"},
	{"done", "1", "T1", "--covered", "x"}, {"nxt", "1"}, {"lanes-opn", "1"}, {"-x"}, {"--projec", "p", "status", "1"},
	{"status", "1", "2", "3"}, {"status", "--", "1"}, {"try", "1", "--", "T1"}, {"add-task", "1", "--kind", "docs", "--text", "--"},
}

func TestArgumentsParseAsPythons(t *testing.T) {
	var want []struct {
		Code   *int
		NS     json.RawMessage
		Stdout string
		Stderr string
	}
	python(t, `
from pathlib import Path
out = []
for argv in data:
    o, e = io.StringIO(), io.StringIO()
    code, ns = None, None
    with contextlib.redirect_stdout(o), contextlib.redirect_stderr(e):
        try:
            parsed = build.build_parser().parse_args(argv)
            ns = {k: (str(v) if isinstance(v, Path) else v) for k, v in sorted(vars(parsed).items()) if k != "func"}
        except SystemExit as exc:
            code = exc.code
    out.append({"Code": code, "NS": ns, "Stdout": o.getvalue(), "Stderr": e.getvalue()})
print(json.dumps(out))`, argvCases, &want)
	for i, argv := range argvCases {
		var args *Args
		var code int
		var ok bool
		stdout, stderr := capture(func() { args, code, ok = ParseArgs(argv) })
		w := want[i]
		if w.Code != nil {
			if ok || code != *w.Code || stdout != w.Stdout || stderr != w.Stderr {
				t.Errorf("%q: ok %v code %d\n%s%s\nwant code %d\n%s%s", argv, ok, code, stdout, stderr, *w.Code, w.Stdout, w.Stderr)
			}
			continue
		}
		if !ok {
			t.Errorf("%q: refused (%d) %s, want %s", argv, code, stderr, w.NS)
			continue
		}
		got := pyjson.Dumps(namespaceJSON(args))
		var wantNS any
		_ = json.Unmarshal(w.NS, &wantNS)
		parsed, _ := pyjson.Loads(w.NS)
		if got != pyjson.Dumps(parsed) {
			t.Errorf("%q:\n got %s\nwant %s", argv, got, pyjson.Dumps(parsed))
		}
		if args.Func == nil || (Commands[args.Command] == nil) {
			t.Errorf("%q: no function", argv)
		}
	}
}

func TestUsageTextIsPythons(t *testing.T) {
	var want struct{ Usage, Help map[string]string }
	python(t, `
import argparse
parser = build.build_parser()
parsers = {parser.prog: parser}
for action in parser._actions:
    if isinstance(action, argparse._SubParsersAction):
        for name, sub in action.choices.items():
            parsers[sub.prog] = sub
print(json.dumps({"Usage": {k: p.format_usage() for k, p in parsers.items()}, "Help": {k: p.format_help() for k, p in parsers.items()}}))`, nil, &want)
	if len(want.Usage) != len(usageText) || len(want.Help) != len(helpText) {
		t.Fatalf("%d parsers, usage_text.go has %d", len(want.Usage), len(usageText))
	}
	for prog, text := range want.Usage {
		if usageText[prog] != text || helpText[prog] != want.Help[prog] {
			t.Errorf("%s: usage_text.go is out of date (regenerate it from build_parser())", prog)
		}
	}
	for _, name := range subCommands {
		if _, ok := usageText[Prog+" "+name]; !ok || !strings.Contains(usageText[Prog], name) {
			t.Errorf("%s: missing", name)
		}
	}
}
