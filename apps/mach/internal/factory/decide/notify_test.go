package decide

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/notify"
)

// Written from 0.38.1 tests/test_mach_notify.py: one message when unattended work waits for a person. Nothing reaches
// a real host or runs osascript: the machine's sender and banner are stand-ins that record what they were given.

const (
	hookURL = "https://hooks.example.test/services/T000/B000/XXXX"
	secret  = "T000/B000/XXXX"
)

type sent struct {
	posts   []map[string]string
	banners [][]string
	status  string // "" sends; else the kind of error
	factory bool
}

func newNotify(t *testing.T) (*fx, *sent) {
	f := newFx(t)
	s := &sent{}
	f.n.Machine = &notify.Machine{OS: "darwin", Name: func() (string, error) { return "dana-laptop", nil },
		Post: func(url string, body []byte) (bool, string) {
			var b map[string]string
			_ = json.Unmarshal(body, &b)
			s.posts = append(s.posts, b)
			return s.status == "", s.status
		},
		Show: func(_ context.Context, argv []string) (bool, string) {
			s.banners = append(s.banners, argv)
			return true, ""
		},
		FactoryOn: func(string) bool { return s.factory }}
	f.rebuild()
	return f, s
}

func (f *fx) addressFile(text string) string {
	path := filepath.Join(f.t.TempDir(), "hook.txt")
	os.WriteFile(path, []byte(text), 0o644)
	return path
}

func (f *fx) noAddressAnywhere(outputs ...string) {
	f.t.Helper()
	for _, o := range outputs {
		if strings.Contains(o, secret) {
			f.t.Errorf("the address was shown: %s", o)
		}
	}
	_ = filepath.Walk(f.p.Path(".factory"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Base(path) != "notify.json" {
			if data, _ := os.ReadFile(path); strings.Contains(string(data), secret) {
				f.t.Errorf("the address is in %s", path)
			}
		}
		return nil
	})
}

func TestSetFromAFileStoresItPrivatelyAndSendsNothing(t *testing.T) {
	f, s := newNotify(t)
	f.p.Write(".gitignore", ".factory/local/\n")
	ran := f.p.Mach("notify", "set", "--from-file", f.addressFile(hookURL+"\n")).OK()
	var r notify.Stored
	ran.Into(&r)
	if !r.Stored || r.Host != "hooks.example.test" || r.Label != "project" || r.Sent {
		t.Errorf("%+v", r)
	}
	var stored notify.Setting
	data, _ := os.ReadFile(f.p.Path(".factory/local/notify.json"))
	json.Unmarshal(data, &stored)
	if stored.Version != 1 || explain.Val(stored.URL) != hookURL || stored.Machine != "dana-laptop" || stored.ProjectRoot != f.p.Dir {
		t.Errorf("%+v", stored)
	}
	info, _ := os.Stat(f.p.Path(".factory/local/notify.json"))
	folder, _ := os.Stat(f.p.Path(".factory/local"))
	if info.Mode().Perm() != 0o600 || folder.Mode().Perm() != 0o700 || len(s.posts) != 0 {
		t.Errorf("%v %v", info.Mode(), folder.Mode())
	}
	var st notify.Status
	f.p.Mach("notify", "status").OK().Into(&st)
	if !st.On || explain.Val(st.Webhook.Host) != "hooks.example.test" || st.Banner.On || explain.Val(st.Banner.WhyOff) != notify.NotYet {
		t.Errorf("%+v", st)
	}
	f.noAddressAnywhere(ran.Stdout, ran.Stderr)
}

