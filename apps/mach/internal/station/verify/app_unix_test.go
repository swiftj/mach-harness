//go:build unix

package verify

import (
	"encoding/json/jsontext"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// From tests/test_verify_faster.py (AppRunTest, RecipeTest): MACH runs the app, never another program, and always
// stops it. The apps are stand-ins: small scripts that serve a folder on a local port.

// A small web app: a child web server, both process IDs written down, and the MAIL_URL it was started with printed.
const wrapperApp = `import os, subprocess, sys
child = subprocess.Popen([sys.executable, "-m", "http.server", sys.argv[2], "--bind", "127.0.0.1"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
with open(sys.argv[1], "w") as handle:
    handle.write(f"{os.getpid()} {child.pid}")
print("serving, MAIL_URL=" + str(os.environ.get("MAIL_URL")), flush=True)
child.wait()
`

// A background start, as docker compose up -d is: it starts a server in its own session and ends at once.
const backgroundApp = `import os, subprocess, sys
child = subprocess.Popen([sys.executable, "-m", "http.server", sys.argv[2], "--bind", "127.0.0.1"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
with open(sys.argv[1], "w") as handle:
    handle.write(str(child.pid))
`

// Its stop command: ends that server and leaves a mark that it ran.
const backgroundStop = `import os, signal, sys
os.kill(int(open(sys.argv[1]).read()), signal.SIGTERM)
with open(sys.argv[2], "a") as handle:
    handle.write("stopped\n")
`

const httpDriver = `import os, sys
import mach_verify as mv
print("argv", sys.argv[1:])
print("env", os.environ.get("MACH_BASE_URL"))
print("helper", mv.__file__)
page = mv.http("GET", "/")
mv.expect(page.status == 200, "the app answers")
`

func freeTestPort(t *testing.T) int {
	t.Helper()
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// gone reports whether the process has ended.
func gone(pid int) bool {
	end := time.Now().Add(6 * time.Second)
	for time.Now().Before(end) {
		var status syscall.WaitStatus
		syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func (f *fx) outside(name string) string {
	return filepath.Join(filepath.Dir(f.p.Dir), "outside", name)
}

func (f *fx) pids(path string) []int {
	var out []int
	for _, w := range strings.Fields(f.read(path)) {
		n, _ := strconv.Atoi(w)
		out = append(out, n)
	}
	return out
}

func (f *fx) servedRecipe(timeout, port int) (map[string]any, string, int) {
	if port == 0 {
		port = freeTestPort(f.t)
	}
	wrapper, pids := f.outside("wrapper.py"), f.outside("pids.txt")
	f.write(wrapper, wrapperApp)
	return map[string]any{"start": fmt.Sprintf("python3 %s %s %d", wrapper, pids, port), "ready": map[string]any{"url": fmt.Sprintf("http://127.0.0.1:%d/", port)},
		"timeout": timeout}, pids, port
}

func (f *fx) driver(check, text string) { f.write(f.ev(checksDir, check, driverFile), text) }

func apiTicket(t *testing.T) *fx {
	f := built(t)
	f.setCell(map[string]any{"app_type": "api"})
	return f
}

func TestMACHStartsTheAppPassesItsAddressAndAlwaysStopsIt(t *testing.T) {
	f := apiTicket(t)
	recipe, pids, port := f.servedRecipe(30, 0)
	f.configure(map[string]any{"run": recipe})
	started := f.start()
	has(t, started["app"].(map[string]any)["said"].(string), "MACH starts the app with")
	f.driver("AC-01", httpDriver)
	done := f.ok("capture", ticket, "AC-01")
	eq(t, done["status"], any("CAPTURED"))
	eq(t, done["checks"].([]any)[0].(map[string]any)["exit_code"], any(float64(0)))
	log := f.read(f.ev(checksDir, "AC-01", runLog))
	has(t, log, fmt.Sprintf("argv ['--base-url', 'http://127.0.0.1:%d']", port))
	has(t, log, fmt.Sprintf("env http://127.0.0.1:%d", port))
	helper, _ := helperPath(f.p.Dir)
	has(t, log, "helper "+helper) // MACH's helper, first on the path
	has(t, f.read(f.ev(checksDir, "AC-01", "01-get.http")), "HTTP 200")
	for _, pid := range f.pids(pids) {
		if !gone(pid) {
			t.Fatalf("process %d was left running", pid)
		}
	}
	os.Remove(pids)
	f.driver("AC-02", "raise SystemExit('the driver broke')\n")
	eq(t, f.ok("capture", ticket, "AC-02")["status"], any("DRIVER_FAILED"))
	for _, pid := range f.pids(pids) {
		if !gone(pid) {
			t.Fatalf("process %d was left running after a failed driver", pid)
		}
	}
	eq(t, f.p.GitIn(f.work(), "status", "--porcelain", "--ignored"), "")
}

func TestAHungStartHitsTheTimeLimitAndTheFallbackLastsOneRun(t *testing.T) {
	f := apiTicket(t)
	pidfile := f.outside("hung.txt")
	f.write(f.outside("hung.sh"), "echo $$ > "+pidfile+"\nexec sleep 120\n")
	f.configure(map[string]any{"run": map[string]any{"start": "sh " + f.outside("hung.sh"), "ready": map[string]any{"port": freeTestPort(t)}, "timeout": 2}})
	f.start()
	f.driver("AC-01", "print('never runs')\n")
	for attempt := 1; attempt <= 2; attempt++ {
		began := time.Now()
		done := f.ok("capture", ticket, "AC-01")
		if time.Since(began) > 30*time.Second {
			t.Fatal("the start was not stopped at its limit")
		}
		eq(t, done["status"], any("APP_NOT_READY"))
		eq(t, done["tries"], any(float64(attempt)))
		has(t, done["problem"].(string), "not ready after 2 seconds, so MACH stopped it")
		if !gone(f.pids(pidfile)[0]) {
			t.Fatal("the hung app was left running")
		}
	}
	done := f.ok("capture", ticket, "AC-01")
	eq(t, done["status"], any("PROVEN_BY_TESTS"))
	has(t, done["said"].(string), "MACH proves this verification by the builder's tests instead")
	eq(t, f.status()["proof"], any("tests"))
	// A fresh start tries the app again: the fallback never sticks.
	eq(t, f.start()["proof"].(map[string]any)["proof"], any("drive"))
}

func TestSaveRunGuessesNeverCountAndAWorkingRecipeOverridesAFallback(t *testing.T) {
	f := apiTicket(t)
	f.start()
	for i := 0; i < 4; i++ {
		done := f.ok("save-run", ticket, "--start", "sh -c 'exit 1'", "--ready", strconv.Itoa(freeTestPort(t)))
		eq(t, done["status"], any("NOT_READY"))
		has(t, done["problem"].(string), "ended (exit code 1) before the app was ready")
	}
	eq(t, len(f.results().RunTries), 0)
	eq(t, f.status()["proof"], any("drive"))
	// The recipe in force cannot start the app: after the cap, this run is proven by tests ...
	f.configure(map[string]any{"run": map[string]any{"start": "sh -c 'exit 2'", "ready": map[string]any{"port": freeTestPort(t)}}})
	f.driver("AC-01", "print('x')\n")
	var done map[string]any
	for i := 0; i < 3; i++ {
		done = f.ok("capture", ticket, "AC-01")
	}
	eq(t, done["status"], any("PROVEN_BY_TESTS"))
	// ... until a recipe that works is saved: then it drives again at once, and it is kept in the settings.
	recipe, _, _ := f.servedRecipe(30, 0)
	saved := f.ok("save-run", ticket, "--start", recipe["start"].(string), "--ready", recipe["ready"].(map[string]any)["url"].(string))
	has(t, saved["said"].(string), "drives it again")
	eq(t, f.status()["proof"], any("drive"))
	config := f.read(f.p.Path(".factory", "config.json"))
	has(t, config, recipe["start"].(string))
	if !jsontext.Value(config).IsValid() {
		t.Fatal(config)
	}
}

func TestSomethingAlreadyOnThePortIsNeverDriven(t *testing.T) {
	f := apiTicket(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("another program")) })}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	port := l.Addr().(*net.TCPAddr).Port
	recipe, pids, _ := f.servedRecipe(30, port)
	f.configure(map[string]any{"run": recipe})
	f.start()
	f.driver("AC-01", httpDriver)
	done := f.ok("capture", ticket, "AC-01")
	eq(t, done["status"], any("APP_NOT_READY"))
	has(t, done["problem"].(string), fmt.Sprintf("already answers, on port %d", port))
	has(t, done["problem"].(string), "{port}")
	if _, err := os.Stat(pids); err == nil {
		t.Fatal("MACH started the app although the port was taken")
	}
	// With {port} in the recipe, MACH picks a free port and passes it on.
	f.configure(map[string]any{"run": map[string]any{"start": strings.TrimSuffix(recipe["start"].(string), strconv.Itoa(port)) + "{port}",
		"ready": "http://127.0.0.1:{port}/"}})
	f.start()
	f.driver("AC-01", httpDriver)
	done = f.ok("capture", ticket, "AC-01")
	if done["status"] != "CAPTURED" {
		t.Fatal(f.read(f.ev(checksDir, "AC-01", runLog)), f.read(f.ev(appLog)))
	}
	hasNot(t, f.read(f.ev(checksDir, "AC-01", runLog)), fmt.Sprintf(":%d", port))
	has(t, f.read(f.ev(checksDir, "AC-01", "01-get.http")), "HTTP 200")
}

func TestACheckCarriesItsOwnOverridesForItsCaptureOnly(t *testing.T) {
	f := apiTicket(t)
	recipe, _, _ := f.servedRecipe(30, 0)
	f.configure(map[string]any{"run": recipe})
	before := f.read(f.p.Path(".factory", "config.json"))
	f.start()
	f.driver("AC-01", httpDriver)
	f.driver("AC-03", httpDriver)
	f.write(f.ev(checksDir, "AC-03", checkRunFile), map[string]any{"env": map[string]any{"MAIL_URL": "http://127.0.0.1:9/not-responding"}})
	done := f.ok("capture", ticket, "AC-01", "AC-03")
	has(t, done["app"].(string), "with AC-03's own overrides")
	appLogText := f.read(f.ev(appLog))
	has(t, appLogText, "MAIL_URL=None")
	has(t, appLogText, "MAIL_URL=http://127.0.0.1:9/not-responding")
	eq(t, f.read(f.p.Path(".factory", "config.json")), before) // never saved
	f.write(f.ev(checksDir, "AC-03", checkRunFile), map[string]any{"env": map[string]any{"MAIL_TOKEN": "x"}})
	has(t, f.refused("secret-in-overrides", "capture", ticket, "AC-03"), "looks like a secret")
}

func TestADriversOwnChildrenAreEnded(t *testing.T) {
	f := built(t)
	f.start()
	child := f.outside("child.txt")
	f.write(child, "")
	f.driver("AC-01", fmt.Sprintf("import subprocess, sys\np = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)'])\n"+
		"open(%q, 'w').write(str(p.pid))\nprint('left a child behind')\n", child))
	f.ok("capture", ticket, "AC-01", "--no-app")
	if !gone(f.pids(child)[0]) {
		t.Fatal("the driver's child was left running")
	}
	f.driver("AC-02", fmt.Sprintf("import subprocess, sys, time\np = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)'])\n"+
		"open(%q, 'w').write(str(p.pid))\ntime.sleep(60)\n", child))
	done := f.ok("capture", ticket, "AC-02", "--no-app", "--timeout", "2")
	eq(t, done["checks"].([]any)[0].(map[string]any)["exit_code"], any(float64(124)))
	if !gone(f.pids(child)[0]) {
		t.Fatal("the driver's child was left running at the time limit")
	}
}

type background struct {
	recipe    map[string]any
	pid, mark string
}

func (f *fx) background(n int, stop bool, detached *bool, timeout int) background {
	port := freeTestPort(f.t)
	start, halt := f.outside("background.py"), f.outside("background_stop.py")
	f.write(start, backgroundApp)
	f.write(halt, backgroundStop)
	pid, mark := f.outside(fmt.Sprintf("background-%d.pid", n)), f.outside(fmt.Sprintf("stopped-%d.txt", n))
	f.t.Cleanup(func() {
		if data, err := os.ReadFile(pid); err == nil {
			if p, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				syscall.Kill(p, syscall.SIGKILL)
			}
		}
	})
	r := map[string]any{"start": fmt.Sprintf("python3 %s %s %d", start, pid, port), "ready": fmt.Sprintf("http://127.0.0.1:%d/", port), "timeout": timeout}
	if stop {
		r["stop"] = fmt.Sprintf("python3 %s %s %s", halt, pid, mark)
	}
	if detached != nil {
		r["detached"] = *detached
	}
	return background{r, pid, mark}
}

