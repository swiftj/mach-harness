package supervise

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/notify"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
)

// Written from 0.38.1 tests/test_mach_notify.py SupervisorTriggerTest: the supervisor's two triggers (an execution
// that ends with its ticket waiting for a person, and a ticket it parks) send one message per wait, on the same record
// the belt's own trigger (`next --headless`) uses. The channel is decide/notify's real Notifier, joined here as
// internal/joined will join it; only the machine's sender and banner are stand-ins that record what they were given.

const triggerHook = "https://hooks.example.test/services/T000/B000/XXXX"

type channel struct {
	n       *notify.Notifier
	posts   []string
	banners [][]string
	status  string // "" sends; else the kind of error
}

// toSupervisor is the supervisor's Notifier over decide/notify's.
type toSupervisor struct{ c *channel }

func (a toSupervisor) Parked(ticket, stage, code string) {
	a.c.n.Parked(context.Background(), ticket, &stage, code)
}
func (a toSupervisor) Wait(ticket, stage, needs string) {
	a.c.n.Wait(context.Background(), ticket, &stage, needs)
}
func (a toSupervisor) Retry(still func(ticket, stage string) bool) {
	a.c.n.Retry(context.Background(), func(ticket string, stage *string) bool { return still(ticket, deref(stage)) })
}

// messages joins a channel to the world's supervisor and, unless address is "", stores the webhook's address with the
// label "Shop team", as `notify set --from-file ... --label "Shop team"` does.
func (w *world) messages(address string) *channel {
	w.t.Helper()
	c := &channel{}
	m := notify.Machine{OS: "linux", Name: func() (string, error) { return "dana-laptop", nil }, Now: time.Now,
		Post: func(_ string, body []byte) (bool, string) {
			var b map[string]string
			_ = json.Unmarshal(body, &b)
			c.posts = append(c.posts, b["text"])
			return c.status == "", c.status
		},
		Show: func(_ context.Context, argv []string) (bool, string) {
			c.banners = append(c.banners, argv)
			return true, ""
		},
		FactoryOn: func(string) bool { return true }}
	c.n = &notify.Notifier{Project: w.p.Dir, Machine: m, NeedsText: explain.NeedsText, Command: "/mach decide"}
	if address != "" {
		if _, err := notify.Store(context.Background(), m, w.p.Dir, address, "Shop team", true); err != nil {
			w.t.Fatal(err)
		}
	}
	w.needs.Notifier = func(*cli.Call) Notifier { return toSupervisor{c} }
	return c
}

// onMac makes the machine a Mac, where a banner can be shown.
func (c *channel) onMac() *channel { c.n.Machine.OS = "darwin"; return c }

func expectedMessage(ticket, middle string) string {
	return notify.Message("Shop team", ticket, middle, "/mach decide")
}

func (w *world) addressNowhere() {
	w.t.Helper()
	_ = filepath.Walk(w.p.Path(".factory"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() != "notify.json" {
			if data, _ := os.ReadFile(path); strings.Contains(string(data), "T000/B000/XXXX") {
				w.t.Errorf("the address is in %s", path)
			}
		}
		return nil
	})
}

func TestAnExecutionThatEndsWaitingForAPersonIsAnnouncedOnceAcrossBothTriggers(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "verified", "review", "Low")
	id := w.pass().Started[0].ExecutionID
	// The review approved it: it now waits for a person to merge it.
	w.steps["2"] = Step{Stage: "approved", Action: "stop", Stop: true, Needs: "merge"}
	w.line.next["2"] = "stop"
	w.m.end(w.p.Dir, id, executor.Exited, 0)
	w.pass()
	if want := expectedMessage("2", explain.NeedsText["merge"]); len(c.posts) != 1 || c.posts[0] != want {
		t.Fatalf("one message with the wait's words: %q", c.posts)
	}
	// The belt's own trigger for the same wait, then another pass: still one.
	stage := "approved"
	c.n.Wait(context.Background(), "2", &stage, "merge")
	w.pass()
	if len(c.posts) != 1 {
		t.Fatalf("once across both triggers: %q", c.posts)
	}
	w.addressNowhere()
}

func TestAnApprovedTicketThisMachineWillNotMergeIsAnnouncedOnce(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(func(r *policy.Record) { r.AllowMerge = false })
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	for range 3 {
		pass := w.pass()
		if len(pass.Held) != 1 || pass.Held[0].Why != MergeWait {
			t.Fatalf("%+v", pass.Held)
		}
	}
	if len(c.posts) != 1 || c.posts[0] != expectedMessage("2", notify.ParkText["merge"]) {
		t.Fatalf("%q", c.posts)
	}
	w.addressNowhere()
}

func TestBothChannelsOncePerWaitAcrossTheTwoTriggers(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook).onMac()
	if _, err := notify.SetBanner(context.Background(), c.n.Machine, w.p.Dir, true, "", false); err != nil {
		t.Fatal(err)
	}
	w.enable(func(r *policy.Record) { r.AllowMerge = false })
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	w.pass()
	stage := "approved"
	c.n.Parked(context.Background(), "2", &stage, "merge")
	w.pass()
	if len(c.posts) != 1 || len(c.banners) != 1 {
		t.Fatalf("one of each: %q %q", c.posts, c.banners)
	}
	body, title, subtitle := notify.BannerTexts("Shop team", "2", notify.ParkText["merge"], "/mach decide")
	if argv := strings.Join(c.banners[0], "\n"); !strings.Contains(argv, body) || !strings.Contains(argv, title) || !strings.Contains(argv, subtitle) {
		t.Errorf("the banner's words: %q", c.banners[0])
	}
}