func TestRefusedAddressesStoreNothingAndNeverRepeatTheAddress(t *testing.T) {
	f, _ := newNotify(t)
	for address, why := range map[string]string{
		"http://hooks.example.test/services/T000/B000/XXXX":          "must start with https://",
		"https://user:pw@hooks.example.test/services/T000/B000/XXXX": "user name or password",
		"https:///services/T000/B000/XXXX":                           "must name a host",
		hookURL + "/" + strings.Repeat("a", 2048):                    "longer than 2048",
		hookURL + " two": "printable characters",
	} {
		msg := f.refusedCode("notify-refused", "notify", "set", "--from-file", f.addressFile(address+"\n"))
		if !strings.Contains(msg, why) || strings.Contains(msg, secret) {
			t.Errorf("%s: %s", why, msg)
		}
	}
	for _, text := range []string{"", "\n\n", hookURL + "\n" + hookURL + "\n"} {
		if msg := f.refusedCode("notify-refused", "notify", "set", "--from-file", f.addressFile(text)); !strings.Contains(msg, "one line and nothing else") {
			t.Error(msg)
		}
	}
	f.p.Env["EMPTY_HOOK"] = ""
	if msg := f.refusedCode("notify-refused", "notify", "set", "--from-env", "EMPTY_HOOK"); !strings.Contains(msg, "not set, or is empty") {
		t.Error(msg)
	}
	for _, argv := range [][]string{{"notify", "set", hookURL}, {"notify", hookURL}, {"notify", "set", "--url", hookURL}, {"notify", "set", "--from-env", hookURL},
		{"notify", "set", "--from-file", hookURL}, {"notify", "set"}} {
		ran := f.p.Mach(argv...)
		if ran.Code == 0 || strings.Contains(ran.Stdout+ran.Stderr, secret) || strings.Contains(ran.Stdout+ran.Stderr, "hooks.example.test") {
			t.Errorf("%v: %d %s %s", argv, ran.Code, ran.Stdout, ran.Stderr)
		}
	}
	if f.p.Exists(".factory/local/notify.json") {
		t.Error("something was stored")
	}
}

func TestSetRefusesWhenTheLocalFolderWouldBeCommitted(t *testing.T) {
	f, _ := newNotify(t)
	if msg := f.refusedCode("notify-refused", "notify", "set", "--from-file", f.addressFile(hookURL)); !strings.Contains(msg, "not ignored by Git") {
		t.Error(msg)
	}
	f.p.Write(".gitignore", ".factory/local/\n")
	f.p.Mach("notify", "set", "--from-file", f.addressFile(hookURL)).OK()
}

func TestOneMessagePerWaitWithTheExactWords(t *testing.T) {
	f, s := newNotify(t)
	f.p.Write(".gitignore", ".factory/local/\n")
	f.p.Mach("notify", "set", "--from-file", f.addressFile(hookURL), "--label", "Shop team").OK()
	n := f.n.Notifier(f.p.Dir)
	stage := explain.Ptr("awaiting-human")
	if r := n.Wait(context.Background(), "T-1", stage, "human-approval"); !r.Sent {
		t.Fatalf("%+v", r)
	}
	want := "MACH · Shop team: T-1 is waiting for a person.\n" + explain.NeedsText["human-approval"] + "\nIn Claude Code: /mach decide, or on the Factory Floor."
	if len(s.posts) != 1 || s.posts[0]["text"] != want {
		t.Errorf("%q", s.posts)
	}
	if r := n.Wait(context.Background(), "T-1", stage, "human-approval"); r.Sent || r.Why != "already sent or given up for this wait" {
		t.Errorf("once per wait: %+v", r)
	}
	if r := n.Wait(context.Background(), "T-1", explain.Ptr("blocked"), "person-to-take-over"); !r.Sent {
		t.Error("a new stage is a new wait")
	}
	for _, quiet := range []string{"parked", "dependency", "worker-in-cell", "taken-over", "nothing"} {
		if r := n.Wait(context.Background(), "T-2", stage, quiet); r.Sent {
			t.Errorf("%s: nobody has to act", quiet)
		}
	}
	if r := n.Parked(context.Background(), "P-1", stage, "anything else"); !r.Sent || !strings.Contains(s.posts[len(s.posts)-1]["text"], notify.ParkText["general"]) {
		t.Error("an unknown code says the general sentence")
	}
	f.noAddressAnywhere()
}

func TestAFailingChannelIsTriedAgainAndGivenUp(t *testing.T) {
	f, s := newNotify(t)
	f.p.Write(".gitignore", ".factory/local/\n")
	f.p.Mach("notify", "set", "--from-file", f.addressFile(hookURL)).OK()
	s.status = "http-500"
	n := f.n.Notifier(f.p.Dir)
	stage := explain.Ptr("approved")
	for i := 0; i < notify.MaxAttempts+2; i++ {
		n.Retry(context.Background(), func(string, *string) bool { return true })
		n.Wait(context.Background(), "T-1", stage, "merge")
	}
	if len(s.posts) != notify.MaxAttempts {
		t.Errorf("%d posts", len(s.posts))
	}
	var st notify.Status
	f.p.Mach("notify", "status").OK().Into(&st)
	if len(st.Webhook.GivenUp) != 1 || explain.Val(st.Webhook.GivenUp[0].LastError) != "http-500" {
		t.Errorf("%+v", st.Webhook)
	}
}