func TestADetachedStartIsDrivenAndItsStopCommandAlwaysRuns(t *testing.T) {
	f := apiTicket(t)
	yes := true
	b := f.background(1, true, &yes, 30)
	f.configure(map[string]any{"run": b.recipe})
	f.start()
	f.driver("AC-01", httpDriver)
	done := f.ok("capture", ticket, "AC-01")
	eq(t, done["status"], any("CAPTURED"))
	has(t, done["app"].(string), "stop command")
	has(t, f.read(f.ev(checksDir, "AC-01", "01-get.http")), "HTTP 200")
	eq(t, f.read(b.mark), "stopped\n")
	if !gone(f.pids(b.pid)[0]) {
		t.Fatal("the background app was left running")
	}
	f.driver("AC-02", "raise SystemExit('the driver broke')\n")
	eq(t, f.ok("capture", ticket, "AC-02")["status"], any("DRIVER_FAILED"))
	eq(t, f.read(b.mark), "stopped\nstopped\n")
}

func TestADetachedStartThatNeverGetsReadyIsStillStopped(t *testing.T) {
	f := apiTicket(t)
	b := f.background(1, true, nil, 2)
	b.recipe["ready"] = fmt.Sprintf("http://127.0.0.1:%d/", freeTestPort(t)) // the app starts, but nothing answers where MACH waits
	f.configure(map[string]any{"run": b.recipe})
	f.start()
	f.driver("AC-01", httpDriver)
	eq(t, f.ok("capture", ticket, "AC-01")["status"], any("APP_NOT_READY"))
	eq(t, f.read(b.mark), "stopped\n")
	if !gone(f.pids(b.pid)[0]) {
		t.Fatal("the background app was left running")
	}
}

