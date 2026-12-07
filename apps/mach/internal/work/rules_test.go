package work

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/config"
	"mach/internal/store"
)

// From tests/test_lifecycle.py.

func startedTicket(t *testing.T, stage Stage) (*Ticket, func(time.Duration)) {
	t.Helper()
	p := project(t)
	tk := ticket(t, p, "LOCAL-001")
	p.Write(".factory/worktrees/LOCAL-001/cell.json", `{"ticket_id": "LOCAL-001", "stage": "`+string(stage)+`", "contracts": []}`)
	clock := fixedNow
	tk.Env.Now = func() time.Time { return clock }
	return tk, func(d time.Duration) { clock = clock.Add(d) }
}

func TestLifecycleVisitsAndRounds(t *testing.T) {
	t.Parallel()
	tk, _ := startedTicket(t, Interview)
	log := tk.Log()
	log.Enter("groom", map[string]any{"stage": Interview})
	log.Enter("groom", map[string]any{"stage": Interview}) // resuming grooming is the same visit
	log.Exit("groom", map[string]any{"outcome": "spec-ready"})
	code := "plan-invalid"
	log.Gate("plan", "plan.check", "refuse", &code, false, nil) // a refusal at the door belongs to the visit it would open
	log.Record(Entered, "plan", nil)
	log.Record(Entered, "plan", nil) // restarted without an exit: said
	store.Write(tk.Path("build.json"), map[string]any{"loop": 2})
	log.Record(Entered, "build", nil)
	got := events(t, tk)
	visits := []string{}
	for _, e := range got {
		visits = append(visits, e.Visit)
	}
	want := []string{"groom#1", "groom#1", "plan#1", "plan#1", "plan#2", "build#1"}
	if strings.Join(visits, " ") != strings.Join(want, " ") {
		t.Errorf("visits %v", visits)
	}
	if got[4].Data["unclosed_visit"] != "plan#1" {
		t.Errorf("the restarted visit: %v", got[4].Data)
	}
	if got[5].Round == nil || *got[5].Round != 3 || got[0].Round != nil {
		t.Errorf("rounds: build %v, groom %v", got[5].Round, got[0].Round)
	}
	for i, e := range got {
		if e.Seq == nil || *e.Seq != i+1 || e.At != "2026-12-04T09:00:00.000Z" || e.TicketID != "LOCAL-001" {
			t.Errorf("record %d: %+v", i, e)
		}
	}
}

func TestLifecycleExecutionIDAndSafeData(t *testing.T) {
	t.Parallel()
	tk, _ := startedTicket(t, Building)
	tk.Env.Getenv = func(string) string { return "not-an-id" }
	tk.Log().Record(GateEvaluated, "build", map[string]any{"path": "/etc/passwd", "text": "two\nlines", "Bad Key": 1, "long": strings.Repeat("x", 200),
		"nested": map[string]any{"a": map[string]any{"b": map[string]any{"c": 1}}}, "list": []string{"a"}})
	tk.Env.Getenv = func(string) string { return "x0123456789ab" }
	tk.Log().Record(GateEvaluated, "build", nil)
	got := events(t, tk)
	if got[0].ExecutionID != nil || got[1].ExecutionID == nil || *got[1].ExecutionID != "x0123456789ab" {
		t.Errorf("execution ids %v %v", got[0].ExecutionID, got[1].ExecutionID)
	}
	d := got[0].Data
	if d["path"] != nil || d["text"] != nil || len(d["long"].(string)) != 120 {
		t.Errorf("safe: %v", d)
	}
	if _, ok := d["Bad Key"]; ok {
		t.Error("a key that is not a plain name is kept")
	}
	if inner := d["nested"].(map[string]any)["a"].(map[string]any); inner["b"] != nil {
		t.Errorf("deeper than three is kept: %v", inner)
	}
}