func TestTheSettingReadsAsOffWhenItCannotBeThisMachinesOwn(t *testing.T) {
	f, s := newNotify(t)
	f.p.Write(".gitignore", ".factory/local/\n")
	f.p.Mach("notify", "set", "--from-file", f.addressFile(hookURL)).OK()
	path := f.p.Path(".factory/local/notify.json")
	good, _ := os.ReadFile(path)
	off := func(why string) {
		t.Helper()
		var st notify.Status
		f.p.Mach("notify", "status").OK().Into(&st)
		if st.On || !strings.Contains(explain.Val(st.Webhook.WhyOff), why) {
			t.Errorf("%s: %+v", why, st.Webhook)
		}
		f.n.Notifier(f.p.Dir).Wait(context.Background(), "T-1", nil, "merge")
		if len(s.posts) != 0 {
			t.Errorf("%s: sent", why)
		}
	}
	os.Chmod(path, 0o644)
	off("other users")
	os.Chmod(path, 0o600)
	os.WriteFile(path, []byte("{not json"), 0o600)
	off("cannot be read")
	rewrite := func(field, value string) {
		var m map[string]any
		json.Unmarshal(good, &m)
		m[field] = value
		data, _ := json.Marshal(m)
		os.WriteFile(path, data, 0o600)
	}
	rewrite("machine", "someone-elses-laptop")
	off("another machine")
	rewrite("project_root", "/elsewhere/copy")
	off("different folder")
	rewrite("url", "http://hooks.example.test/x")
	off("not one MACH sends to")
	os.WriteFile(path, good, 0o600)
	f.config(map[string]any{"factory": map[string]any{"notifications": false}})
	var st notify.Status
	f.p.Mach("notify", "status").OK().Into(&st)
	if st.On || !st.Forbidden {
		t.Errorf("%+v", st)
	}
	f.refusedCode("notify-refused", "notify", "test")
}

func TestTheBannerIsAFixedScriptWithTheWordsAsArguments(t *testing.T) {
	f, s := newNotify(t)
	f.p.Write(".gitignore", ".factory/local/\n")
	f.p.Mach("notify", "banner", "on").OK()
	f.n.Notifier(f.p.Dir).Wait(context.Background(), "T-1", explain.Ptr("approved"), "merge")
	want := []string{"/usr/bin/osascript", "-e", "on run argv", "-e", "display notification (item 1 of argv) with title (item 2 of argv) subtitle (item 3 of argv)", "-e", "end run",
		explain.NeedsText["merge"] + "\nIn Claude Code: /mach decide, or on the Factory Floor.", "MACH · project", "T-1 is waiting for a person."}
	if len(s.banners) != 1 || !slices.Equal(s.banners[0], want) || len(s.posts) != 0 {
		t.Errorf("%q", s.banners)
	}
	// Off here, it stays off; with nothing stored it comes on once the Factory works here.
	f.p.Mach("notify", "banner", "off").OK()
	var r notify.Removed
	f.p.Mach("notify", "off").OK().Into(&r)
	if r.BannerStillOn {
		t.Error("the banner was turned off")
	}
	s.factory = true
	os.Remove(f.p.Path(".factory/local/notify.json"))
	var st notify.Status
	f.p.Mach("notify", "status").OK().Into(&st)
	if !st.Banner.On {
		t.Errorf("on by default once the Factory works here: %+v", st.Banner)
	}
	f.n.Machine.OS = "linux"
	f.rebuild()
	if msg := f.refusedCode("notify-refused", "notify", "banner", "on"); !strings.Contains(msg, notify.NotAMac) {
		t.Error(msg)
	}
	var tested notify.Status
	f.p.Mach("notify", "status").OK().Into(&tested)
	if tested.Banner.On {
		t.Error("never on a machine that is not a Mac")
	}
}

func TestATestMessageOnEachChannelThatIsOn(t *testing.T) {
	f, s := newNotify(t)
	f.refusedCode("notify-refused", "notify", "test")
	f.p.Write(".gitignore", ".factory/local/\n")
	f.p.Mach("notify", "set", "--from-file", f.addressFile("https://discord.com/api/webhooks/0/XXXX")).OK()
	f.p.Mach("notify", "test").OK()
	if len(s.posts) != 1 || !strings.HasPrefix(s.posts[0]["content"], "MACH · project: this is a test message.") {
		t.Errorf("a Discord address gets a Discord body: %q", s.posts)
	}
	f.p.Env["MACH_EXECUTION_ID"] = "ex-1"
	f.refusedCode("unattended", "notify", "status")
}