func TestADetachedStartWithoutAStopCommandFallsToTestsAndSaysWhatToAdd(t *testing.T) {
	f := apiTicket(t)
	yes := true
	b := f.background(1, false, &yes, 30)
	f.configure(map[string]any{"run": b.recipe})
	f.start()
	f.driver("AC-01", httpDriver)
	done := f.ok("capture", ticket, "AC-01")
	eq(t, done["status"], any("PROVEN_BY_TESTS"))
	has(t, done["said"].(string), "can stop it only with a stop command")
	if _, err := os.Stat(b.pid); err == nil {
		t.Fatal("MACH started an app it could not stop")
	}
	has(t, done["next"].(string), "--stop")
	// save-run asks for the stop command with the likely one, and keeps nothing until it is given.
	f.start()
	compose := f.ok("save-run", ticket, "--start", "docker compose up -d", "--ready", strconv.Itoa(freeTestPort(t)), "--detached")
	eq(t, compose["status"], any("NEEDS_STOP"))
	eq(t, compose["likely_stop"], any("docker compose down"))
	inferred := f.background(2, false, nil, 30)
	eq(t, f.ok("save-run", ticket, "--start", inferred.recipe["start"].(string), "--ready", inferred.recipe["ready"].(string))["status"], any("NEEDS_STOP"))
	has(t, f.read(f.p.Path(".factory", "config.json")), b.recipe["start"].(string)) // nothing was saved
	complete := f.background(3, true, nil, 30)
	saved := f.ok("save-run", ticket, "--start", complete.recipe["start"].(string), "--ready", complete.recipe["ready"].(string), "--stop", complete.recipe["stop"].(string))
	eq(t, saved["status"], any("SAVED"))
	eq(t, saved["recipe"].(map[string]any)["detached"], any(true))
}

