package review

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
)

// withSeats is the verified fixture with the project's own seats set and their skills installed in the project.
func withSeats(t *testing.T, risk string, seats ...map[string]any) *rig {
	t.Helper()
	r := verified(t)
	r.Env["HOME"] = t.TempDir() // never the machine's own skills
	list := []any{}
	for _, s := range seats {
		list = append(list, s)
		if skill, _ := s["skill"].(string); skill != "" && skill != "not-installed" && !strings.Contains(skill, ":") {
			r.Write(".claude/skills/"+skill+"/SKILL.md", "---\nname: "+skill+"\ndescription: the team's review\n---\nReview it our way.\n")
		}
	}
	r.config(map[string]any{"review": map[string]any{"extra_seats": list}})
	if risk != "" {
		r.edit("cell.json", map[string]any{"risk": risk})
	}
	return r
}

func advisorySeat() map[string]any {
	return map[string]any{"name": "team-panel", "skill": "our-review-skill"}
}
func countingSeat() map[string]any {
	return map[string]any{"name": "house-rules", "skill": "house-review", "counts": true}
}

func TestTheProjectsOwnSeatsAreSeatedWithTheirPrompts(t *testing.T) {
	t.Parallel()
	r := withSeats(t, "", advisorySeat(), countingSeat(), map[string]any{"name": "high-only", "skill": "x-review", "tiers": []any{"high"}},
		map[string]any{"name": "missing", "skill": "not-installed"}, map[string]any{"name": "security", "skill": "x"})
	s := r.start()
	eq(t, seatsOf(s), "architecture:sonnet,security:sonnet,product:sonnet,team-panel:sonnet,house-rules:sonnet", "the panel, the project's seats after MACH's")
	eq(t, num(s["approvals_needed"]), 3, "a counting seat raises the approvals needed by one")
	panel := r.packet()["panel"].([]any)
	team, house := panel[3].(map[string]any), panel[4].(map[string]any)
	eq(t, team["advisory"], any(true), "advisory")
	eq(t, team["skill"].(string), "our-review-skill", "skill")
	eq(t, house["advisory"], any(nil), "a counting seat is not advisory")
	said := s["extra_seats_said"].([]any)
	eq(t, len(said), 2, "one sentence for each seat not seated")
	has(t, said[0].(string), "'security' takes the name of one of MACH's own seats")
	has(t, said[1].(string), "'missing' is not seated: its skill 'not-installed' is not installed")
	has(t, said[1].(string), "Install the skill, or correct its name under review.extra_seats in .factory/config.json.")
	eq(t, len(r.packet()["extra_seats_said"].([]any)), 2, "the packet says it too")

	prompt := s["prompts"].(map[string]any)["team-panel"].(string)
	has(t, prompt, "You are the team-panel reviewer for MACH ticket LOCAL-001, a seat the project added with its own review skill.")
	has(t, prompt, "load 'our-review-skill' (in a supervised Factory run it is 'mach:our-review-skill') with the Skill tool")
	has(t, prompt, "Review packet: "+filepath.Join(r.round, "packet.json"))
	has(t, prompt, "Your seat is advisory")
	has(t, prompt, "review submit LOCAL-001 --reviewer team-panel")
	has(t, prompt, "--reviewer team-panel --text-file ")
	has(t, s["prompts"].(map[string]any)["house-rules"].(string), "Your seat counts")
	if _, ok := s["prompts"].(map[string]any)["high-only"]; ok {
		t.Fatal("a seat for the high tier sat on a medium change")
	}
	events := r.log()
	var started map[string]any
	for _, e := range events {
		if e["type"] == "review.round_started" {
			started = e["data"].(map[string]any)
		}
	}
	eq(t, len(started["advisory_seats"].([]any)), 1, "the log names the advisory seat")
}

func TestASeatOnALowChangeAndAPluginSkill(t *testing.T) {
	t.Parallel()
	r := withSeats(t, "Low", map[string]any{"name": "acme", "skill": "acme:review", "counts": true, "model": "opus"})
	s := r.start()
	eq(t, seatsOf(s), "general:sonnet,acme:opus", "a plugin's skill is taken as named, on its own model")
	eq(t, num(s["approvals_needed"]), 2, "the general seat and the counting seat")
	has(t, s["prompts"].(map[string]any)["acme"].(string), "load 'acme:review' with the Skill tool")
}

