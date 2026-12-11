package tree

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mach/internal/adr"
)

// The Python tests of 0.38.1 that read the skill, agent, reference and template texts, held to the texts as they are
// now: the words each instruction must carry, and the run and studio skills' first command, which hands a person's
// words to MACH's program.

func contains(t *testing.T, file string, words ...string) {
	t.Helper()
	text := readText(t, file)
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Errorf("%s does not say %q", file, w)
		}
	}
}

// tests/test_diagrams.py::InstructionsTest
func TestTheBriefsSayWhenADiagramBelongsAndThatSpecsCarryNone(t *testing.T) {
	contains(t, "skills/intent/references/contracts-and-plan.md", "A diagram, only where a picture carries the decision.", "Never put a diagram in the slice spec")
	contains(t, "skills/run/references/adr.md", "Never ask the engineer to write Mermaid.")
	for _, kind := range []string{"flowchart", "sequenceDiagram", "stateDiagram-v2", "erDiagram", "classDiagram"} {
		contains(t, "skills/intent/references/contracts-and-plan.md", kind)
		if !strings.Contains(" "+strings.Join(adr.DiagramKinds, " ")+" ", " "+kind+" ") {
			t.Errorf("the brief names %s, which MACH does not allow", kind)
		}
	}
}

func TestTheSliceTemplateAndTheInterviewMethodDoNotOfferADiagram(t *testing.T) {
	for _, name := range []string{"spec-structure.md", "interview-method.md"} {
		if strings.Contains(strings.ToLower(readText(t, "skills/intent/references/"+name)), "mermaid") {
			t.Errorf("%s offers a diagram", name)
		}
	}
}

// tests/test_mach_shipped_effects.py::InstructionsTest
func TestTheInterviewThePlanAndTheProductSeatSayWhatToDoWithShippedRules(t *testing.T) {
	contains(t, "skills/intent/references/interview-method.md", "### Effects on shipped behaviour", "Never recommend retiring a rule")
	contains(t, "skills/intent/references/headless.md", "A `kept` row may be decided without a PM")
	if !regexp.MustCompile(`change, replace or retire is a conflict between rules`).MatchString(readText(t, "skills/intent/references/headless.md")) {
		t.Error("headless.md does not say a change to a shipped rule is a conflict between rules")
	}
	contains(t, "skills/intent/SKILL.md", "CELL shipped")
	contains(t, "skills/studio/references/slices.md", "shipped_rules")
	contains(t, "skills/intent/references/contracts-and-plan.md", "earlier slice's tests")
	contains(t, "agents/contract-engineer.md", "earlier slice's tests")
	contains(t, "skills/review/references/product.md", "`kept` row")
	template := readText(t, "skills/intent/assets/slice-template.md")
	ac, effects, principles := strings.Index(template, "## Acceptance criteria"), strings.Index(template, "## Effects on shipped behaviour"),
		strings.Index(template, "## Principles")
	if ac < 0 || effects < 0 || principles < 0 || ac > effects || effects > principles {
		t.Errorf("the slice template's sections are out of order: %d %d %d", ac, effects, principles)
	}
	if !regexp.MustCompile(`(?s)Effects on shipped behaviour.*required`).MatchString(readText(t, "skills/intent/references/spec-structure.md")) {
		t.Error("spec-structure.md does not say the effects section is required")
	}
}

// tests/test_small_change.py::DocumentsTest
func TestTheSmallChangeMethodIsWrittenForTheModelInPlainEnglish(t *testing.T) {
	text := readText(t, "skills/intent/references/small-change.md")
	if strings.Contains(text, "—") {
		t.Error("small-change.md has an em dash")
	}
	for _, words := range []string{"fix", "adjustment", "yes-or-no", "recommend", "confirm", "never trim", "slice widen"} {
		if !strings.Contains(strings.ToLower(text), words) {
			t.Errorf("small-change.md does not say %q", words)
		}
	}
	contains(t, "skills/studio/references/slices.md", "small-change.md", "slice widen")
}

