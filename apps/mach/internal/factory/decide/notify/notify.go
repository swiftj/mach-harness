// Package notify tells a person when a ticket waits for them in unattended work (M10, M23 3.3): one message on each
// channel that is on, once per wait.
//
// Two channels: a webhook (Slack or Discord), off until a person stores its address on this machine, and, on macOS
// only, a Notification Center banner shown with /usr/bin/osascript (no shell; the words are arguments to a fixed
// script, never part of it). The banner is on once the Factory works on this machine unless a person turns it off, or
// the project forbids notifications. Each channel keeps its own attempts and give-up, and fails alone.
//
// The webhook's address is a secret. It lives only in .factory/local/notify.json, private to this user (mode 0600),
// ignored by Git with the rest of .factory/local/, and bound to this machine and this folder. A missing, unreadable,
// symbolic-link, malformed or shared file, one written on another machine or for another folder, or one tracked by Git,
// reads as off. The project's tracked settings can only forbid notifications ("factory": {"notifications": false});
// nothing tracked can turn them on or supply an address. The address is never printed, logged, put in an event or an
// error, or taken on a command line; reports show its host only.
//
// A message is built only from fixed words and identifiers: the label a person chose (or the folder's name), the
// ticket ID, a fixed sentence for the kind of wait, the command to run, and the Factory Floor as the other place to
// decide. It carries no link and can approve, start or change nothing. Sending never fails its caller.
//
// This package is the one writer of notify.json, notify-state.json and notify.lock.
package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
)

const (
	// Version is the version of notify.json and notify-state.json.
	Version     = 1
	maxURL      = 2048
	maxFile     = 8192
	maxLabel    = 60
	timeout     = 5 * time.Second
	MaxAttempts = 5
	// Floor is the other place a person decides.
	Floor = "the Factory Floor"
)

// QuietNeeds are the stops nobody has to act on: no message is sent for them.
var QuietNeeds = []string{"", "nothing", "worker-in-cell", "taken-over", "parked", "dependency"}