func TestAnAdvisorySeatNeverChangesTheOutcome(t *testing.T) {
	t.Parallel()
	r := withSeats(t, "", advisorySeat())
	r.start()
	eq(t, num(r.packet()["approvals_needed"]), 2, "an advisory seat changes no threshold")
	got := r.vote("team-panel", blocker(nil), security("critical", nil), note(map[string]any{"weight": "nit"}))
	eq(t, got["vote"].(string), "REJECT", "its vote follows from its findings, kept as written")
	eq(t, got["advisory"], any(true), "said to be advisory")
	r.cast()
	done := r.tally()
	eq(t, done["outcome"].(string), "APPROVED", "outcome")
	eq(t, num(done["blockers"]), 0, "its blockers are not counted")
	eq(t, len(done["overruled_blockers_from"].([]any)), 0, "nobody was outvoted")
	has(t, done["next"].(string), "3 advisory findings are listed in the findings with the others; they did not change the result.")
	d := r.decision()
	eq(t, len(d["votes"].(map[string]any)), 3, "an advisory seat is not among the votes")
	eq(t, d["security_veto"].(bool), false, "an advisory critical blocker vetoes nothing")
	eq(t, num(d["advisory_findings"]), 3, "advisory findings")
	extra := d["extra_seats"].([]any)[0].(map[string]any)
	eq(t, extra["seat"].(string)+"/"+extra["vote"].(string)+"/"+extra["gave"].(string), "team-panel/REJECT/findings", "how the seat did")
	eq(t, extra["advisory"].(bool), true, "advisory")
	vote := r.readJSON(filepath.Join(r.round, "votes", "team-panel.json"))
	eq(t, vote["advisory"], any(true), "the vote is marked")
	eq(t, vote["findings"].([]any)[0].(map[string]any)["advisory"], any(true), "and each finding")
	eq(t, vote["findings"].([]any)[0].(map[string]any)["severity"].(string), "blocker", "kept as written")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "team-panel: REJECT (advisory)")
	has(t, string(text), "## Advisory: from the project's own seats, do not change the outcome")
	has(t, string(text), "1. **Email is never validated** (team-panel, advisory blocker; `app/invite.py:2`). Breaks: FR-01.")
	if strings.Contains(string(text), "## Blockers: each must be fixed") {
		t.Fatal("an advisory blocker is listed as a blocker that must be fixed")
	}
}

func TestAnAdvisorySeatThatGaveNothingIsTalliedWithout(t *testing.T) {
	t.Parallel()
	r := withSeats(t, "", advisorySeat())
	r.start()
	r.cast()
	done := r.tally()
	eq(t, done["outcome"].(string), "APPROVED", "outcome")
	has(t, done["next"].(string), "The advisory team-panel seat gave no findings, so the round was tallied without it.")
	extra := r.decision()["extra_seats"].([]any)[0].(map[string]any)
	eq(t, extra["gave"].(string), "no findings", "recorded")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "The advisory team-panel seat gave no findings")
}

func TestACountingSeatVotesLikeMACHsOwn(t *testing.T) {
	t.Parallel()
	t.Run("its reject is felt", func(t *testing.T) {
		t.Parallel()
		r := withSeats(t, "", countingSeat())
		r.start()
		r.cast("product")
		r.vote("house-rules", blocker(nil))
		done := r.tally()
		eq(t, done["outcome"].(string), "REJECTED", "two approvals of the three needed")
		eq(t, done["votes"].(map[string]any)["house-rules"].(string), "REJECT", "it is among the votes")
		eq(t, len(r.decision()["blockers_by_seat"].(map[string]any)), 2, "its blockers are a rejecting seat's")
	})
	t.Run("a seat that did not vote holds the tally, as MACH's own does", func(t *testing.T) {
		t.Parallel()
		r := withSeats(t, "", countingSeat())
		r.start()
		r.cast()
		has(t, r.refused("votes-missing", "tally", ticket), "No vote yet from: house-rules.")
	})
	t.Run("its high security blocker vetoes", func(t *testing.T) {
		t.Parallel()
		r := withSeats(t, "", countingSeat())
		r.start()
		r.cast()
		r.vote("house-rules", security("high", nil))
		eq(t, r.tally()["outcome"].(string), "REJECTED", "outcome")
		eq(t, r.decision()["vetoing"].([]any)[0].(string), "1/house-rules/1", "the reference carries the seat's name")
	})
}