func TestLifecycleTornLineAndNoTicket(t *testing.T) {
	t.Parallel()
	tk, _ := startedTicket(t, Building)
	tk.Log().Record(Entered, "build", nil)
	f, _ := os.OpenFile(tk.Path(LogFile), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`{"v": 1, "seq": 2, "typ`)
	f.Close()
	tk.Log().Record(Exited, "build", nil)
	got := events(t, tk)
	if len(got) != 2 || *got[1].Seq != 2 {
		t.Errorf("after a torn line: %+v", got)
	}
	raw, _ := os.ReadFile(tk.Path(LogFile))
	if lines := strings.Split(strings.TrimSpace(string(raw)), "\n"); len(lines) != 3 {
		t.Errorf("the torn line was extended: %q", raw)
	}
	// Never creates a ticket's folder, never fails.
	none := &Log{Dir: tk.Path("..", "LOCAL-404")}
	none.Record(Entered, "build", nil)
	if exists(tk.Path("..", "LOCAL-404")) {
		t.Error("a ticket's folder was made")
	}
	tk.Log().Record("made.up", "build", nil)
	if len(events(t, tk)) != 2 {
		t.Error("an unknown record was written")
	}
}

func TestLifecycleConcurrentAppendsGetUniqueSeq(t *testing.T) {
	t.Parallel()
	tk, _ := startedTicket(t, Building)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); tk.Log().Record(GateEvaluated, "build", nil) }()
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, e := range events(t, tk) {
		if e.Seq != nil {
			if seen[*e.Seq] {
				t.Errorf("seq %d twice", *e.Seq)
			}
			seen[*e.Seq] = true
		}
	}
	if len(events(t, tk)) != 20 {
		t.Errorf("%d records", len(events(t, tk)))
	}
}

func TestLifecycleClosingExitsOpenVisits(t *testing.T) {
	t.Parallel()
	tk, _ := startedTicket(t, Building)
	tk.Log().Enter("build", nil)
	out := tk.Log().Closing("abandoned", []ClosingEvent{{"cleanup.completed", "cleanup", map[string]any{"outcome": "abandoned"}}})
	got := parseEvents(out)
	if len(got) != 3 || got[1].Type != Exited || got[1].Data["closed_by"] != "cleanup" || got[2].Type != "cleanup.completed" {
		t.Errorf("%+v", got)
	}
	if len(events(t, tk)) != 1 {
		t.Error("Closing wrote to the ticket's folder")
	}
}

// From tests/test_mach_claim.py.

func TestClaimFreshnessAndTakeOver(t *testing.T) {
	t.Parallel()
	tk, advance := startedTicket(t, SpecReady)
	a, b := NewHolder(), NewHolder()
	if !ValidHolder(a) || len(a) != 32 || a == b {
		t.Fatalf("holders %s %s", a, b)
	}
	got, err := tk.Take("plan", a, 90, false)
	if err != nil || got.Claim == nil || got.Claim.Stage != "spec-ready" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, _ := tk.Take("plan", b, 90, false); got.Refused == nil || got.Refused.Holder != a {
		t.Error("another holder's fresh claim does not refuse")
	}
	advance(10 * time.Minute)
	renewed, _ := tk.Take("plan", a, 90, false)
	if renewed.Claim.At != got.Claim.At || renewed.Claim.RenewedAt == got.Claim.RenewedAt {
		t.Errorf("not renewed: %+v", renewed.Claim)
	}
	if tk.CurrentClaim(90) == nil {
		t.Error("a renewed claim is stale")
	}
	advance(100 * time.Minute)
	if tk.CurrentClaim(90) != nil {
		t.Error("an old claim is fresh")
	}
	taken, _ := tk.Take("plan", b, 90, false)
	if taken.Claim == nil || taken.Replaced != nil {
		t.Error("a stale claim stops a new one")
	}
	over, _ := tk.Take("plan", a, 90, true)
	if over.Replaced == nil || over.Replaced.Holder != b {
		t.Fatalf("take over: %+v", over)
	}
	if err := tk.Displace([]string{b}, "plan", "", "", a); err != nil {
		t.Fatal(err)
	}
	if stop := tk.StationStop(b, true, 90); !strings.Contains(stop, "taken over by a person") {
		t.Errorf("a displaced holder goes on: %q", stop)
	}
	if tk.StationStop(a, true, 90) != "" {
		t.Error("the person's own holder is stopped")
	}
	if stop := tk.StationStop("", true, 90); !strings.Contains(stop, "names no holder") {
		t.Errorf("a holderless change during a take-over: %q", stop)
	}
	if tk.StationStop("", false, 90) != "" {
		t.Error("a holderless read is stopped")
	}
	// A new stage makes the claim stale.
	tk.Update(func(c *Cell) error { c.Stage = Planned; return nil })
	if tk.CurrentClaim(90) != nil {
		t.Error("a claim survives a new stage")
	}
	// Malformed claims count for nothing; unusable steps and holders are refused.
	os.WriteFile(tk.Path("claim.json"), []byte(`{"step": "dance", "stage": "planned", "holder": "zz", "at": "x"}`), 0o644)
	if tk.ReadClaim() != nil {
		t.Error("a malformed claim counts")
	}
	if _, err := tk.Take("dance", a, 90, false); err == nil {
		t.Error("an unusable step")
	}
	if _, err := tk.Take("plan", "ZZ", 90, false); err == nil {
		t.Error("an unusable holder")
	}
}