var (
	ticketRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	labelRE   = regexp.MustCompile(`^[\p{L}\p{N}_ .,'()+-]{1,60}$`) // no link, no mention, no markup: no : / @ < > & *
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

// ParkText is the middle line for a ticket the supervisor stopped for a person, by the reason code its caller gives.
// Never the stop's own text.
var ParkText = map[string]string{
	"budget":          "The Factory's limits on runs or spending for the day stopped it; a person decides whether it goes on.",
	"risk":            "Its risk tier is above what this machine runs unattended; a person runs it or decides.",
	"no-progress":     "Its executions ended without moving it on; running it again would repeat that.",
	"tool-refused":    "It made no progress and asked for a tool this machine does not allow; a person decides.",
	"outcome-unknown": "Its execution was lost and what it did is not known; a person checks it before it goes on.",
	"grooming":        "Grooming without a person stopped; it needs a person to go on.",
	"merge":           "It is approved, and this machine does not merge unattended; a person merges it.",
	"not-the-work": "Its agent kept ending on errors that were not about the work (the API or the network); it was started again three " +
		"times and waits for a person to carry it on.",
	"general": "The Factory stopped running it; a person decides what happens next.",
}

// The sentences a person reads about why a channel is off.
const (
	LabelRule    = "The label may use letters, digits, spaces and . , ' ( ) + - only, up to 60 characters."
	NoAddress    = "No address is stored on this machine for this project."
	NoBanner     = "A person turned the banner off here (notify banner on turns it back on)."
	NotYet       = "The banner comes on by itself once the Factory works on this machine (after the first /mach pull hands it work); notify banner on turns it on now."
	NotAMac      = "Banners are shown only on macOS, and this machine is not a Mac."
	ForbiddenWhy = "This project's settings forbid notifications (factory.notifications is false)."
	Forbidden    = "This project's settings forbid notifications (factory.notifications is false). Nothing was sent or stored."
	ranMeaning   = "ran means osascript exited 0; MACH cannot see whether macOS displayed the banner."
)

// Error is a problem a person can fix. Its text never holds the address.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func fail(format string, args ...any) error { return &Error{fmt.Sprintf(format, args...)} }

// Machine is what this package needs of the machine it runs on. Tests give their own; nothing in a test reaches a real
// host, runs osascript or reads this machine's name.
type Machine struct {
	OS   string                                                           // runtime.GOOS: a banner is shown on "darwin" only
	Name func() (string, error)                                           // the machine's name, which a stored setting is bound to
	Now  func() time.Time                                                 //
	Env  func(string) string                                              // the environment an address is read from with --from-env
	Post func(url string, body []byte) (sent bool, kind string)           // one POST; nil: the real sender
	Show func(ctx context.Context, argv []string) (ran bool, kind string) // runs osascript; nil: the real one
	// Osascript is the program a banner is shown with; "" for /usr/bin/osascript.
	Osascript string
	// FactoryOn reports whether the Factory works on this machine for this folder (0.38.1 policy.running): then a ticket
	// can wait with nobody watching, and the banner is on by default. Nil: it does not.
	FactoryOn func(project string) bool
}

// System is this machine.
func System() Machine {
	return Machine{OS: runtime.GOOS, Name: os.Hostname, Now: time.Now, Env: os.Getenv}
}

func (m Machine) now() time.Time {
	if m.Now == nil {
		return time.Now().UTC()
	}
	return m.Now().UTC()
}

func (m Machine) stamp() string { return m.now().Format("2006-01-02T15:04:05Z") }

func (m Machine) name() string {
	if m.Name == nil {
		return ""
	}
	n, _ := m.Name()
	return n
}

func (m Machine) osascript() string {
	if m.Osascript != "" {
		return m.Osascript
	}
	return "/usr/bin/osascript"
}

// Setting is notify.json: the address, the banner switch, or both, for this machine and folder.
type Setting struct {
	Version     int        `json:"version"`
	URL         *string    `json:"url,omitzero"`
	Banner      *bool      `json:"banner,omitzero"`
	Label       string     `json:"label"`
	CreatedAt   string     `json:"created_at"`
	Machine     string     `json:"machine"`
	ProjectRoot string     `json:"project_root"`
	Rest        store.Rest `json:"-"`
}

func localDir(project string) string    { return store.In(project).Local() }
func settingPath(project string) string { return store.In(project).Local("notify.json") }
func statePath(project string) string   { return store.In(project).Local("notify-state.json") }
func lockPath(project string) string    { return store.In(project).Local("notify.lock") }
func factoryDir(project string) string  { return store.In(project).Factory() }
func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}
func isRegular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
func exists(path string) bool { _, err := os.Lstat(path); return err == nil }
func linked(project string) bool {
	return isLink(settingPath(project)) || isLink(localDir(project)) || isLink(factoryDir(project))
}
func readSettingFile(p string) ([]byte, error) { return os.ReadFile(p) }

// Forbidden reports whether the project's settings, as they are on disk now, forbid notifications.
func IsForbidden(project string) bool {
	cfg, err := config.Load(project)
	if err != nil {
		return false
	}
	raw, ok := cfg.Factory.Rest["notifications"]
	return ok && string(raw) == "false"
}

// CheckAddress is why an address may not be used, or "". https only, a host, no user name or password, bounded.
func CheckAddress(address string) string {
	if address == "" {
		return "No address was given."
	}
	if len(address) > maxURL {
		return fmt.Sprintf("The address is longer than %d characters.", maxURL)
	}
	for _, r := range address {
		if r < 33 || r > 126 {
			return "The address may contain only printable characters, without spaces."
		}
	}
	u, err := url.Parse(address)
	if err != nil {
		return "The address is not a valid web address."
	}
	if strings.ToLower(u.Scheme) != "https" {
		return "The address must start with https://."
	}
	if u.User != nil || strings.Contains(u.Host, "@") {
		return "The address may not carry a user name or password."
	}
	if u.Hostname() == "" {
		return "The address must name a host."
	}
	if p := u.Port(); p != "" && (p == "0" || strings.TrimLeft(p, "0") == "") {
		return "The address has an invalid port."
	}
	return ""
}

