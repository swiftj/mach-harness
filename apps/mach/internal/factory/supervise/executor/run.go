package executor

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"mach/internal/factory/supervise/detach"
	"mach/internal/proc"
	"mach/internal/store"
	"mach/internal/work"
)

// How an execution ended, as result.json and the ledger record it.
const (
	Exited        = "exited"
	TimedOut      = "timed-out"
	Interrupted   = "interrupted"
	CouldNotStart = "could-not-start"
	Killed        = "killed"
	// SessionEnded: the Claude Code session its supervisor belonged to ended.
	SessionEnded = "session-ended"
	// StoppedByPerson: a person stopped the Factory (/mach stop).
	StoppedByPerson = "stopped-by-person"
	// TakenOver: a person took its ticket over.
	TakenOver = "taken-over-by-person"
)

// Paused is the endings that pause the work: nothing parked, no attempt counted.
var Paused = map[string]bool{SessionEnded: true, StoppedByPerson: true, TakenOver: true}

// The files a stop leaves in an execution's folder before it signals the wrapper, so the wrapper records why.
const (
	SessionMark   = "session-ended"
	StopMark      = "stopped-by-person"
	TakenOverMark = "taken-over-by-person"
)

// readyWait is how long a stop waits for a wrapper that has just been started to say it is ready.
const readyWait = 10 * time.Second

// Watch ties a run to the Claude Code session its supervisor belonged to.
type Watch struct {
	SessionPid *int `json:"session_pid"`
}

// Spec is what the wrapper will run (spec.json), kept on disk so a restart can see exactly what was asked.
type Spec struct {
	ExecutionID    string     `json:"execution_id"`
	Argv           []string   `json:"argv"`
	Cwd            string     `json:"cwd"`
	TimeoutSeconds int        `json:"timeout_seconds"`
	PreparedAt     string     `json:"prepared_at"`
	Watch          *Watch     `json:"watch,omitzero"`
	Rest           store.Rest `json:"-"`
}

// Started is started.json: the wrapper is running Claude Code.
type Started struct {
	ExecutionID string     `json:"execution_id"`
	WrapperPid  int        `json:"wrapper_pid"`
	ChildPid    *int       `json:"child_pid"`
	StartedAt   string     `json:"started_at"`
	Rest        store.Rest `json:"-"`
}

// Result is result.json: how the execution ended.
type Result struct {
	ExecutionID string     `json:"execution_id"`
	Ended       string     `json:"ended"`
	ExitCode    *int       `json:"exit_code"`
	Error       string     `json:"error,omitzero"`
	EndedAt     string     `json:"ended_at"`
	Seconds     *int       `json:"seconds,omitzero"`
	Rest        store.Rest `json:"-"`
}