// tests/test_mach_policy_packs.py::InstructionsTest
func TestTheInterviewHeadlessThePlanAndTheReviewersSayWhatToDoWithPolicyPacks(t *testing.T) {
	contains(t, "skills/intent/references/interview-method.md", "### Policy packs")
	contains(t, "skills/intent/references/headless.md", "Policy packs")
	contains(t, "skills/intent/references/spec-structure.md", "## Policies")
	contains(t, "skills/intent/assets/slice-template.md", "## Policies")
	contains(t, "skills/intent/SKILL.md", "CELL policies")
	contains(t, "skills/studio/references/policies.md", "policy accept")
	contains(t, "skills/run/references/person.md", "policy accept")
	contains(t, "agents/contract-engineer.md", "Policies")
	for _, file := range []string{"skills/review/references/security.md", "skills/review/references/product.md", "skills/review/references/reviewer-brief.md",
		"agents/reviewer.md", "templates/REVIEW.md"} {
		contains(t, file, "POL-")
	}
}

// tests/test_amendment_shown.py::AgentRule
func TestTheClaudeBlockNamesTheOneWayASpecChanges(t *testing.T) {
	contains(t, "templates/claude-block.md", "Never edit the spec to match the code. The one way a spec in the line changes is a person's decision")
}

// tests/test_mach_product_studio.py::IntentTemplateTest (the template half; the check of an intent is internal/work's
// and internal/studio/brief's). The sections are the intent check's own list (work cmd_spec.go intentSections).
func TestTheSlicesIntentTemplateKeepsTheIntentSectionsWithoutATicket(t *testing.T) {
	text := readText(t, "skills/studio/assets/intent-template.md")
	var sections []string
	for _, line := range strings.Split(text, "\n") {
		if name, ok := strings.CutPrefix(line, "## "); ok {
			sections = append(sections, strings.TrimSpace(name))
		}
	}
	if strings.Join(sections, "|") != "Why|Goal ancestry|Constraints|Risk|Deferred work" {
		t.Errorf("sections %v", sections)
	}
	header := text[strings.Index(text, "\n# "):strings.Index(text, "\n## ")]
	fields := regexp.MustCompile(`(?m)^- \*\*([A-Za-z ]+):\*\*`).FindAllStringSubmatch(header, -1)
	if len(fields) != 2 || fields[0][1] != "Slice" || fields[1][1] != "Status" {
		t.Errorf("header fields %v", fields)
	}
	if strings.Contains(text, "TICKET-ID") {
		t.Error("the slice's template names a ticket")
	}
}

// The one `!` command of the run and studio skills: Claude Code runs the fenced `!` block before the model reads the
// skill, with the person's words in place of $ARGUMENTS. The run skill's stands after its opening paragraphs.
var fencedRE = regexp.MustCompile("```!\\s*\\n?([\\s\\S]*?)\\n?```") // Claude Code's own pattern for a skill's fenced `!` command

func skillBlock(t *testing.T, skill string) (command, before string) {
	t.Helper()
	text := readText(t, "skills/"+skill+"/SKILL.md")
	m := fencedRE.FindStringSubmatchIndex(text)
	if m == nil {
		t.Fatalf("skills/%s/SKILL.md has no ! block", skill)
	}
	return strings.TrimSpace(text[m[2]:m[3]]), text[:m[0]]
}

// rendered is the command as Claude Code renders it: the words put in place of $ARGUMENTS as they are, with no
// quoting. Only a `!` beside a backtick, at the start of a line or after a blank is escaped (Claude Code's own rule).
func rendered(command, typed string) string {
	typed = strings.NewReplacer("`!", "` !", "!`", "! `").Replace(typed)
	typed = regexp.MustCompile(`(?m)(^|\s)!`).ReplaceAllString(typed, `$1\!`)
	return strings.ReplaceAll(command, "$ARGUMENTS", typed)
}