// HostOf is the address's host, in lower case: the only part of it ever shown.
func HostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// IsDiscord reports whether the host is Discord's, whose webhooks take {"content": ...}.
func IsDiscord(host string) bool {
	for _, name := range []string{"discord.com", "discordapp.com"} {
		if host == name || strings.HasSuffix(host, "."+name) {
			return true
		}
	}
	return false
}

// AddressFromFile is the address a person wrote into a file: one line, nothing else. The file's text is never echoed.
func AddressFromFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", fail("The file given to --from-file cannot be read.")
	}
	if info.Size() > maxFile {
		return "", fail("The file given to --from-file is larger than %d bytes; it should hold only the address.", maxFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fail("The file given to --from-file cannot be read.")
	}
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 {
		return "", fail("The file given to --from-file must hold the address on one line and nothing else.")
	}
	return lines[0], nil
}

// AddressFromEnv is the address in the named environment variable.
func AddressFromEnv(m Machine, name string) (string, error) {
	if !envNameRE.MatchString(name) {
		return "", fail("--from-env takes the name of an environment variable, such as MACH_NOTIFY_URL, not its value.")
	}
	value := ""
	if m.Env != nil {
		value = strings.TrimSpace(m.Env(name))
	}
	if value == "" {
		return "", fail("The environment variable %s is not set, or is empty, in the shell this runs in.", name)
	}
	return value, nil
}

// CleanLabel is a label a person gave, or why it cannot be one.
func CleanLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if !labelRE.MatchString(label) {
		return "", fail(LabelRule)
	}
	return label, nil
}

// DefaultLabel is the project folder's name, reduced to the label's characters.
func DefaultLabel(project string) string {
	name := regexp.MustCompile(`[^\p{L}\p{N}_ .,'()+-]`).ReplaceAllString(filepath.Base(project), "-")
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxLabel {
		name = strings.TrimSpace(string(r[:maxLabel]))
	}
	if name == "" {
		return "project"
	}
	return name
}

// trackedByGit reports whether Git tracks the file at path in the project.
func trackedByGit(ctx context.Context, project, path string) bool {
	rel, err := filepath.Rel(project, path)
	if err != nil {
		return false
	}
	res, err := gitx.At(project).Run(ctx, "ls-files", "--error-unmatch", "--", filepath.ToSlash(rel))
	return err == nil && res.OK()
}

// ignoredByGit is false only when Git says the file would be committed. Not a Git repository, or no Git: nothing to
// commit it to.
func ignoredByGit(ctx context.Context, project, path string) bool {
	rel, err := filepath.Rel(project, path)
	if err != nil {
		return true
	}
	if !exists(filepath.Join(project, ".git")) {
		return true
	}
	res, err := gitx.At(project).Run(ctx, "check-ignore", "-q", "--", filepath.ToSlash(rel))
	if err != nil {
		return true
	}
	return res.Code != 1
}

// unsafe is why the file on disk cannot be this machine's setting, whatever it says; "" when nothing is wrong with where
// it came from.
func unsafe(ctx context.Context, project string) string {
	path := settingPath(project)
	if linked(project) {
		return "The notification setting or its folder is a symbolic link."
	}
	if !isRegular(path) {
		return ""
	}
	if trackedByGit(ctx, project, path) {
		return "The notification setting is tracked by Git, so it did not come from a person on this machine. Remove it from Git and set it again here."
	}
	return privateProblem(path)
}