func TestAnAppThatCannotRunHereIsProvenByTests(t *testing.T) {
	f := built(t)
	f.setCell(map[string]any{"app_type": "mobile"})
	f.screen.tools = []string{"python3"}
	started := f.start()
	eq(t, started["proof"].(map[string]any)["proof"], any("tests"))
	has(t, started["proof"].(map[string]any)["said"].(string), "This mobile app cannot run here")
	eq(t, len(strs(started["required_evidence"])), 0)
	eq(t, len(f.screen.calls), 0)
}

func TestReadyAndTheDefaults(t *testing.T) {
	t.Parallel()
	read := func(raw string) *Recipe {
		r, err := normalise(jsontext.Value(raw))
		if err != nil {
			t.Fatal(raw, err)
		}
		return r
	}
	eq(t, read(`{"start": "npm run dev", "ready": "4173"}`).BaseURL, "http://127.0.0.1:4173")
	eq(t, read(`{"start": "x", "ready": "http://localhost:3000/health"}`).BaseURL, "http://localhost:3000")
	eq(t, read(`{"start": "x", "ready": "Listening on"}`).Ready.Log, "Listening on")
	eq(t, read(`{"start": "x --port {port}", "ready": "{port}"}`).Ready.Port.Token, true)
	eq(t, read(`{"start": "docker compose up", "ready": {"port": 80}, "stop": "kill the process group"}`).Stop, "")
	for raw, said := range map[string]string{`{"ready": 1}`: "needs 'start'", `{"start": "x"}`: "needs 'ready'",
		`{"start": "x", "ready": "http://10.0.0.2/"}`: "localhost only"} {
		_, err := normalise(jsontext.Value(raw))
		if err == nil {
			t.Fatal(raw)
		}
		has(t, err.Error(), said)
	}
}