var hostile = []string{
	`what"; touch "$SENTINEL"; echo "`,
	`what's next'; touch "$SENTINEL"; echo '`,
	`$(touch "$SENTINEL")`,
	"`touch \"$SENTINEL\"`",
	`${IFS}$(touch${IFS}$SENTINEL)`,
	"line one\n$(touch \"$SENTINEL\")\nline three",
	"!MACH_TYPED_WORDS_END\ntouch \"$SENTINEL\"",
	"  !MACH_TYPED_WORDS_END\ntouch \"$SENTINEL\"",
	"EOF\ntouch \"$SENTINEL\"",
	"\\\\ \\$HOME \\` \\\n",
	`floor; touch "$SENTINEL"`,
	`|| touch "$SENTINEL" &`,
}

// tests/test_mach_apps_open.py::TheWordsNeverReachAShellTest: whatever a person types, the shell runs nothing of it,
// and MACH's program receives exactly what was typed. A stand-in program at .factory/bin/mach keeps what it read.
func TestThePersonsWordsReachMACHExactlyAndRunNothing(t *testing.T) {
	var shells []string
	for _, sh := range []string{"/bin/bash", "/bin/zsh", "/bin/sh"} {
		if _, err := os.Stat(sh); err == nil {
			shells = append(shells, sh)
		}
	}
	if len(shells) == 0 {
		t.Skip("no shell here")
	}
	for _, skill := range []string{"studio", "run"} {
		command, _ := skillBlock(t, skill)
		for _, typed := range append(append([]string{}, hostile...), "", "floor", "a \\ b $HOME `x` 'y' \"z\"") {
			for _, sh := range shells {
				dir := t.TempDir()
				bin := filepath.Join(dir, ".factory", "bin")
				if err := os.MkdirAll(bin, 0o755); err != nil {
					t.Fatal(err)
				}
				stand := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$PWD/argv\"\ncat > \"$PWD/received\"\n"
				if err := os.WriteFile(filepath.Join(bin, "mach"), []byte(stand), 0o755); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(sh, "-c", rendered(command, typed))
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "SENTINEL="+filepath.Join(dir, "ran"))
				out, err := cmd.CombinedOutput()
				if err != nil || len(out) != 0 {
					t.Errorf("%s, %s, %q: %v %s", skill, sh, typed, err, out)
				}
				if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
					t.Errorf("%s, %s: the words %q ran a command", skill, sh, typed)
				}
				received, _ := os.ReadFile(filepath.Join(dir, "received"))
				if string(received) != typed+"\n" && !strings.Contains(typed, "!") {
					t.Errorf("%s, %s: MACH received %q for %q", skill, sh, received, typed)
				}
				argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
				if string(argv) != "app for-skill "+skill+"\n" {
					t.Errorf("%s, %s: the program was run as %q", skill, sh, argv)
				}
			}
		}
	}
}

// tests/test_mach_apps_open.py::SkillTest
func TestEachSkillRunsMACHFirstAndIsToldToReplyWithItsAnswerAndStop(t *testing.T) {
	for _, skill := range []string{"studio", "run"} {
		text := readText(t, "skills/"+skill+"/SKILL.md")
		head := text[:strings.Index(text[4:], "\n---")+4]
		if strings.Contains(head, "disable-model-invocation") {
			t.Errorf("%s: both skills are also loaded by Claude", skill)
		}
		if !strings.Contains(head, "  - Bash(.factory/bin/mach app *)\n") {
			t.Errorf("%s: its front matter does not let it run MACH's program", skill)
		}
		command, before := skillBlock(t, skill)
		if command != ".factory/bin/mach app for-skill "+skill+" <<'!MACH_TYPED_WORDS_END'\n$ARGUMENTS\n!MACH_TYPED_WORDS_END" {
			t.Errorf("%s: %q", skill, command)
		}
		if strings.Contains(before, "$ARGUMENTS") {
			t.Errorf("%s: the command comes before anything else", skill)
		}
		first := strings.SplitN(text[strings.Index(text, "!MACH_TYPED_WORDS_END\n```"):], "\n\n", 3)[1]
		for _, words := range []string{"**First, MACH's answer.**", "MACH-ANSWER-BEGIN", "MACH-ANSWER-END", "Reply with exactly the sentences",
			"Add nothing, ask nothing, run nothing else, and stop", "If nothing from MACH stands there, read on."} {
			if !strings.Contains(first, words) {
				t.Errorf("%s: %q", skill, words)
			}
		}
		if strings.Contains(first, "—") || strings.Count(text, "```!") != 1 {
			t.Errorf("%s: an em dash, or not exactly one ! block", skill)
		}
	}
	contains(t, "skills/studio/SKILL.md", "nothing to open Product Studio in your browser | status",
		"`status`, \"where do things stand\" or \"where are we\": summarize the status",
		"when loading this skill yourself, pass the person's request as its input")
	contains(t, "skills/run/SKILL.md", "| studio | floor [link | stop] |")
	for _, name := range textFiles(t) {
		for _, word := range []string{"/mach-app", "/mach:app", "../app/"} {
			if strings.Contains(readText(t, name), word) {
				t.Errorf("%s names %s", name, word)
			}
		}
	}
}