func TestClaimMinutesFromSettings(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	if ClaimMinutes(cfg) != 90 {
		t.Error("default")
	}
	cfg.Factory.ClaimMinutes = 15
	if ClaimMinutes(cfg) != 15 {
		t.Error("15")
	}
	cfg.Factory.ClaimMinutes = 0
	if ClaimMinutes(cfg) != 90 {
		t.Error("0 is not used")
	}
}

func TestClaimWatchRecordsCommitsOutsideTheStations(t *testing.T) {
	t.Parallel()
	p := project(t)
	groom(t, p)
	tk := ticket(t, p, "LOCAL-001")
	repo := tk.Path("repo")
	head := HeadOf(ctx0, repo)
	store.Write(tk.Path("build.json"), map[string]any{"loop": 1, "tasks": []any{}})
	if err := tk.Displace([]string{NewHolder()}, "build", "", head, ""); err != nil {
		t.Fatal(err)
	}
	p.GitIn(repo, "commit", "--allow-empty", "-q", "-m", "by hand")
	said := tk.Watch(ctx0)
	if !strings.Contains(said, "1 commit(s) were made on this branch outside MACH's stations") {
		t.Errorf("%q", said)
	}
	if tk.Watch(ctx0) != "" {
		t.Error("said twice")
	}
	var b struct {
		Deviations []map[string]any `json:"deviations"`
	}
	store.Read(tk.Path("build.json"), &b)
	if len(b.Deviations) != 1 || b.Deviations[0]["type"] != "commits-outside-stations" || b.Deviations[0]["loop"] != float64(1) {
		t.Errorf("deviations %v", b.Deviations)
	}
	// A station's own commit is never warned about.
	p.GitIn(repo, "commit", "--allow-empty", "-q", "-m", "a station's")
	tk.AfterStation(ctx0)
	if tk.Watch(ctx0) != "" {
		t.Error("a station's commit was warned about")
	}
}

func TestSetAsideKeepsUncommittedFiles(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Write("notes.txt", "draft\n")
	p.Write("README.md", "changed\n")
	saved, err := SetAside(ctx0, p.Dir, "refs/mach/takeover/x", "kept")
	if err != nil || saved == nil || len(saved.Paths) != 2 {
		t.Fatalf("%+v %v", saved, err)
	}
	if p.Exists("notes.txt") || p.Read("README.md") != "# A scratch project\n" {
		t.Error("the files were not put back")
	}
	p.Git("checkout", "refs/mach/takeover/x", "--", "notes.txt")
	if p.Read("notes.txt") != "draft\n" {
		t.Error("the file does not come back")
	}
	p.Git("rm", "-q", "--cached", "notes.txt")
	os.Remove(p.Path("notes.txt"))
	if again, _ := SetAside(ctx0, p.Dir, "refs/mach/takeover/y", "kept"); again != nil {
		t.Error("a clean checkout was saved")
	}
}