// Prepare writes what the wrapper will run.
func Prepare(project, id string, argv []string, timeoutMinutes float64, watch *Watch, now time.Time) (string, error) {
	home, err := Folder(project, id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(home, 0o700)
	spec := Spec{ExecutionID: id, Argv: argv, Cwd: project, TimeoutSeconds: int(timeoutMinutes * 60), PreparedAt: stampZ(now), Watch: watch}
	return home, store.Write(filepath.Join(home, "spec.json"), spec)
}

// Launch starts the wrapper (`mach --project <project> factory exec <id>`) detached, in its own session, and returns
// its process ID. program is mach itself.
func Launch(project, id, program string, environ []string) (int, error) {
	home, err := Folder(project, id)
	if err != nil {
		return 0, err
	}
	return detach.Start([]string{program, "--project", project, "factory", "exec", id}, project, environ, filepath.Join(home, "wrapper.log"))
}

// Machine is what the wrapper and the stops ask of this machine, replaced in tests.
type Machine struct {
	Alive     func(pid int) bool                        // a process with this ID exists
	CommandOf func(ctx context.Context, pid int) string // its whole command line
	Terminate func(pid int) error                       // ask it to end
	Now       func() time.Time
}

// System is the real machine.
func System() Machine {
	return Machine{Alive: detach.Alive, CommandOf: detach.CommandOf, Terminate: detach.Terminate, Now: time.Now}
}

// backgroundNow reports whether the supervisor became a background one after this run started (factory start
// converts a session one).
func backgroundNow(project string) bool {
	for _, name := range []string{"supervisor.json", "lifetime.json"} {
		var data struct {
			Lifetime string `json:"lifetime"`
		}
		if store.Read(store.In(project).Local(name), &data) == nil && data.Lifetime == "background" {
			return true
		}
	}
	return false
}

// sessionGone reports, for a run tied to a session, whether that session has ended. A supervisor that ends while the
// session lives leaves its runs to finish; the next one adopts them.
func sessionGone(m Machine, project string, w *Watch) bool {
	if w == nil || w.SessionPid == nil || backgroundNow(project) {
		return false
	}
	return !m.Alive(*w.SessionPid)
}

// Wrap runs one prepared execution to its end and records how it ended. This is the detached process (`factory
// exec`): it outlives the supervisor that started it. environ is the wrapper's own environment, of which the run gets
// only Environment's part. It returns false when nothing was prepared, or this execution was already started once:
// an execution never runs twice.
func Wrap(ctx context.Context, m Machine, project, id string, environ []string) (bool, error) {
	home, err := Folder(project, id)
	if err != nil {
		return false, err
	}
	var spec Spec
	if store.Read(filepath.Join(home, "spec.json"), &spec) != nil || exists(filepath.Join(home, "result.json")) || exists(filepath.Join(home, "started.json")) {
		return false, nil
	}
	// The execution's ID and its one project, so the stations scope themselves to its ticket and every mach command in it
	// refuses another project.
	env := append(Environment(environ), ExecutionEnv+"="+id, work.ExecutionProjectEnv+"="+spec.Cwd)
	stream, err := os.OpenFile(filepath.Join(home, "stream.jsonl"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	defer stream.Close()
	errs, err := os.OpenFile(filepath.Join(home, "stderr.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	defer errs.Close()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(signals)

	run, stop := context.WithCancel(ctx)
	defer stop()
	began := m.Now()
	if err := store.Write(filepath.Join(home, "started.json"), Started{ExecutionID: id, WrapperPid: os.Getpid(), StartedAt: stampZ(began)}); err != nil {
		return false, err
	}
	var mu sync.Mutex
	ended := Exited
	end := func(how string) {
		mu.Lock()
		if ended == Exited {
			ended = how
		}
		mu.Unlock()
		stop()
	}
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-signals:
				end(Interrupted)
				return
			case <-ctx.Done():
				end(Interrupted)
				return
			case <-tick.C:
			}
			switch {
			case exists(filepath.Join(home, TakenOverMark)):
				end(TakenOver)
			case exists(filepath.Join(home, StopMark)):
				end(StoppedByPerson)
			case exists(filepath.Join(home, SessionMark)) || sessionGone(m, spec.Cwd, spec.Watch):
				end(SessionEnded)
			case spec.TimeoutSeconds > 0 && m.Now().Sub(began) > time.Duration(spec.TimeoutSeconds)*time.Second:
				end(TimedOut)
			default:
				continue
			}
			return
		}
	}()
	res, runErr := proc.Run(run, proc.Cmd{Argv: spec.Argv, Dir: spec.Cwd, Env: env, Stdout: stream, Stderr: errs, Grace: Grace * time.Second})
	close(done)
	result := Result{ExecutionID: id, EndedAt: stampZ(m.Now())}
	var notFound *proc.NotFound
	if runErr != nil && (errors.As(runErr, &notFound) || res.Pid == 0) {
		// Claude Code never ran: as 0.38.1 recorded it, with no started.json.
		_ = os.Remove(filepath.Join(home, "started.json"))
		result.Ended, result.Error = CouldNotStart, runErr.Error()
		return true, store.Write(filepath.Join(home, "result.json"), result)
	}
	mu.Lock()
	result.Ended = ended
	mu.Unlock()
	code := res.Code
	result.ExitCode = &code
	seconds := int(m.Now().Sub(began).Seconds())
	result.Seconds = &seconds
	return true, store.Write(filepath.Join(home, "result.json"), result)
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// Alive reports whether this process ID is still the wrapper of this execution, not some later process that reused
// the number.
func Alive(ctx context.Context, m Machine, pid *int, id string) bool {
	if pid == nil || *pid <= 0 || !ValidExecutionID(id) {
		return false
	}
	return containsWord(m.CommandOf(ctx, *pid), id)
}

func containsWord(line, word string) bool {
	for i := 0; i+len(word) <= len(line); i++ {
		if line[i:i+len(word)] == word {
			return true
		}
	}
	return false
}

// Stop asks a running execution to stop; the wrapper ends its Claude process and records the interruption. A wrapper
// that has only just been started has not yet said it is ready (started.json): a signal then would end it before it
// could record anything, so it is given a few seconds to get there first.
func Stop(ctx context.Context, m Machine, project string, pid *int, id string) bool {
	if !Alive(ctx, m, pid, id) {
		return false
	}
	if home, err := Folder(project, id); err == nil {
		for deadline := time.Now().Add(readyWait); !exists(filepath.Join(home, "started.json")) && time.Now().Before(deadline) && Alive(ctx, m, pid, id); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return m.Terminate(*pid) == nil
}

// MarkedStop leaves mark in the execution's folder, so the wrapper records why it ended, then stops it.
func MarkedStop(ctx context.Context, m Machine, project string, pid *int, id, mark string) bool {
	if home, err := Folder(project, id); err == nil {
		_ = os.WriteFile(filepath.Join(home, mark), []byte(stampZ(m.Now())+"\n"), 0o600)
	}
	return Stop(ctx, m, project, pid, id)
}

// PausedHow is how a run was paused, from the mark left in its folder; "" for none.
func PausedHow(project, id string) string {
	home, err := Folder(project, id)
	if err != nil {
		return ""
	}
	switch {
	case exists(filepath.Join(home, TakenOverMark)):
		return TakenOver
	case exists(filepath.Join(home, StopMark)):
		return StoppedByPerson
	case exists(filepath.Join(home, SessionMark)):
		return SessionEnded
	}
	return ""
}