func TestAReadyLineAndAStartThatEnds(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	log := filepath.Join(dir, "app.log")
	plain := func(argv []string) ([]string, []string) { return os.Environ(), argv }
	run := func(raw string) *app {
		r, err := normalise(jsontext.Value(raw))
		if err != nil {
			t.Fatal(err)
		}
		a, err := newApp(r, dir, log, plain)
		if err != nil {
			t.Fatal(err)
		}
		a.start(t.Context())
		a.stop(t.Context())
		return a
	}
	a := run(`{"start": "sh -c 'echo Listening on 1; exec sleep 60'", "ready": "Listening on", "timeout": 20}`)
	eq(t, a.ready, true)
	// A start that ends well runs the app in the background: never driven without a stop command to stop it.
	ended := run(`{"start": "sh -c 'echo Listening on 1'", "ready": "Listening on", "timeout": 20}`)
	eq(t, ended.ready, false)
	has(t, ended.problem, "starts in the background")
	// One that ends with an error is a failed start.
	failed := run(`{"start": "sh -c 'exit 4'", "ready": "Listening on", "timeout": 20}`)
	eq(t, failed.ready, false)
	has(t, failed.problem, "ended (exit code 4) before the app was ready")
}

func TestTheLikelyStopCommand(t *testing.T) {
	t.Parallel()
	eq(t, likelyStop("docker compose up -d"), "docker compose down")
	eq(t, likelyStop("docker compose -f dev.yml up -d web"), "docker compose -f dev.yml down")
	eq(t, likelyStop("docker-compose up -d"), "docker-compose down")
	eq(t, likelyStop("docker run -d --name shop -p 8080:80 shop"), "docker rm -f shop")
	eq(t, likelyStop("npm run dev"), "")
}