// From tests/test_carry_on.py.

func carryOnTicket(t *testing.T, stage Stage, loop int) (*Ticket, *config.Config) {
	t.Helper()
	tk, _ := startedTicket(t, stage)
	store.Write(tk.Path("build.json"), map[string]any{"loop": loop, "tasks": []any{map[string]any{"id": "T01"}}})
	findings := tk.Path("review", "round-3", "findings.md")
	store.WriteFile(findings, []byte("# Findings\n"), 0o644)
	store.Write(tk.Path("review", "decision.json"), map[string]any{"outcome": "ESCALATE", "round": loop + 1, "findings": findings})
	return tk, config.Default()
}

func TestCarryOnGivesOneMoreRoundEveryTime(t *testing.T) {
	t.Parallel()
	tk, cfg := carryOnTicket(t, Blocked, 2)
	done, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith"})
	if err != nil {
		t.Fatal(err)
	}
	if done.Round != 4 || done.MaxRounds != 4 || done.Findings == nil || !strings.HasSuffix(*done.Findings, "findings.md") || done.Guidance != nil {
		t.Errorf("%+v", done)
	}
	// Stopped again at its new last round: a person is never out of rounds.
	tk.Update(func(c *Cell) error { c.Stage = Blocked; return nil })
	store.Write(tk.Path("build.json"), map[string]any{"loop": 3, "tasks": []any{map[string]any{"id": "T01"}}})
	again, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith"})
	if err != nil || again.RoundNumber != 5 || again.MaxRounds != 5 {
		t.Errorf("%+v %v", again, err)
	}
	if a := tk.Allowance(); len(a.CarriedOn) != 2 || a.ExtraRounds != 2 {
		t.Errorf("%+v", a)
	}
}

func TestCarryOnIsRefusedWhereNothingStoppedOrUnattended(t *testing.T) {
	t.Parallel()
	tk, cfg := carryOnTicket(t, Building, 1)
	if _, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith"}); err == nil || !strings.Contains(err.Error(), "no finished build to carry on yet") {
		t.Errorf("%v", err)
	}
	tk.Update(func(c *Cell) error { c.Stage = Blocked; return nil })
	tk.Env.Getenv = func(string) string { return "x0123456789ab" }
	if _, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith"}); err == nil || !strings.Contains(err.Error(), "supervised") {
		t.Errorf("%v", err)
	}
	tk.Env.Getenv = func(string) string { return "" }
	os.Remove(tk.Path("build.json"))
	if _, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith"}); err == nil || !strings.Contains(err.Error(), "build record") {
		t.Errorf("%v", err)
	}
}

func TestStartAfreshResetsTheCount(t *testing.T) {
	t.Parallel()
	// Mid-rounds: the count starts again from the round under way; the stage is not touched.
	tk, cfg := carryOnTicket(t, Building, 2)
	os.Remove(tk.Path("review", "decision.json"))
	done := tk.StartAfresh(cfg, "Dana Smith", "terminal", "ticket")
	if done == nil || done.Status != "RESET" || done.Round != 1 || done.RoundNumber != 3 {
		t.Fatalf("%+v", done)
	}
	if cellOf(t, tk).Stage != Building || tk.Allowance().RoundsBase != 2 {
		t.Error("the stage was touched, or the base not set")
	}
	if tk.StartAfresh(cfg, "Dana Smith", "terminal", "ticket") != nil {
		t.Error("a fresh count was reset again")
	}
	// Stopped for its rounds: carried on with a fresh set.
	stopped, cfg := carryOnTicket(t, Blocked, 2)
	fresh := stopped.StartAfresh(cfg, "Dana Smith", "terminal", "factory")
	if fresh == nil || fresh.Round != 1 || cellOf(t, stopped).Stage != Built {
		t.Errorf("%+v", fresh)
	}
	if c := stopped.Allowance().CarriedOn[0]; c.Who() != "MACH gave this ticket a fresh set of rounds when Dana Smith started the Factory" {
		t.Errorf("%q", c.Who())
	}
	// A stop that is not about rounds, and a supervised start, change nothing.
	odd, cfg := carryOnTicket(t, Stage("needs-a-person"), 2)
	if odd.StartAfresh(cfg, "Dana Smith", "", "") != nil {
		t.Error("a stop not about rounds was reset")
	}
}