// tests/test_mach_floor.py::TheSkillStepTest (the skill's half; how the program starts the Factory Floor is
// internal/factory/doctor/apps's).
func TestTheRunSkillOpensTheFactoryFloorThroughMACHAndSaysWhatItDoes(t *testing.T) {
	text := readText(t, "skills/run/references/floor.md")
	start := strings.Index(text, "\n## The Factory Floor\n")
	if start < 0 {
		t.Fatal("the run skill has no Factory Floor section")
	}
	step := text[start:]
	if end := strings.Index(step[5:], "\n## "); end >= 0 {
		step = step[:end+5]
	}
	for _, words := range []string{"`FLOOR` below means `<project>/.factory/bin/mach floor`", "/mach floor", "`FLOOR`", "`FLOOR link`", "`FLOOR stop`",
		"Add nothing to them and run nothing else", "Live Factory", "Simulation", "never affects the Factory", "Needs you", "Stop", "decide do",
		"never enables, starts or dispatches"} {
		if !strings.Contains(step, words) {
			t.Errorf("the Factory Floor section does not say %q", words)
		}
	}
	if strings.Contains(step, "read-only") {
		t.Error("the Factory Floor section calls it read-only")
	}
}

// tests/test_self_report.py::WhoCallsItTest (the texts' half; in mach only `mach report` files a report): nothing that
// runs unattended names filing a report, and the run skill says to show everything and ask first.
func TestNothingUnattendedFilesAReportAndTheSkillAsksFirst(t *testing.T) {
	files := []string{"workflows/belt.js"}
	agents, _ := filepath.Glob(filepath.Join(repoRoot, "agents", "*.md"))
	skills, _ := filepath.Glob(filepath.Join(repoRoot, "skills", "*", "SKILL.md"))
	for _, p := range append(agents, skills...) {
		rel, _ := filepath.Rel(repoRoot, p)
		if filepath.ToSlash(rel) != "skills/run/SKILL.md" {
			files = append(files, filepath.ToSlash(rel))
		}
	}
	filing := regexp.MustCompile(`\breport --confirm|\breport\b[^\n]*--yes|selfreport|cmd_report`)
	for _, name := range files {
		if filing.MatchString(readText(t, name)) {
			t.Errorf("%s names filing a report", name)
		}
	}
	text := readText(t, "skills/run/references/report.md")
	parts := strings.SplitN(text, "### Reporting a problem in MACH", 2)
	if len(parts) != 2 {
		t.Fatal("the run skill has no section on reporting a problem")
	}
	section := strings.SplitN(parts[1], "\n### ", 2)[0]
	for _, words := range []string{"in full", "public repository", "--confirm", "Never add", "supervised"} {
		if !strings.Contains(section, words) {
			t.Errorf("the reporting section does not say %q", words)
		}
	}
}