// load is the stored setting; nil and "" when there is none; nil and why when it cannot be this machine's.
func load(ctx context.Context, m Machine, project string) (*Setting, string) {
	if problem := unsafe(ctx, project); problem != "" {
		return nil, problem
	}
	path := settingPath(project)
	if !isRegular(path) {
		return nil, ""
	}
	data, err := readSettingFile(path)
	if err != nil {
		return nil, "The notification setting cannot be read."
	}
	if len(data) > maxFile {
		return nil, "The notification setting is too large to be one."
	}
	var probe any
	if store.Unmarshal(data, &probe) != nil {
		return nil, "The notification setting cannot be read."
	}
	if _, ok := probe.(map[string]any); !ok {
		return nil, fmt.Sprintf("The notification setting is not version %d.", Version)
	}
	var s Setting
	if store.Unmarshal(data, &s) != nil || s.Version != Version {
		return nil, fmt.Sprintf("The notification setting is not version %d.", Version)
	}
	if !labelRE.MatchString(s.Label) {
		return nil, "The stored label is not valid."
	}
	for name, v := range map[string]string{"created_at": s.CreatedAt, "machine": s.Machine, "project_root": s.ProjectRoot} {
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Sprintf("The notification setting has no '%s'.", name)
		}
	}
	if s.Machine != m.name() {
		return nil, "The notification setting was written on another machine. It does not travel: set it again here."
	}
	if filepath.Clean(s.ProjectRoot) != filepath.Clean(project) {
		return nil, "The notification setting was written for a different folder. It does not follow a copied or moved project: set it again here."
	}
	return &s, ""
}

// Webhook is whether the webhook is on here.
type Webhook struct {
	On   bool
	URL  string // only here: never shown
	Host string
	Why  string
}

// Banner is whether the banner is on here.
type Banner struct {
	On  bool
	Why string
}

// Settings is which channels are on here.
type Settings struct {
	On        bool
	Label     string
	Forbidden bool
	Why       string
	Webhook   Webhook
	Banner    Banner
	CreatedAt string
}

func (m Machine) factoryOn(project string) bool { return m.FactoryOn != nil && m.FactoryOn(project) }

// Read is which channels are on here. Each is off unless everything checks out.
func Read(ctx context.Context, m Machine, project string) Settings {
	off := func(why string, forbidden bool) Settings {
		return Settings{Forbidden: forbidden, Why: why, Webhook: Webhook{Why: why}, Banner: Banner{Why: why}}
	}
	if IsForbidden(project) {
		return off(ForbiddenWhy, true)
	}
	s, problem := load(ctx, m, project)
	if problem != "" {
		return off(problem, false)
	}
	if s == nil { // nothing stored: no webhook, and the banner's default
		s = &Setting{Label: DefaultLabel(project)}
	}
	out := Settings{Label: s.Label, CreatedAt: s.CreatedAt}
	switch {
	case s.URL == nil:
		out.Webhook = Webhook{Why: NoAddress}
	case CheckAddress(*s.URL) != "":
		out.Webhook = Webhook{Why: "The stored address is not one MACH sends to (https, a host, no user name or password)."}
	default:
		out.Webhook = Webhook{On: true, URL: *s.URL, Host: HostOf(*s.URL)}
	}
	switch {
	case s.Banner == nil && !m.factoryOn(project):
		out.Banner = Banner{Why: NotYet}
	case s.Banner != nil && !*s.Banner:
		out.Banner = Banner{Why: NoBanner}
	case m.OS != "darwin":
		why := NotAMac
		if s.Banner != nil {
			why += " The stored switch is ignored here."
		}
		out.Banner = Banner{Why: why}
	default:
		out.Banner = Banner{On: true}
	}
	out.On = out.Webhook.On || out.Banner.On
	return out
}

// current is the setting to change: what is stored when it is this machine's own; otherwise a new one.
func current(ctx context.Context, m Machine, project string) *Setting {
	if s, problem := load(ctx, m, project); s != nil && problem == "" {
		return s
	}
	return &Setting{}
}