func TestAllowanceFromBeforeRoundsJSON(t *testing.T) {
	t.Parallel()
	tk, _ := startedTicket(t, Built)
	tk.Update(func(c *Cell) error { return c.SetExtra("rounds_base", 2) })
	if tk.Allowance().RoundsBase != 2 {
		t.Error("cell.json's keys are not read")
	}
	a := Allowance{RoundsBase: 1, ExtraRounds: 2}
	cfg := config.Default()
	if a.Limit(cfg) != 5 || a.Last(cfg) != 6 || a.Used(3) != 3 {
		t.Errorf("%d %d %d", a.Limit(cfg), a.Last(cfg), a.Used(3))
	}
}

func TestGrantMarksASendBack(t *testing.T) {
	t.Parallel()
	tk, cfg := carryOnTicket(t, Verified, 2)
	done, err := tk.Grant(cfg, "Dana Smith", "floor", "Fix the queue.", "person", "", 3)
	if err != nil || done.Granted != 1 || cellOf(t, tk).Stage != Verified {
		t.Fatalf("%+v %v", done, err)
	}
	if c := tk.Allowance().CarriedOn[0]; !c.SentBack || !strings.Contains(c.Who(), "sent it back") {
		t.Errorf("%+v", c)
	}
}

// From tests/test_audit_state.py (JudgeTest).

func TestAuditJudge(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	gold := &AuditReport{Timestamp: "2026-12-01T00:00:00+00:00", Head: Str("aaa"), ReadinessTier: Str("Gold")}
	if s := JudgeAudit(gold, "bbb", nil, 30, now); s.State != "ok" || s.Note == "" {
		t.Errorf("gold after main moved: %+v", s)
	}
	old := *gold
	old.Timestamp = "2026-10-01T00:00:00+00:00"
	if s := JudgeAudit(&old, "aaa", nil, 30, now); s.Why != "too-old" || !strings.Contains(s.Reason, "64 days ago") {
		t.Errorf("%+v", s)
	}
	due := &AuditDue{At: "2026-12-02T00:00:00+00:00", TicketID: "LOCAL-001"}
	if s := JudgeAudit(gold, "aaa", due, 30, now); s.Why != "baseline-failed" || !strings.Contains(s.Reason, "LOCAL-001") {
		t.Errorf("%+v", s)
	}
	bronze := &AuditReport{Timestamp: gold.Timestamp, Head: Str("aaa"), ReadinessTier: Str("Bronze")}
	if s := JudgeAudit(bronze, "bbb", nil, 30, now); s.Why != "bronze-moved" {
		t.Errorf("%+v", s)
	}
	if s := JudgeAudit(bronze, "aaa", nil, 30, now); s.State != "bronze" {
		t.Errorf("%+v", s)
	}
	if s := JudgeAudit(nil, "aaa", nil, 30, now); s.State != "missing" {
		t.Errorf("%+v", s)
	}
	cfg := config.Default()
	cfg.Build.RequireAudit = false
	if s := Audit(ctx0, t.TempDir(), cfg, now); s.State != "off" {
		t.Errorf("%+v", s)
	}
	cfg.Audit.MaxAgeDays = 7
	if MaxAgeDays(cfg) != 7 {
		t.Error("max_age_days")
	}
}