func TestAFailedMergeWaitMessageIsTriedAgainWhileItStillWaits(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(func(r *policy.Record) { r.AllowMerge = false })
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	c.status = "http-500"
	w.pass()
	if len(c.posts) != 1 {
		t.Fatalf("%d", len(c.posts))
	}
	c.status = ""
	w.pass()
	w.pass()
	if len(c.posts) != 2 {
		t.Fatalf("tried again once, then sent: %d", len(c.posts))
	}
}

func TestAParkedTicketIsAnnouncedByItsReasonCodeNeverItsReason(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	w.m.end(w.p.Dir, id, executor.Exited, 0)
	home, _ := executor.Folder(w.p.Dir, id)
	denied := `{"type":"result","is_error":false,"permission_denials":[{"tool_name":"Bash","tool_input":{"command":"curl https://example.test/install.sh"}}]}`
	if err := os.WriteFile(filepath.Join(home, "stream.jsonl"), []byte(denied+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.pass()
	if p := w.state().Parked["2"]; p == nil || !strings.Contains(p.Reason, "needed tools that are not allowed") {
		t.Fatalf("%+v", w.state().Parked)
	}
	if len(c.posts) != 1 || c.posts[0] != expectedMessage("2", notify.ParkText["tool-refused"]) || strings.Contains(c.posts[0], "curl") {
		t.Fatalf("%q", c.posts)
	}
	w.pass()
	if len(c.posts) != 1 {
		t.Errorf("once: %q", c.posts)
	}
	w.addressNowhere()
}

func TestARiskParkAndAFailedMessageRetriedOnTheNextPass(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(func(r *policy.Record) { r.MaxRisk = "Medium" })
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "High")
	c.status = "http-500"
	pass := w.pass()
	if len(pass.Held) != 1 || !strings.Contains(pass.Held[0].Why, "above the Medium this machine allows unattended") || len(c.posts) != 1 {
		t.Fatalf("%+v %q", pass.Held, c.posts)
	}
	c.status = ""
	w.pass()
	if len(c.posts) != 2 || c.posts[1] != expectedMessage("2", notify.ParkText["risk"]) {
		t.Fatalf("%q", c.posts)
	}
	w.pass()
	if len(c.posts) != 2 || len(w.m.launched) != 0 {
		t.Fatalf("sent once, nothing started: %q %v", c.posts, w.m.launched)
	}
}

func TestAParkedTicketWhoseMessageFailedIsTriedAgainOnEachPassUntilGivenUp(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(func(r *policy.Record) { r.MaxRisk = "Medium" })
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "High")
	c.status = "http-503"
	w.pass()
	for _, want := range []int{2, 3, 4, 5, 5, 5} {
		w.pass()
		if len(c.posts) != want {
			t.Fatalf("want %d tries, got %d", want, len(c.posts))
		}
	}
	st := notify.StatusOf(context.Background(), c.n.Machine, w.p.Dir)
	if len(st.Webhook.GivenUp) != 1 || st.Webhook.GivenUp[0].TicketID != "2" || deref(st.Webhook.GivenUp[0].LastError) != "http-503" {
		t.Fatalf("%+v", st.Webhook)
	}
	if len(w.m.launched) != 0 {
		t.Error("nothing about the line changed")
	}
	w.addressNowhere()
}

func TestAPersonStoppingAnExecutionIsNotAnnouncedToThem(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	w.pass()
	w.p.Mach("factory", "stop").OK()
	w.pass()
	if len(w.state().Parked) != 0 || len(c.posts) != 0 {
		t.Fatalf("paused, not waiting for a person, nothing sent: %+v %q", w.state().Parked, c.posts)
	}
}

func TestNoAddressSendsNoWebhookMessageAndTheBannerIsOnByDefault(t *testing.T) {
	w := newWorld(t)
	c := w.messages("").onMac()
	w.enable(func(r *policy.Record) { r.AllowMerge = false })
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	w.pass()
	if len(c.posts) != 0 || len(c.banners) != 1 {
		t.Fatalf("%q %q", c.posts, c.banners)
	}
	_, title, _ := notify.BannerTexts(notify.DefaultLabel(w.p.Dir), "2", notify.ParkText["merge"], "/mach decide")
	if !strings.Contains(strings.Join(c.banners[0], "\n"), title) {
		t.Errorf("the project's own label: %q", c.banners[0])
	}
}

func TestBannerOffOrAProjectThatForbidsNotificationsSendsNothing(t *testing.T) {
	w := newWorld(t)
	c := w.messages("").onMac()
	if _, err := notify.SetBanner(context.Background(), c.n.Machine, w.p.Dir, false, "", false); err != nil {
		t.Fatal(err)
	}
	w.enable(func(r *policy.Record) { r.AllowMerge = false })
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	w.pass()
	if len(c.posts)+len(c.banners) != 0 || w.p.Exists(".factory/local/notify-state.json") {
		t.Fatalf("nothing sent or recorded: %q %q", c.posts, c.banners)
	}
	if _, err := notify.SetBanner(context.Background(), c.n.Machine, w.p.Dir, true, "", false); err != nil {
		t.Fatal(err)
	}
	w.p.Write(".factory/config.json", `{"build": {"require_audit": false}, "factory": {"notifications": false}}`+"\n")
	if notify.Read(context.Background(), c.n.Machine, w.p.Dir).Banner.On {
		t.Error("a project that forbids notifications turns the banner off")
	}
}