// write stores what remains of the setting for this machine and folder; with neither channel left, the file goes.
func write(ctx context.Context, m Machine, project string, s *Setting, label string) (*Setting, error) {
	path := settingPath(project)
	if linked(project) {
		return nil, fail("The notification setting or its folder is a symbolic link; nothing was written.")
	}
	if trackedByGit(ctx, project, path) {
		return nil, fail("The notification setting is tracked by Git; nothing was written over it. Remove it from Git first.")
	}
	if (s.URL == nil || *s.URL == "") && s.Banner == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return &Setting{}, nil
	}
	if !ignoredByGit(ctx, project, path) {
		return nil, fail(".factory/local/ is not ignored by Git, so this setting could be committed. Run the MACH installer again, which keeps it out of Git; nothing was stored.")
	}
	stored := *s
	stored.Version = Version
	if label != "" {
		stored.Label = label
	} else if stored.Label == "" {
		stored.Label = DefaultLabel(project)
	}
	if stored.CreatedAt == "" {
		stored.CreatedAt = m.stamp()
	}
	stored.Machine, stored.ProjectRoot = m.name(), project
	if err := writePrivate(path, &stored); err != nil {
		return nil, err
	}
	return &stored, nil
}

// writePrivate writes a record only this user can read, in .factory/local made private to this user.
func writePrivate(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Dir(path), 0o700)
	data, err := store.Marshal(v)
	if err != nil {
		return err
	}
	return store.WriteFile(path, data, 0o600)
}

func (m Machine) bannerOn(project string, s *Setting) bool {
	if m.OS != "darwin" || s.Banner != nil && !*s.Banner {
		return false
	}
	return s.Banner != nil && *s.Banner || m.factoryOn(project)
}

// Stored is the answer of notify set.
type Stored struct {
	Stored bool   `json:"stored"`
	Host   string `json:"host"`
	Label  string `json:"label"`
	Sent   bool   `json:"sent"`
	Banner bool   `json:"banner"`
	Note   string `json:"note"`
}

func (s *Stored) Words() string {
	return fmt.Sprintf("The address for %s is stored on this machine; nothing was sent. %s", s.Host, s.Note)
}

// Store checks the webhook address and stores it for this machine and folder, beside the banner switch. Sends nothing.
func Store(ctx context.Context, m Machine, project, address, label string, labelGiven bool) (*Stored, error) {
	if IsForbidden(project) {
		return nil, fail(Forbidden)
	}
	if problem := CheckAddress(address); problem != "" {
		return nil, fail("%s Nothing was stored.", problem)
	}
	if labelGiven {
		var err error
		if label, err = CleanLabel(label); err != nil {
			return nil, err
		}
	}
	s := current(ctx, m, project)
	s.URL = &address
	stored, err := write(ctx, m, project, s, label)
	if err != nil {
		return nil, err
	}
	return &Stored{Stored: true, Host: HostOf(address), Label: stored.Label, Banner: m.bannerOn(project, stored),
		Note: "The address is stored on this machine only. Delete the file or variable you put it in."}, nil
}

// Switched is the answer of notify banner.
type Switched struct {
	Banner         string `json:"banner"`
	Label          string `json:"label,omitzero"`
	WebhookStillOn bool   `json:"webhook_still_on"`
	Sent           bool   `json:"sent"`
	Note           string `json:"note,omitzero"`
}

func (s *Switched) Words() string {
	return strings.TrimSpace("The banner is " + s.Banner + " on this machine. " + s.Note)
}

// SetBanner turns the macOS banner on or off for this machine and folder. Sends nothing.
func SetBanner(ctx context.Context, m Machine, project string, on bool, label string, labelGiven bool) (*Switched, error) {
	if labelGiven {
		var err error
		if label, err = CleanLabel(label); err != nil {
			return nil, err
		}
	}
	s := current(ctx, m, project)
	if !on {
		s.Banner = new(bool)
		stored, err := write(ctx, m, project, s, label)
		if err != nil {
			return nil, err
		}
		return &Switched{Banner: "off", WebhookStillOn: stored.URL != nil}, nil
	}
	if IsForbidden(project) {
		return nil, fail(Forbidden)
	}
	if m.OS != "darwin" {
		return nil, fail("%s Nothing was stored.", NotAMac)
	}
	yes := true
	s.Banner = &yes
	stored, err := write(ctx, m, project, s, label)
	if err != nil {
		return nil, err
	}
	return &Switched{Banner: "on", Label: stored.Label, WebhookStillOn: stored.URL != nil,
		Note: "macOS may hide banners from scripts until notifications are allowed for the program shown (often Script Editor) in System Settings."}, nil
}