func TestPlainWordsFromTheProjectsOwnSeat(t *testing.T) {
	t.Parallel()
	words := func(r *rig, seat, text string) *map[string]any {
		var out map[string]any
		r.mach("submit", ticket, "--reviewer", seat, "--text-file", r.file(text)).OK().Into(&out)
		return &out
	}
	t.Run("an advisory seat's words are one important note", func(t *testing.T) {
		t.Parallel()
		r := withSeats(t, "", advisorySeat())
		r.start()
		out := *words(r, "team-panel", "The change reads well but the retry loop has no limit, and the token AKIAABCDEFGHIJKLMNOP sits in a test.")
		eq(t, out["vote"].(string), "NONE", "not a vote")
		vote := r.readJSON(filepath.Join(r.round, "votes", "team-panel.json"))
		f := vote["findings"].([]any)[0].(map[string]any)
		eq(t, f["severity"].(string)+"/"+f["weight"].(string), "note/important", "one important note")
		if strings.Contains(f["detail"].(string), "AKIAABCDEFGHIJKLMNOP") {
			t.Fatal("a secret's shape was kept")
		}
		r.cast()
		done := r.tally()
		eq(t, done["outcome"].(string), "APPROVED", "outcome")
		has(t, done["next"].(string), "1 advisory finding is listed")
		eq(t, r.decision()["extra_seats"].([]any)[0].(map[string]any)["gave"].(string), "free text", "recorded")
		r.refused("already-tallied", "submit", ticket, "--reviewer", "team-panel", "--text-file", r.file("more words here for the panel to read later"))
	})
	t.Run("a counting seat's words alone are not a vote, and it may still submit", func(t *testing.T) {
		t.Parallel()
		r := withSeats(t, "", countingSeat())
		r.start()
		words(r, "house-rules", "Could not produce the format, but the change follows our house rules in every file I read.")
		r.cast()
		has(t, r.refused("votes-missing", "tally", ticket), "house-rules (it gave only plain words)")
		r.vote("house-rules")
		vote := r.readJSON(filepath.Join(r.round, "votes", "house-rules.json"))
		eq(t, len(vote["findings"].([]any)), 1, "the words are kept beside the findings")
		r.refused("already-voted", "submit", ticket, "--reviewer", "house-rules", "--findings", r.file(findings()))
		eq(t, r.tally()["outcome"].(string), "APPROVED", "outcome")
	})
	t.Run("MACH's own seats write findings", func(t *testing.T) {
		t.Parallel()
		r := withSeats(t, "", advisorySeat())
		r.start()
		has(t, r.refused("text-not-for-this-seat", "submit", ticket, "--reviewer", "product", "--text-file", r.file("plain words instead of findings please")),
			"submits it without --text-file")
		r.refused("text-empty", "submit", ticket, "--reviewer", "team-panel", "--text-file", r.file("too short"))
		r.refused("not-a-seat", "submit", ticket, "--reviewer", "other-seat", "--text-file", r.file("plain words from a seat nobody seated here"))
	})
}

func TestTheSeatNamesMatchTheSettingsList(t *testing.T) {
	for _, name := range config.MachSeats {
		if _, ok := Roles[name]; !ok {
			t.Errorf("%s is not one of review's roles", name)
		}
	}
	if len(config.MachSeats) != len(Roles) {
		t.Error("config.MachSeats and review.Roles differ")
	}
	if !slices.Contains(config.MachSeats, "general") {
		t.Error("general is MACH's")
	}
}

func TestInALaterRoundTheProjectsSeatIsHeldToTheSameDelta(t *testing.T) {
	t.Parallel()
	r := withSeats(t, "", advisorySeat())
	r.start()
	r.cast("architecture", "security")
	r.vote("team-panel", blocker(map[string]any{"file": "tests/test_invite.py", "line": 1}))
	eq(t, r.tally()["outcome"].(string), "REJECTED", "round 1")
	r.commitInWork(map[string]string{"README.md": "# Sample\n\nAddresses are validated.\n"})
	r.edit("build-report.json", map[string]any{"review_loop": 1})
	r.edit("build.json", map[string]any{"loop": 1})
	r.reverify()
	r.round = filepath.Join(r.cell, "review", "round-2")
	s := r.start()
	has(t, s["prompts"].(map[string]any)["team-panel"].(string), "Review packet: "+filepath.Join(r.round, "packet.json"))
	delta := r.packet()["delta"].(map[string]any)
	eq(t, strings.Join(func() []string {
		var out []string
		for _, f := range delta["earlier_blocker_files"].([]any) {
			out = append(out, f.(string))
		}
		return out
	}(), ","), "app/invite.py", "an advisory blocker opens no file to blockers")
	has(t, r.bad("findings-invalid", "team-panel", findings(blocker(map[string]any{"file": "tests/test_invite.py", "line": 1}))),
		"did not change since the previous round and had no blocker then")
	eq(t, r.vote("team-panel", blocker(map[string]any{"file": "README.md", "line": 1}))["vote"].(string), "REJECT", "a blocker in what changed")
}
