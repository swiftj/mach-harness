package models

import (
	"context"
	"testing"
	"time"

	"mach/internal/config"
	"mach/internal/testkit"
)

func TestFamilyAndStepDown(t *testing.T) {
	for model, want := range map[string]string{"fable": "fable", "claude-fable-5": "fable", "Opus": "opus", "claude-sonnet-4-5": "sonnet", "gpt": ""} {
		if got := Family(model); got != want {
			t.Errorf("%s: %q", model, got)
		}
	}
	if StepDown("fable", nil) != "opus" || StepDown("haiku", nil) != "sonnet" || StepDown("opus", map[string]bool{"sonnet": true, "haiku": true}) != "fable" {
		t.Error("the nearest one below, else above")
	}
	if NamedIn("fable and opus") != "" || NamedIn("model claude-opus-4 not found") != "opus" {
		t.Error("only one model named counts")
	}
}

func TestClassifyTellsARefusedModelFromAnyOtherError(t *testing.T) {
	for text, want := range map[string]string{"API Error: 429": "limit", "credit balance is too low": "limit", "not_found_error: model": "not-found",
		"overloaded_error": "overloaded", "TypeError: x is undefined": ""} {
		if code, _ := Classify(text); code != want {
			t.Errorf("%q: %q", text, code)
		}
	}
}

func TestARememberedRefusalMovesTheTierUntilItExpires(t *testing.T) {
	p := testkit.New(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s := Load(p.Dir)
	if s.Remember("claude-fable-5", "limit", Why["limit"], "the doctor", now) == nil || Save(p.Dir, s) != nil {
		t.Fatal("remembered")
	}
	used, change := Effective(p.Dir, "fable", now.Add(time.Hour))
	if used != "opus" || change == nil || change.Until != "2026-12-04T15:00:00Z" {
		t.Fatalf("%s %+v", used, change)
	}
	if used, change := Effective(p.Dir, "fable", now.Add(7*time.Hour)); used != "fable" || change != nil {
		t.Error("tried again once it expires")
	}
	if Summary(p.Dir, config.Default(), now.Add(time.Hour)) == "" {
		t.Error("status says it")
	}
	if s.Remember("gpt-5", "limit", "x", "y", now) != nil {
		t.Error("a model not on the ladder is not remembered")
	}
}

func TestProbeReadsTheAnswerAndNeverGuesses(t *testing.T) {
	p := testkit.New(t)
	p.Program("claude", `case "$4" in
ok) echo '{"type":"result","is_error":false}';;
limited) echo '{"type":"result","is_error":true,"result":"API Error: 429 rate_limit_error"}'; exit 1;;
*) echo 'not signed in' >&2; exit 1;;
esac`)
	answers := ProbeAll(context.Background(), []string{"ok", "limited", "other"}, func(name string) Answer {
		return Probe(context.Background(), "claude", name, p.Dir, nil)
	})
	if a := answers["ok"]; a.Usable == nil || !*a.Usable {
		t.Errorf("ok: %+v", a)
	}
	if a := answers["limited"]; a.Usable == nil || *a.Usable || a.Code != "limit" {
		t.Errorf("limited: %+v", a)
	}
	if a := answers["other"]; a.Usable != nil {
		t.Errorf("an answer that says nothing is not checked: %+v", a)
	}
}