// Removed is the answer of notify off.
type Removed struct {
	Removed       bool     `json:"removed"`
	Webhook       string   `json:"webhook"`
	BannerStillOn bool     `json:"banner_still_on"`
	StillOn       []string `json:"still_on"`
	Note          string   `json:"note"`
}

func (r *Removed) Words() string { return r.Note }

// Remove removes the stored webhook address. The banner switch, if on, stays.
func Remove(ctx context.Context, m Machine, project string) (*Removed, error) {
	path := settingPath(project)
	s, problem := load(ctx, m, project)
	var stored *Setting
	existed := false
	if s != nil && problem == "" {
		existed = s.URL != nil
		s.URL = nil
		var err error
		if stored, err = write(ctx, m, project, s, ""); err != nil {
			return nil, err
		}
	} else { // nothing this machine can use: whatever is there goes
		existed = exists(path)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		stored = &Setting{}
	}
	banner := m.bannerOn(project, stored) && !IsForbidden(project)
	r := &Removed{Removed: existed, Webhook: "off", BannerStillOn: banner, StillOn: []string{}, Note: "Nothing is on here now."}
	if banner {
		r.StillOn = []string{"banner"}
		r.Note = "The macOS banner is still on here; notify banner off turns it off."
	}
	return r, nil
}

// Body is the webhook's body: Slack's {"text": ...}, or Discord's {"content": ...} for a Discord host.
func Body(address, text string) []byte {
	key := "text"
	if IsDiscord(HostOf(address)) {
		key = "content"
	}
	data, _ := store.Marshal(map[string]string{key: text})
	return data
}

// where is both places a person can decide: the command in Claude Code, and the Factory Floor.
func where(command string) string { return "In Claude Code: " + command + ", or on " + Floor + "." }

// Message is the webhook's text for a wait.
func Message(label, ticket, middle, command string) string {
	return fmt.Sprintf("MACH · %s: %s is waiting for a person.\n%s\n%s", label, ticket, middle, where(command))
}

func trialMessage(label, command string) string {
	return fmt.Sprintf("MACH · %s: this is a test message.\nNothing is waiting; notifications are on for this project on this machine.\nIn Claude Code: %s", label, command)
}

// BannerScript is the fixed script a banner is shown with; the words are its arguments.
var BannerScript = []string{"on run argv", "display notification (item 1 of argv) with title (item 2 of argv) subtitle (item 3 of argv)", "end run"}

// BannerArgv is osascript's argument list for a banner.
func BannerArgv(program, body, title, subtitle string) []string {
	argv := []string{program}
	for _, line := range BannerScript {
		argv = append(argv, "-e", line)
	}
	return append(argv, body, title, subtitle)
}

// BannerTexts is a wait's words, split the way a banner shows them: body, title, subtitle.
func BannerTexts(label, ticket, middle, command string) (string, string, string) {
	return middle + "\n" + where(command), "MACH · " + label, ticket + " is waiting for a person."
}

func trialBannerTexts(label, command string) (string, string, string) {
	return "Nothing is waiting; notifications are on for this project on this machine.\nIn Claude Code: " + command, "MACH · " + label,
		"This is a test message."
}

// showBanner shows one banner, no sound. "Ran" means osascript exited 0: whether macOS showed it is not known.
func (m Machine) showBanner(ctx context.Context, body, title, subtitle string) (bool, string) {
	program := m.osascript()
	if m.Show != nil {
		return m.Show(ctx, BannerArgv(program, body, title, subtitle))
	}
	if !isRegular(program) {
		return false, "osascript-missing"
	}
	return runOsascript(ctx, BannerArgv(program, body, title, subtitle))
}

func (m Machine) post(address, text string) (bool, string) {
	if m.Post != nil {
		return m.Post(address, Body(address, text))
	}
	return post(address, Body(address, text))
}
