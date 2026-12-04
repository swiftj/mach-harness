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
	if StepDown("fable", nil, nil) != "opus" || StepDown("haiku", nil, nil) != "sonnet" || StepDown("opus", []string{"sonnet", "haiku"}, nil) != "fable" {
		t.Error("the nearest one below, else above")
	}
	if StepDown("fable", nil, []string{"haiku"}) != "haiku" || StepDown("fable", nil, []string{}) != "" || StepDown("x", nil, nil) != "" {
		t.Error("only the known good count, when they are known")
	}
	if NamedIn("fable and opus") != "" || NamedIn("model claude-opus-4 not found") != "opus" {
		t.Error("only one model named counts")
	}
}

func TestClassifyTellsARefusedModelFromAnyOtherError(t *testing.T) {
	for text, want := range map[string]string{"API Error: 429": "limit", "credit balance is too low": "limit", "not_found_error: model": "not-found",
		"overloaded_error": "overloaded", "TypeError: x is undefined": ""} {
		if code, _, ok := Classify(text); code != want || ok != (want != "") {
			t.Errorf("%q: %q", text, code)
		}
	}
}

func TestARememberedRefusalMovesTheTierUntilItExpires(t *testing.T) {
	p := testkit.New(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	if err := Update(p.Dir, func(s *State) error {
		if s.Remember("claude-fable-5", "limit", Why["limit"], "the doctor", now, 0) == nil {
			t.Error("not remembered")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	chosen := Effective(p.Dir, "fable", "planning", now.Add(time.Hour))
	if chosen.Model != "opus" || !chosen.Changed() || chosen.Asked != "fable" || chosen.Until != "2026-12-04T15:00:00Z" {
		t.Fatalf("%+v", chosen)
	}
	if chosen := Effective(p.Dir, "fable", "planning", now.Add(7*time.Hour)); chosen.Model != "fable" || chosen.Changed() {
		t.Error("tried again once it expires")
	}
	if Summary(p.Dir, config.Default(), now.Add(time.Hour)) == "" {
		t.Error("status says it")
	}
	s := Load(p.Dir)
	if s.Remember("gpt-5", "limit", "x", "y", now, 0) != nil {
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
	answers := ProbeAll([]string{"ok", "limited", "other", "ok"}, func(name string) Answer {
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

// What the doctor does with what it learnt: forget a model that answered, and keep only the last ChangesKept changes.
func TestForgetAndTheChangesKept(t *testing.T) {
	p := testkit.New(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	err := Update(p.Dir, func(s *State) error {
		s.Remember("opus", "not-found", Why["not-found"], "the doctor", now, 0)
		for range ChangesKept + 5 {
			s.RecordChange("build", "opus", "sonnet", Why["not-found"], "the doctor", now)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s := Load(p.Dir)
	if len(s.Changes) != ChangesKept || s.Changes[0].Tier == nil || *s.Changes[0].Tier != "build" {
		t.Fatalf("%d changes kept", len(s.Changes))
	}
	if e := s.UnusableNow(now.Add(24 * time.Hour))["opus"]; e.Until != "2026-12-11T09:00:00Z" {
		t.Errorf("not-found is remembered a week: %+v", e)
	}
	if !s.Forget("claude-opus-4") || s.Forget("opus") {
		t.Error("forget takes it off once")
	}
}
