package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/testkit"
)

const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" // 40, then three digits

func link(port, n int) string { return fmt.Sprintf("http://127.0.0.1:%d/?t=%s%03d", port, token, n) }

// spent is what the stand-in program writes after a browser spent a link: the same link ending 999.
func spent(l string) string { return l[:len(l)-3] + "999" }

type fakeProc struct {
	pid              int
	version, program string
}

// world is a stand-in computer: which programs exist and what they say, what runs, what a browser did.
type world struct {
	t                     *testing.T
	project, checkout     string
	versions              map[string]string
	running               map[string]*fakeProc
	nextPID               int
	started               [][]string
	signalled, killed     []int
	opened                []string
	openFails             string
	calls                 [][]string
	answer                func(program, release string) (ProgramsResult, error)
	stopsOnSignal, onKill bool
	holders               []int
	holdersSet            bool
	processes             []Process
	commandLine           func(pid int) string
	start                 func(argv []string, dir, log string) (int, error)
	execution             string
}

func newWorld(t *testing.T) *world {
	p := testkit.New(t)
	if err := os.MkdirAll(p.Path(".factory", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &world{t: t, project: p.Dir, checkout: t.TempDir(), versions: map[string]string{}, running: map[string]*fakeProc{},
		nextPID: 5000, stopsOnSignal: true, onKill: true}
}

func (w *world) folder(a App) string { return filepath.Join(w.project, filepath.FromSlash(a.Folder)) }

func (w *world) install(a App, version string, here bool) string {
	path := filepath.Join(w.project, ".factory", "bin", a.Program)
	if !here {
		path = filepath.Join(w.checkout, filepath.FromSlash(a.Build))
	}
	write(w.t, path, "#!/bin/sh\n")
	w.versions[path] = version
	return path
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) host(a App, version string, pid, port int, project string) {
	h := map[string]any{"program": a.Program, "version": version, "pid": pid, "port": port}
	if project != "" {
		h["project"] = project
	}
	data, _ := json.Marshal(h)
	write(w.t, filepath.Join(w.folder(a), "host.json"), string(data))
}

func (w *world) runAlready(a App, version string, ours, hostFile bool, port int) int {
	pid := w.nextPID
	w.nextPID++
	program := a.Program
	if !ours {
		program = "something-else"
	}
	w.running[a.Key] = &fakeProc{pid, version, program}
	write(w.t, filepath.Join(w.folder(a), "lock"), "")
	if hostFile {
		w.host(a, version, pid, port, "")
	}
	write(w.t, filepath.Join(w.folder(a), "link"), link(port, 0)+"\n")
	return pid
}

func (w *world) byPID(pid int) (string, *fakeProc) {
	for key, p := range w.running {
		if p.pid == pid {
			return key, p
		}
	}
	return "", nil
}

func (w *world) cmdline(pid int) string {
	if w.commandLine != nil {
		return w.commandLine(pid)
	}
	_, p := w.byPID(pid)
	if p == nil {
		for _, q := range w.processes {
			if q.PID == pid {
				return q.Command
			}
		}
		return ""
	}
	return "/somewhere/" + p.program + " --project " + w.project + " --no-open"
}

func (w *world) system() *System {
	return &System{
		Start: func(argv []string, dir, log string) (int, error) {
			if dir != w.project {
				w.t.Errorf("started in %s, not the project", dir)
			}
			if w.start != nil {
				return w.start(argv, dir, log)
			}
			w.started = append(w.started, argv)
			a := Studio
			if filepath.Base(argv[0]) == Floor.Program {
				a = Floor
			}
			pid := w.nextPID
			w.nextPID++
			port := 4200 + len(w.started)
			w.running[a.Key] = &fakeProc{pid, w.versions[argv[0]], a.Program}
			write(w.t, filepath.Join(w.folder(a), "lock"), "")
			w.host(a, w.versions[argv[0]], pid, port, "")
			write(w.t, filepath.Join(w.folder(a), "link"), link(port, 0)+"\n")
			return pid, nil
		},
		Alive: func(pid int) bool {
			if _, p := w.byPID(pid); p != nil {
				return true
			}
			return slices.ContainsFunc(w.processes, func(q Process) bool { return q.PID == pid })
		},
		CommandLine: func(_ context.Context, pid int) string { return w.cmdline(pid) },
		Processes: func(context.Context) []Process {
			var rows []Process
			if w.commandLine == nil {
				for _, p := range w.running {
					rows = append(rows, Process{p.pid, w.cmdline(p.pid)})
				}
			}
			return append(rows, w.processes...)
		},
		ProgramName: func(_ context.Context, pid int) string { return firstWordBase(w.cmdline(pid)) },
		LockHolders: func(_ context.Context, path string) []int {
			if w.holdersSet {
				return w.holders
			}
			for _, a := range []App{Studio, Floor} {
				if path == filepath.Join(w.folder(a), "lock") && w.running[a.Key] != nil {
					return []int{w.running[a.Key].pid}
				}
			}
			return nil
		},
		Signal: func(pid int, kill bool) error {
			if kill {
				w.killed = append(w.killed, pid)
			} else {
				w.signalled = append(w.signalled, pid)
			}
			if w.stopsOnSignal || (kill && w.onKill) {
				key, _ := w.byPID(pid)
				delete(w.running, key)
				for _, name := range []string{"host.json", "link"} {
					_ = os.Remove(filepath.Join(w.folder(appOf(key)), name))
				}
			}
			return nil
		},
		LockHeld: func(path string) bool {
			for _, a := range []App{Studio, Floor} {
				if path == filepath.Join(w.folder(a), "lock") {
					return w.running[a.Key] != nil
				}
			}
			return false
		},
		Open: func(_ context.Context, l string) string {
			if w.openFails != "" {
				return w.openFails
			}
			w.opened = append(w.opened, l)
			for _, a := range []App{Studio, Floor} {
				path := filepath.Join(w.folder(a), "link")
				if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == l {
					write(w.t, path, spent(l)+"\n")
				}
			}
			return ""
		},
		ProgramVersion: func(_ context.Context, path string) string { return w.versions[path] },
		Sleep:          func(time.Duration) {},
		Self:           os.Getpid(),
		StartWait:      2 * time.Second, StopWait: time.Second, KillWait: time.Second, FreshWait: 500 * time.Millisecond, Poll: 10 * time.Millisecond,
	}
}

func (w *world) needs() Needs {
	return Needs{
		Version: "0.26.0", Mach: "/opt/mach/bin/mach", Checkout: w.checkout,
		Programs: func(_ context.Context, project, program, release string, newer bool) (ProgramsResult, error) {
			call := []string{program, release}
			if newer {
				call = append(call, "--newer")
			}
			w.calls = append(w.calls, call)
			if project != w.project {
				w.t.Errorf("programs asked for %s", project)
			}
			if w.answer != nil {
				return w.answer(program, release)
			}
			return ProgramsResult{}, nil
		},
		System: w.system(),
	}
}

// mach runs one command of this package with --json, the given words on standard input.
func (w *world) mach(stdin string, args ...string) (int, string, string) {
	w.t.Helper()
	root := &cli.Command{Name: "mach", Sub: Commands(w.needs())}
	var out, errs bytes.Buffer
	env := func(name string) string {
		if name == ExecutionEnv {
			return w.execution
		}
		return ""
	}
	code := cli.Run(context.Background(), root, append(args, "--project", w.project, "--json"),
		cli.IO{Stdout: &out, Stderr: &errs, Stdin: strings.NewReader(stdin), Env: env, Now: time.Now, Dir: w.project})
	return code, out.String(), errs.String()
}

func (w *world) open(args ...string) Result {
	w.t.Helper()
	code, out, errs := w.mach("", append([]string{"app"}, args...)...)
	if code != 0 {
		w.t.Fatalf("mach app %v: code %d: %s %s", args, code, out, errs)
	}
	var r Result
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		w.t.Fatal(err)
	}
	return r
}

func (w *world) refused(code string, args ...string) string {
	w.t.Helper()
	c, out, errs := w.mach("", append([]string{"app"}, args...)...)
	var got struct{ Refused refusal.Refusal }
	_ = json.Unmarshal([]byte(out), &got)
	if c != 1 || got.Refused.Code != code {
		w.t.Fatalf("mach app %v: want refused %s, got %d: %s %s", args, code, c, out, errs)
	}
	return got.Refused.Message + " " + got.Refused.Next
}

func said(r Result) string { return strings.Join(r.InWords, "\n") }

// A release is named so that the sentence around it reads, whether it is a version, a local build or not known.
func TestAReleaseIsNamedSoTheSentenceReads(t *testing.T) {
	t.Parallel()
	for version, want := range map[string]string{"0.50.6": "MACH 0.50.6", "dev": "a local build of MACH", "": "an earlier release of MACH"} {
		if got := machOf(version); got != want {
			t.Errorf("%q: %q, want %q", version, got, want)
		}
	}
}

func TestTheInstalledReleaseIsStartedAndOpened(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	program := w.install(Studio, "0.26.0", true)
	r := w.open()
	if r.Running != "started" || r.Version != "0.26.0" || !r.Opened || r.Program != program || r.Problem != "" {
		t.Fatalf("%+v", r)
	}
	argv := w.started[0]
	if !slices.Equal(argv[:3], []string{program, "--project", w.project}) || !slices.Contains(argv, "--no-open") {
		t.Fatal(argv)
	}
	if i := slices.Index(argv, "--mach"); i < 0 || argv[i+1] != "/opt/mach/bin/mach" || slices.Contains(argv, "--engine") {
		t.Fatal("started with --mach and this mach, and no Python engine:", argv)
	}
	if !slices.Equal(w.opened, []string{link(4201, 0)}) || r.Link != spent(link(4201, 0)) {
		t.Fatal("after opening, the answer gives the fresh link, never the spent one", w.opened, r.Link)
	}
	if r.InWords[0] != "Product Studio 0.26.0 is open in your browser." ||
		r.InWords[len(r.InWords)-1] != "For another browser on this computer, this link works once: "+r.Link {
		t.Fatal(r.InWords)
	}
	if r.Log != filepath.Join(w.project, ".factory/local/studio/app.log") {
		t.Fatal(r.Log)
	}
}

func TestTheTextAnswerIsOnlyTheSentences(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install(Studio, "0.26.0", true)
	r := w.open()
	want := "Product Studio 0.26.0 is open in your browser.\nFor another browser on this computer, this link works once: " + spent(link(4201, 0))
	if r.Words() != want {
		t.Fatal(r.Words())
	}
}

func TestACheckoutBuildOfThisReleaseIsUsedBeforeTheProjectCopy(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install(Studio, "0.24.0", true)
	built := w.install(Studio, "dev", false)
	r := w.open()
	if r.Program != built || r.Version != "dev" || len(w.calls) != 0 {
		t.Fatalf("a local build is used as it is; nothing is fetched: %+v %v", r, w.calls)
	}
	if r.InWords[0] != "Product Studio (a local build) is open in your browser." {
		t.Fatal(r.InWords)
	}
	w2 := newWorld(t)
	w2.install(Studio, "0.25.0", false)
	here := w2.install(Studio, "0.26.0", true)
	if r := w2.open(); r.Program != here {
		t.Fatal("a checkout build of another release is passed over:", r.Program)
	}
}

func TestTheProgramsAreAskedForThisRelease(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install(Studio, "0.26.0", true)
	w.open()
	if !slices.EqualFunc(w.calls, [][]string{{"mach-studio", "0.26.0", "--newer"}}, slices.Equal) {
		t.Fatal(w.calls)
	}
}

func TestBringingItUpToDate(t *testing.T) {
	t.Parallel()
	here := func(w *world) string { return filepath.Join(w.project, ".factory/bin/mach-studio") }
	t.Run("an older program is replaced after a verified download", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.24.0", true)
		w.answer = func(string, string) (ProgramsResult, error) {
			w.versions[here(w)] = "0.26.0"
			return ProgramsResult{Updated: true}, nil
		}
		r := w.open()
		if r.Version != "0.26.0" || !r.UpdatedProgram || r.Running != "started" || strings.Contains(said(r), "not 0.26.0") {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("a failed check keeps the older program and says how to update", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.24.0", true)
		problem := "MACH could not fetch it: mach-studio-darwin-arm64 does not match the release's published checksum, so it was refused."
		w.answer = func(string, string) (ProgramsResult, error) { return ProgramsResult{Problem: problem}, nil }
		r := w.open()
		if r.Version != "0.24.0" || r.UpdatedProgram || !strings.Contains(r.Problem, "refused") {
			t.Fatalf("%+v", r)
		}
		if !slices.Contains(r.InWords, "This Product Studio is for MACH 0.24.0, not 0.26.0 ("+strings.TrimSuffix(problem, ".")+
			"). Running .factory/bin/mach programs in this project brings it up to date.") {
			t.Fatal(r.InWords)
		}
	})
	t.Run("no network starts the program that is here", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.24.0", true)
		w.answer = func(string, string) (ProgramsResult, error) {
			return ProgramsResult{Problem: "MACH could not fetch it: SHA256SUMS could not be downloaded; check the internet connection."}, nil
		}
		r := w.open()
		if r.Running != "started" || r.Version != "0.24.0" || !strings.Contains(said(r), "check the internet connection") {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("no program and no build for this machine says the one command", func(t *testing.T) {
		w := newWorld(t)
		w.answer = func(string, string) (ProgramsResult, error) {
			return ProgramsResult{Problem: "MACH could not fetch it: no build is published for Darwin x86_64."}, nil
		}
		message := w.refused("app-not-installed")
		if !strings.Contains(message, "Product Studio is not installed on this computer (MACH could not fetch it: no build is published for Darwin x86_64). "+
			"Running .factory/bin/mach programs in this project fetches it; then /mach-studio again.") || len(w.started) != 0 {
			t.Fatal(message, w.started)
		}
	})
	t.Run("a newer release is mentioned in one line", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.answer = func(string, string) (ProgramsResult, error) { return ProgramsResult{Newer: "0.27.0"}, nil }
		r := w.open()
		if r.InWords[len(r.InWords)-1] != "MACH 0.27.0 is available; this project has 0.26.0. Running .factory/bin/mach upgrade in this project updates it." {
			t.Fatal(r.InWords)
		}
	})
	t.Run("a fetch that cannot answer is said and the program here runs", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.answer = func(string, string) (ProgramsResult, error) {
			return ProgramsResult{}, fmt.Errorf("error: something went wrong")
		}
		if r := w.open(); r.Version != "0.26.0" {
			t.Fatalf("%+v", r)
		}
	})
}

func TestRunningOne(t *testing.T) {
	t.Parallel()
	t.Run("the running current release is reused", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.runAlready(Studio, "0.26.0", true, true, 4100)
		r := w.open()
		if r.Running != "already" || len(w.started)+len(w.signalled) != 0 || !slices.Equal(w.opened, []string{link(4100, 0)}) {
			t.Fatalf("%+v", r)
		}
		if !slices.Equal(r.InWords[:2], []string{"Product Studio 0.26.0 is open in your browser.", "It was already running."}) {
			t.Fatal(r.InWords)
		}
	})
	t.Run("an older running one of this project is stopped and replaced", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		pid := w.runAlready(Studio, "0.24.0", true, true, 4100)
		r := w.open()
		if !slices.Equal(w.signalled, []int{pid}) || r.Running != "replaced" || r.Version != "0.26.0" {
			t.Fatalf("%+v %v", r, w.signalled)
		}
		for _, s := range []string{"An older Product Studio (0.24.0) was running for this project; MACH stopped it and started 0.26.0.",
			"Your drafts were saved as you wrote them; a reply the interviewer was still writing was stopped, and you can ask again."} {
			if !slices.Contains(r.InWords, s) {
				t.Fatal(r.InWords)
			}
		}
	})
	t.Run("one that is not verifiably this project's is never signalled", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.runAlready(Studio, "0.24.0", false, true, 4100)
		r := w.open()
		if len(w.signalled)+len(w.started) != 0 || r.Running != "already" ||
			!strings.Contains(said(r), "MACH left it running because MACH cannot tell which process it is") {
			t.Fatalf("%+v", r)
		}
		// Which release it is cannot be read either, and the sentence still reads as one; it says how to stop it by hand.
		lock := filepath.Join(w.folder(Studio), "lock")
		want := "Product Studio from an earlier release of MACH is running for this project, and MACH left it running because MACH cannot " +
			"tell which process it is. To start the one from MACH 0.26.0, stop that one (run this in a terminal: kill $(lsof -t -- " +
			shellQuote(lock) + ")), then /mach-studio again."
		if !slices.Contains(r.InWords, want) {
			t.Fatalf("want %q in %q", want, r.InWords)
		}
	})
	t.Run("another project's studio is never signalled", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		pid := w.runAlready(Studio, "0.24.0", true, false, 4100)
		w.commandLine = func(int) string { return "/x/mach-studio --project /elsewhere --no-open" }
		w.processes = []Process{{pid, "/x/mach-studio --project /elsewhere --no-open"}}
		w.holdersSet = true
		w.mach("", "app")
		if len(w.signalled) != 0 {
			t.Fatal(w.signalled)
		}
	})
	t.Run("a host from before host.json is found by its command line and replaced", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		pid := w.runAlready(Studio, "0.24.0", true, false, 4100)
		r := w.open()
		if !slices.Equal(w.signalled, []int{pid}) || r.Running != "replaced" ||
			!slices.Contains(r.InWords, "An older Product Studio (an earlier release) was running for this project; MACH stopped it and started 0.26.0.") {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("an older program here never replaces a running newer one", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.24.0", true)
		w.answer = func(string, string) (ProgramsResult, error) { return ProgramsResult{Problem: "No network."}, nil }
		w.runAlready(Studio, "0.26.0", true, true, 4100)
		r := w.open()
		if len(w.signalled) != 0 || r.Running != "already" || r.Version != "0.26.0" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("a stale lock and host file are taken over", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.runAlready(Studio, "0.26.0", true, true, 4100)
		delete(w.running, "studio")
		if r := w.open(); r.Running != "started" || len(w.signalled) != 0 {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("a program that did not stop is left running and said", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.runAlready(Studio, "0.24.0", true, true, 4100)
		w.stopsOnSignal, w.onKill = false, false
		r := w.open()
		if r.Running != "already" || len(w.started) != 0 || !strings.Contains(said(r), "did not stop within 1 seconds") {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("a program that ignores being asked is killed while it holds the lock", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		pid := w.runAlready(Studio, "0.24.0", true, true, 4100)
		w.stopsOnSignal = false
		r := w.open()
		if r.Running != "replaced" || !slices.Equal(w.signalled, []int{pid}) || !slices.Equal(w.killed, []int{pid}) {
			t.Fatalf("%+v %v %v", r, w.signalled, w.killed)
		}
	})
	t.Run("a program that stops as it starts says why", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.start = func(_ []string, _, log string) (int, error) {
			write(t, log, "mach-studio: the project's folder could not be read\n")
			return 9999, nil
		}
		message := w.refused("app-not-started")
		if !strings.HasPrefix(message, "Product Studio stopped as it started: the project's folder could not be read. Its output is in .factory/local/studio/app.log.") {
			t.Fatal(message)
		}
	})
}

func TestBrowserAndWords(t *testing.T) {
	t.Parallel()
	t.Run("a browser that cannot open still gives the link and succeeds", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.openFails = "this computer has no browser opener MACH knows (open on macOS, xdg-open on Linux)"
		r := w.open()
		if r.Opened || r.Link != link(4201, 0) ||
			r.InWords[0] != "Product Studio 0.26.0 is running, but MACH could not open a browser here: "+w.openFails+"." ||
			r.InWords[len(r.InWords)-1] != "Open this link in a browser on this computer; it works once: "+link(4201, 0) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("no browser gives the link", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		r := w.open("--no-browser")
		if r.Opened || len(w.opened) != 0 || r.Link != link(4201, 0) || r.InWords[0] != "Product Studio 0.26.0 is running on this computer." {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("link gives a fresh link without a browser", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.runAlready(Studio, "0.26.0", true, true, 4100)
		r := w.open("link")
		if len(w.opened) != 0 || !slices.Equal(r.InWords, []string{"Product Studio 0.26.0 was already running on this computer.",
			"Open this link in a browser on this computer; it works once: " + link(4100, 0)}) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("stop stops this project's one, and says when none runs", func(t *testing.T) {
		w := newWorld(t)
		pid := w.runAlready(Studio, "0.26.0", true, true, 4100)
		if r := w.open("stop"); !slices.Equal(w.signalled, []int{pid}) || said(r) != "Product Studio is stopped." {
			t.Fatalf("%+v", r)
		}
		if r := w.open("stop"); said(r) != "Product Studio was not running for this project." {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("stop never signals another program", func(t *testing.T) {
		w := newWorld(t)
		w.runAlready(Studio, "0.26.0", false, true, 4100)
		message := w.refused("app-not-stopped", "stop")
		lock := filepath.Join(w.project, ".factory/local/studio/lock")
		if len(w.signalled) != 0 || !strings.Contains(message, "MACH did not stop it: MACH cannot tell which process it is.") ||
			!strings.Contains(message, "To stop it yourself, run this in a terminal: kill $(lsof -t -- "+shellQuote(lock)+")") {
			t.Fatal(message)
		}
	})
	t.Run("the lock holder is stopped with no host file and another command line", func(t *testing.T) {
		w := newWorld(t)
		pid := w.runAlready(Floor, "0.27.0", true, false, 4100)
		w.commandLine = func(p int) string {
			if p == pid {
				return "/old/release/mach-observer --project ./. --mach-run /x/run.py"
			}
			return ""
		}
		if r := w.open("floor", "stop"); !slices.Equal(w.signalled, []int{pid}) || said(r) != "The Factory Floor is stopped." {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("a host file from another project is not trusted", func(t *testing.T) {
		w := newWorld(t)
		pid := w.runAlready(Floor, "0.27.0", true, true, 4100)
		w.host(Floor, "0.27.0", 7777, 1, "/elsewhere")
		w.processes = []Process{{7777, "/x/mach-observer --project /elsewhere"}}
		w.open("floor", "stop")
		if !slices.Equal(w.signalled, []int{pid}) || slices.Contains(w.killed, 7777) {
			t.Fatal(w.signalled, w.killed)
		}
	})
	t.Run("a host file naming this project but another project's process is not trusted", func(t *testing.T) {
		w := newWorld(t)
		pid := w.runAlready(Floor, "0.28.0", true, true, 4100)
		w.host(Floor, "0.28.0", 7777, 1, w.project)
		w.processes = []Process{{7777, "/x/mach-observer --project /elsewhere"}}
		wk := &worker{ctx: context.Background(), project: w.project, n: w.needs(), sys: *w.system()}
		if got, how := wk.identify(Floor); got != pid || how != "lock" {
			t.Fatal(got, how)
		}
		w.open("floor", "stop")
		if !slices.Equal(w.signalled, []int{pid}) {
			t.Fatal(w.signalled)
		}
	})
	t.Run("a host file for this project is trusted without its command line", func(t *testing.T) {
		w := newWorld(t)
		pid := w.runAlready(Floor, "0.28.0", true, true, 4100)
		w.host(Floor, "0.28.0", pid, 1, w.project+"/.")
		w.commandLine = func(p int) string {
			if p == pid {
				return "mach-observer"
			}
			return ""
		}
		wk := &worker{ctx: context.Background(), project: w.project, n: w.needs(), sys: *w.system()}
		if got, how := wk.identify(Floor); got != pid || how != "host" {
			t.Fatal(got, how)
		}
		if r := wk.findRunning(Floor); r == nil || r.version != "0.28.0" {
			t.Fatal(r)
		}
	})
	t.Run("unknown words say the forms", func(t *testing.T) {
		w := newWorld(t)
		code, _, errs := w.mach("", "app", "please", "dance")
		if code != 2 || !strings.Contains(errs, "MACH did not understand 'please dance'. /mach-studio opens Product Studio; /mach-studio link gives its "+
			"link without a browser; /mach-studio stop stops it. /mach floor, /mach floor link and /mach floor stop do the same for the Factory Floor.") {
			t.Fatal(code, errs)
		}
	})
	t.Run("the words may arrive as one argument", func(t *testing.T) {
		w := newWorld(t)
		pid := w.runAlready(Studio, "0.26.0", true, true, 4100)
		w.open("stop ")
		if !slices.Equal(w.signalled, []int{pid}) {
			t.Fatal(w.signalled)
		}
		if app, action, unknown := parseWords([]string{""}, "studio"); app != "studio" || action != "open" || unknown != "" {
			t.Fatal(app, action, unknown)
		}
	})
	t.Run("a project without a factory folder is told the one command", func(t *testing.T) {
		w := newWorld(t)
		if err := os.RemoveAll(filepath.Join(w.project, ".factory")); err != nil {
			t.Fatal(err)
		}
		message := w.refused("no-factory")
		if !strings.Contains(message, "has no .factory folder") || !strings.Contains(message, "then /mach-studio again.") {
			t.Fatal(message)
		}
	})
	t.Run("the commands are named as this install types them", func(t *testing.T) {
		w := newWorld(t)
		wk := &worker{project: w.project, n: w.needs()}
		if wk.commandName(Studio) != "/mach-studio" || wk.commandName(Floor) != "/mach floor" {
			t.Fatal(wk.commandName(Studio), wk.commandName(Floor))
		}
	})
}

func TestAPersonsStartStopsAnOlderAppAndNeverInsideAnExecution(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pid := w.runAlready(Floor, "0.24.0", true, true, 4100)
	w.runAlready(Studio, "0.26.0", true, true, 4101)
	inside := ReplaceOutdated(context.Background(), w.project, func(string) string { return "e-1" }, w.needs())
	if len(inside) != 0 || len(w.signalled) != 0 {
		t.Fatal("nothing is replaced inside a supervised execution", inside)
	}
	said := ReplaceOutdated(context.Background(), w.project, func(string) string { return "" }, w.needs())
	if !slices.Equal(w.signalled, []int{pid}) ||
		!slices.Equal(said, []string{"An older Factory Floor (0.24.0) was running for this project, so MACH stopped it; /mach floor opens the new one."}) {
		t.Fatal(said, w.signalled)
	}
}

func TestTheFloorOpensTheSameWayWithItsOwnOptions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	program := w.install(Floor, "0.26.0", true)
	code, out, errs := w.mach("", "floor")
	var r Result
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatal(code, out, errs)
	}
	argv := w.started[0]
	if r.App != "floor" || r.Running != "started" || !slices.Equal(argv[:3], []string{program, "--project", w.project}) ||
		slices.Contains(argv, "--no-open") || !slices.Contains(argv, "--mach") || slices.Contains(argv, "--mach-run") {
		t.Fatalf("%+v %v", r, argv)
	}
	if r.InWords[0] != "The Factory Floor 0.26.0 is open in your browser." || w.calls[0][0] != "mach-observer" ||
		r.Log != filepath.Join(w.project, ".factory/local/observer/app.log") {
		t.Fatalf("%+v %v", r, w.calls)
	}

	w2 := newWorld(t)
	w2.install(Floor, "0.26.0", true)
	pid := w2.runAlready(Floor, "0.25.0", true, true, 4100)
	code, out, _ = w2.mach("", "floor", "--no-browser")
	_ = json.Unmarshal([]byte(out), &r)
	if code != 0 || !slices.Equal(w2.signalled, []int{pid}) || r.Running != "replaced" ||
		!slices.Contains(r.InWords, "An older Factory Floor (0.25.0) was running for this project; MACH stopped it and started 0.26.0.") ||
		strings.Contains(said(r), "drafts") {
		t.Fatalf("%+v", r)
	}
	_, out, _ = w2.mach("", "app", "stop", "floor")
	r = Result{}
	_ = json.Unmarshal([]byte(out), &r)
	if said(r) != "The Factory Floor is stopped." {
		t.Fatal(out)
	}
}

// forSkill runs `mach app for-skill <skill>` with the typed words on standard input and returns what it answered.
func (w *world) forSkill(skill, typed string) string {
	w.t.Helper()
	code, out, errs := w.mach(typed, "app", "for-skill", skill)
	if code != 0 {
		w.t.Fatalf("the skill's first line never fails: %d %s", code, errs)
	}
	if strings.TrimSpace(out) == "" {
		return ""
	}
	var s string
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		w.t.Fatal(out)
	}
	return s
}

func answerLines(t *testing.T, printed string) []string {
	t.Helper()
	lines := strings.Split(printed, "\n")
	if lines[0] != AnswerBegin || lines[len(lines)-1] != AnswerEnd {
		t.Fatal(printed)
	}
	return lines[1 : len(lines)-1]
}

func TestForSkill(t *testing.T) {
	t.Parallel()
	t.Run("nothing typed opens Product Studio with one line about the terminal", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		said := answerLines(t, w.forSkill("studio", "\n"))
		if said[0] != "Product Studio 0.26.0 is open in your browser." ||
			said[len(said)-1] != "To work here in the terminal instead, type /mach-studio status, or say what you want after /mach-studio." ||
			!slices.Equal(w.opened, []string{link(4201, 0)}) {
			t.Fatal(said)
		}
	})
	t.Run("floor and studio from the run skill", func(t *testing.T) {
		w := newWorld(t)
		w.install(Floor, "0.26.0", true)
		w.install(Studio, "0.26.0", true)
		said := answerLines(t, w.forSkill("run", "floor\n"))
		if said[0] != "The Factory Floor 0.26.0 is open in your browser." || strings.Contains(strings.Join(said, " "), "terminal") {
			t.Fatal(said)
		}
		said = answerLines(t, w.forSkill("run", "  Studio \n"))
		if said[0] != "Product Studio 0.26.0 is open in your browser." || !strings.Contains(said[len(said)-1], "/mach-studio status") || len(w.opened) != 2 {
			t.Fatal(said)
		}
	})
	t.Run("link and stop are the apps' own forms", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		pid := w.runAlready(Studio, "0.26.0", true, true, 4100)
		said := answerLines(t, w.forSkill("studio", "link\n"))
		if said[len(said)-1] != "Open this link in a browser on this computer; it works once: "+link(4100, 0) || len(w.opened) != 0 {
			t.Fatal(said)
		}
		if s := answerLines(t, w.forSkill("studio", "stop\n")); !slices.Equal(s, []string{"Product Studio is stopped."}) || !slices.Equal(w.signalled, []int{pid}) {
			t.Fatal(s)
		}
		w.install(Floor, "0.26.0", true)
		w.runAlready(Floor, "0.26.0", true, true, 4300)
		if s := answerLines(t, w.forSkill("run", "floor link\n")); !strings.Contains(s[len(s)-1], link(4300, 0)) {
			t.Fatal(s)
		}
		if s := answerLines(t, w.forSkill("run", "floor stop\n")); !slices.Equal(s, []string{"The Factory Floor is stopped."}) {
			t.Fatal(s)
		}
	})
	t.Run("any other input prints nothing and does nothing", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.install(Floor, "0.26.0", true)
		quiet := map[string][]string{
			"studio": {"status", "where do things stand", "open the app", "floor", "studio", "link SLICE-004", "stop the interview",
				"add an epic", "SLICE-007", `\!`, "link\nstop", strings.Repeat("x", 5000)},
			"run": {"", "4", "status", "floor please", "floors", "floor link stop", "studio link", "pull", "LOCAL-004", "floor\nfloor",
				"--dry-run floor", "factory start"},
		}
		for skill, inputs := range quiet {
			for _, typed := range inputs {
				if got := w.forSkill(skill, typed+"\n"); got != "" {
					t.Fatal(skill, typed, got)
				}
			}
		}
		if len(w.started)+len(w.opened)+len(w.calls) != 0 {
			t.Fatal(w.started, w.opened, w.calls)
		}
	})
	t.Run("unknown skills and bad arguments print nothing", func(t *testing.T) {
		w := newWorld(t)
		for _, args := range [][]string{{"build"}, {}, {"studio", "run"}} {
			code, out, _ := w.mach("", append([]string{"app", "for-skill"}, args...)...)
			if code != 0 || strings.TrimSpace(out) != "" {
				t.Fatal(args, code, out)
			}
		}
		if len(w.started) != 0 {
			t.Fatal(w.started)
		}
	})
	t.Run("nothing opens inside a supervised Factory execution", func(t *testing.T) {
		w := newWorld(t)
		w.install(Studio, "0.26.0", true)
		w.execution = "exec-1"
		if w.forSkill("studio", "\n") != "" || w.forSkill("run", "floor\n") != "" || len(w.started)+len(w.opened) != 0 {
			t.Fatal("something opened inside an execution")
		}
	})
	t.Run("a failure is said between the lines and still succeeds", func(t *testing.T) {
		w := newWorld(t)
		if err := os.RemoveAll(filepath.Join(w.project, ".factory")); err != nil {
			t.Fatal(err)
		}
		said := answerLines(t, w.forSkill("run", "floor\n"))
		if !strings.Contains(said[0], "has no .factory folder") || !strings.Contains(said[0], "then /mach floor again.") {
			t.Fatal(said)
		}
	})
}

func TestNothingStartsSignalsOrOpensWithTheSwitchSet(t *testing.T) {
	t.Parallel()
	sys := RealSystem(func(name string) string {
		if name == NoStartEnv {
			return "1"
		}
		return ""
	})
	dir := t.TempDir()
	if _, err := sys.Start([]string{"/bin/sleep", "60"}, dir, filepath.Join(dir, "log")); err == nil {
		t.Fatal("a program was started")
	}
	if _, err := os.Stat(filepath.Join(dir, "log")); err == nil {
		t.Fatal("the log was made")
	}
	if err := sys.Signal(os.Getpid(), false); err == nil {
		t.Fatal("a process was signalled")
	}
	if why := sys.Open(context.Background(), link(4100, 0)); !strings.Contains(why, "switched off") {
		t.Fatal(why)
	}
}

func TestOnlyALoopbackOneTimeLinkIsEverOpened(t *testing.T) {
	t.Parallel()
	sys := RealSystem(func(string) string { return "" })
	for _, bad := range []string{"https://example.com/?t=" + token, "http://127.0.0.1:80/", "http://localhost:4100/?t=" + token,
		link(4100, 0) + " --x", "file:///etc/passwd"} {
		if got := sys.Open(context.Background(), bad); got != "the link is not one of MACH's own" {
			t.Fatal(bad, got)
		}
	}
}

func TestAPlantedLinkFileIsNotFollowed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "elsewhere"), link(4100, 0)+"\n")
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "link")); err != nil {
		t.Skip("no symbolic links here")
	}
	if readLink(dir) != "" {
		t.Fatal("a link was followed")
	}
	_ = os.Remove(filepath.Join(dir, "link"))
	write(t, filepath.Join(dir, "link"), "http://example.com/?t="+token+"\n")
	if readLink(dir) != "" {
		t.Fatal("a link that is not MACH's was read")
	}
}

func TestIsOursReadsTheProgramNameAndTheProject(t *testing.T) {
	t.Parallel()
	lines := map[int]string{11: "/p/.factory/bin/mach-studio --project /proj --mach /m/mach --no-open",
		12: "/usr/bin/env mach-studio --project /proj", 13: "/p/mach-studio --project /proj2"}
	sys := System{
		Alive:       func(pid int) bool { _, ok := lines[pid]; return ok },
		CommandLine: func(_ context.Context, pid int) string { return lines[pid] },
	}
	w := &worker{ctx: context.Background(), project: "/proj", sys: sys}
	if !w.isOurs(Studio, 11) || w.isOurs(Studio, 12) || w.isOurs(Studio, 13) || w.isOurs(Floor, 11) || w.isOurs(Studio, 14) {
		t.Fatal("is ours")
	}
}
