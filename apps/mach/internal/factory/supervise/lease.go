package supervise

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"mach/internal/factory/supervise/policy"
	"mach/internal/refusal"
	"mach/internal/store"
)

// LeaseSeconds is how long a supervisor's claim on a project holds without a heartbeat.
const LeaseSeconds = 180

// LeaseRecord is .factory/local/supervisor.json: which supervisor owns the project on this machine.
type LeaseRecord struct {
	Instance    string     `json:"instance"`
	RunnerID    *string    `json:"runner_id"`
	Pid         int        `json:"pid"`
	Host        string     `json:"host"`
	StartedAt   string     `json:"started_at"`
	HeartbeatAt string     `json:"heartbeat_at"`
	ExpiresAt   string     `json:"expires_at"`
	Lifetime    *string    `json:"lifetime"`    // "session" (ends with its Claude Code session), "background", or null for one pass
	SessionPid  *int       `json:"session_pid"` // the Claude Code process a session supervisor belongs to
	StartedBy   *string    `json:"started_by"`  // "pull", "factory start", "resume", "decide"
	Rest        store.Rest `json:"-"`
}

// Running is the live supervisor here, as `factory status` and pull say it.
type Running struct {
	Lifetime  string  `json:"lifetime"`
	Since     *string `json:"since"`
	Pid       int     `json:"pid"`
	StartedBy *string `json:"started_by"`
}

// Lease is ownership of one project by one supervisor process on this machine. A second supervisor is refused while the
// first is alive and its lease has not expired; a lease whose process is gone, or which has expired, is taken over. It
// coordinates processes on one machine, not two engineers' machines.
//
// Taking, renewing and giving up the lease each happen under one lock file beside it (supervisor.json.lock): without it
// two supervisors starting together could each find no owner, each write its own record and each read it back, and a
// supervisor giving the lease up could remove the record a newer owner had just written.
type Lease struct {
	f          *Factory
	Path       string
	RunnerID   string
	Instance   string
	Lifetime   string // "session", "background", or "" for a single pass
	SessionPid int
	StartedBy  string
}

func newInstance() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Read is the lease on disk, or nil.
func (l *Lease) Read() *LeaseRecord {
	if isLink(l.Path) {
		return nil
	}
	var r LeaseRecord
	if store.Read(l.Path, &r) != nil {
		return nil
	}
	return &r
}

// Live reports whether a lease is held: not expired, and its process alive (on this machine).
func (l *Lease) Live(r *LeaseRecord) bool {
	if r == nil {
		return false
	}
	expires, ok := store.Time(r.ExpiresAt)
	if !ok || l.f.now().After(expires) {
		return false
	}
	return r.Host != l.f.host() || l.f.Sys.Exec.Alive(r.Pid)
}

// Running is the live supervisor here; nil when none is live, or a session one whose session has ended (it is
// stopping its work and exiting, and cannot take more).
func (l *Lease) Running() *Running {
	r := l.Read()
	if !l.Live(r) {
		return nil
	}
	if deref(r.Lifetime) == "session" && r.Host == l.f.host() && (r.SessionPid == nil || !l.f.Sys.Exec.Alive(*r.SessionPid)) {
		return nil
	}
	lifetime := deref(r.Lifetime)
	if lifetime == "" {
		lifetime = "background"
	}
	return &Running{Lifetime: lifetime, Since: ptr(r.StartedAt), Pid: r.Pid, StartedBy: r.StartedBy}
}

// Holder describes another live owner; "" for none.
func (l *Lease) Holder() string {
	r := l.Read()
	if l.Live(r) && r.Instance != l.Instance && (l.Running() != nil || r.Host != l.f.host()) {
		return fmt.Sprintf("process %d on %s, runner %s, last heard from at %s", r.Pid, r.Host, deref(r.RunnerID), r.HeartbeatAt)
	}
	return ""
}

// lock holds the lease's lock file until the returned function is called.
func (l *Lease) lock() (func(), error) {
	unlock, err := store.Lock(l.Path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("locking the supervisor's lease: %w", err)
	}
	return unlock, nil
}

// Acquire takes ownership, and returns the previous, dead owner's record if one was taken over.
func (l *Lease) Acquire(seconds int) (*LeaseRecord, error) {
	unlock, err := l.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if other := l.Holder(); other != "" {
		return nil, refusal.New("supervisor-running", "Another supervisor already owns this project: "+other+".").
			Then("/mach factory stop ends it; /mach pull wakes it.")
	}
	previous := l.Read()
	if err := l.write(seconds, stampZ(l.f.now())); err != nil {
		return nil, err
	}
	if again := l.Read(); again == nil || again.Instance != l.Instance {
		return nil, refusal.New("supervisor-running", "Another supervisor took ownership of this project at the same moment.").
			Then("/mach factory status says which one runs.")
	}
	if previous != nil && previous.Instance != l.Instance {
		return previous, nil
	}
	return nil, nil
}

func (l *Lease) write(seconds int, started string) error {
	if started == "" {
		if cur := l.Read(); cur != nil && cur.StartedAt != "" {
			started = cur.StartedAt
		} else {
			started = stampZ(l.f.now())
		}
	}
	now := l.f.now()
	r := LeaseRecord{Instance: l.Instance, RunnerID: ptr(l.RunnerID), Pid: os.Getpid(), Host: l.f.host(), StartedAt: started,
		HeartbeatAt: stampZ(now), ExpiresAt: stampZ(now.Add(time.Duration(seconds) * time.Second)),
		Lifetime: ptr(l.Lifetime), StartedBy: ptr(l.StartedBy)}
	if l.SessionPid > 0 {
		r.SessionPid = &l.SessionPid
	}
	return policy.WritePrivate(l.Path, r)
}

// Owned reports whether this supervisor holds the lease now.
func (l *Lease) Owned() bool {
	r := l.Read()
	return r != nil && r.Instance == l.Instance && l.Live(r)
}

// errLostLease: another supervisor took over; this one stops.
var errLostLease = refusal.New("lease-lost", "This supervisor no longer owns the project; another took over. It stops here.")

// Heartbeat renews the lease.
func (l *Lease) Heartbeat(seconds int) error {
	unlock, err := l.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if !l.Owned() {
		return errLostLease
	}
	return l.write(seconds, "")
}

// Release gives the lease up, if it is still this supervisor's.
func (l *Lease) Release() {
	unlock, err := l.lock()
	if err != nil {
		return
	}
	defer unlock()
	if r := l.Read(); r != nil && r.Instance == l.Instance {
		_ = os.Remove(l.Path)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ptr is a string's pointer, nil for "": a field 0.38.1 writes as null when it is not set.
func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func stampZ(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
