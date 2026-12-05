package verify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"mach/internal/proc"
)

// app is one run of the project's app (0.38.1 app_run.App): started, awaited until ready, seeded, and always stopped.
// The app is a proc.Run in its own goroutine; stopping it runs the recipe's stop command, then ends the run's context,
// which kills the whole process group. Waiting uses elapsed time, not a clock: nothing here is a record's time.
type app struct {
	recipe  *Recipe
	dir     string
	logPath string
	envFor  func(argv []string) (env []string, command []string) // the project's command environment for one command

	port       int
	ready      bool
	problem    string
	seconds    float64
	stoppedHow []string
	detached   bool    // the start command ended well and the app runs on in the background
	needsStop  *string // set when a background start has no stop command: the likely one, or ""

	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	result  proc.Result
	runErr  error
	started bool
	log     *os.File
}

const settle = 500 * time.Millisecond // how long the started process must stay alive once it looks ready

// appGrace is how long the app's process group has to end once asked, before it is killed (0.38.1 app_run.App.stop:
// SIGTERM, 10 seconds, SIGKILL), so a server can close its connections and files.
const appGrace = 10 * time.Second

func newApp(recipe *Recipe, dir, logPath string, envFor func([]string) ([]string, []string)) (*app, error) {
	a := &app{recipe: recipe, dir: dir, logPath: logPath, envFor: envFor}
	if recipe.hasToken() {
		port, err := freePort()
		if err != nil {
			return nil, fmt.Errorf("finding a free port for the app: %w", err)
		}
		a.port = port
		a.recipe = recipe.filled(port)
	}
	return a, nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// command is a recipe command's argv and environment: the project's, then the recipe's env, MACH_APP_PORT and
// MACH_BASE_URL.
func (a *app) command(line string) ([]string, []string, error) {
	words, err := proc.Split(line)
	if err != nil || len(words) == 0 {
		return nil, nil, fmt.Errorf("'%s' cannot be read as a command", line)
	}
	env, argv := a.envFor(words)
	for k, v := range a.recipe.Env {
		env = setEnv(env, k, v)
	}
	if a.port != 0 {
		env = setEnv(env, "MACH_APP_PORT", strconv.Itoa(a.port))
	}
	if a.recipe.BaseURL != "" {
		env = setEnv(env, "MACH_BASE_URL", a.recipe.BaseURL)
	}
	return argv, env, nil
}

func setEnv(env []string, name, value string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != name {
			out = append(out, kv)
		}
	}
	return append(out, name+"="+value)
}

func (a *app) write(text string) {
	f, err := os.OpenFile(a.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(text)
}

func stampNow() string { return time.Now().Format("2006-01-02 15:04:05") }

// taken is what already answers where this app should, before MACH starts it; "" when nothing does.
func (a *app) taken(ctx context.Context) string {
	r := a.recipe.Ready
	if r.URL != "" && answers(r.URL) {
		port := 80
		if u, err := url.Parse(r.URL); err == nil {
			if p, err := strconv.Atoi(u.Port()); err == nil {
				port = p
			} else if u.Scheme == "https" {
				port = 443
			}
		}
		return fmt.Sprintf("%s already answers, on port %d%s", r.URL, port, whoListens(ctx, port))
	}
	if r.Port != nil && !r.Port.Token && portOpen(r.Port.N) {
		return fmt.Sprintf("port %d is already taken%s", r.Port.N, whoListens(ctx, r.Port.N))
	}
	return ""
}

func whoListens(ctx context.Context, port int) string {
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"lsof", "-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN", "-Fpc"}, Timeout: 5 * time.Second})
	if err != nil {
		return ""
	}
	pid, name := "", ""
	for _, line := range strings.Split(res.Stdout, "\n") {
		if pid == "" && strings.HasPrefix(line, "p") {
			pid = line[1:]
		}
		if name == "" && strings.HasPrefix(line, "c") {
			name = line[1:]
		}
	}
	if pid == "" {
		return ""
	}
	if name != "" {
		return fmt.Sprintf(" (process %s, %s)", pid, name)
	}
	return fmt.Sprintf(" (process %s)", pid)
}

func portOpen(port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
		if err == nil {
			c.Close()
			return true
		}
	}
	return false
}

// localClient follows a redirect only while it stays on this machine.
var localClient = &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
	if !isLocal(req.URL.String()) {
		return http.ErrUseLastResponse
	}
	return nil
}}

// answers reports whether a local address gives any HTTP answer: a 404 or a 500 still means it is up.
func answers(address string) bool {
	if !isLocal(address) {
		return false
	}
	resp, err := localClient.Get(address)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

func (a *app) stopNeeded() string {
	likely := likelyStop(a.recipe.Start)
	a.needsStop = &likely
	if likely != "" {
		return fmt.Sprintf("The app starts in the background, so MACH can stop it only with a stop command, and the recipe has none: add --stop \"%s\".", likely)
	}
	return "The app starts in the background, so MACH can stop it only with a stop command, and the recipe has none: add --stop with the command that stops it."
}

func (a *app) finished() (bool, proc.Result, error) {
	select {
	case <-a.done:
		a.mu.Lock()
		defer a.mu.Unlock()
		return true, a.result, a.runErr
	default:
		return false, proc.Result{}, nil
	}
}

// start starts the app and waits until it is ready, then seeds it. It reports whether the app is ready; problem says
// why not.
func (a *app) start(ctx context.Context) bool {
	if a.recipe.Detached && a.recipe.Stop == "" {
		a.problem = a.stopNeeded() + " MACH did not start it."
		return false
	}
	if busy := a.taken(ctx); busy != "" {
		a.problem = fmt.Sprintf("Before MACH started the app, %s. MACH did not start it, so it cannot drive another program by mistake. "+
			"Stop that program, or write %s in verify.run where the port goes (for example '--port %s' and ready "+
			"'http://127.0.0.1:%s/'), and MACH picks a free port for each start.", busy, portToken, portToken, portToken)
		a.write(fmt.Sprintf("\n=== %s not started: %s\n", stampNow(), busy))
		return false
	}
	a.write(fmt.Sprintf("\n=== %s $ %s (in %s)\n", stampNow(), a.recipe.Start, a.dir))
	argv, env, err := a.command(a.recipe.Start)
	if err != nil {
		a.problem = "The start command could not run: " + err.Error() + "."
		return false
	}
	log, err := os.OpenFile(a.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		a.problem = "The app's log could not be opened: " + err.Error() + "."
		return false
	}
	a.log = log
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	a.cancel, a.done, a.started = cancel, make(chan struct{}), true
	go func() {
		// The log is handed to the app itself, so what it leaves running in the background (a detached start) can
		// write on; the group outlives the start command until stop ends it.
		res, err := proc.Run(runCtx, proc.Cmd{Argv: argv, Dir: a.dir, Env: env, Stdout: log, Stderr: log, Grace: appGrace})
		a.mu.Lock()
		a.result, a.runErr = res, err
		a.mu.Unlock()
		close(a.done)
	}()
	began := time.Now()
	limit := time.Duration(a.recipe.Timeout) * time.Second
	for {
		over, res, runErr := a.finished()
		if over && runErr != nil {
			var nf *proc.NotFound
			if errors.As(runErr, &nf) {
				a.problem = "The start command could not run: " + runErr.Error() + "."
			} else {
				a.problem = "The start command could not run: " + runErr.Error() + "."
			}
			break
		}
		if over && res.Code != 0 {
			a.problem = fmt.Sprintf("The start command ended (exit code %d) before the app was ready, so MACH did not drive anything. What it printed:\n%s",
				res.Code, a.tail(15))
			break
		}
		if over && !a.detached {
			a.detached = true
			a.write("\n(the start command ended well: the app runs in the background; MACH waits for it to be ready)\n")
		}
		if a.isReady() {
			if !a.detached {
				time.Sleep(settle) // still alive a moment later: a start that answers and ends at once is not ready
				if over, _, _ := a.finished(); over {
					continue
				}
			}
			a.ready = true
			break
		}
		if time.Since(began) >= limit {
			a.problem = fmt.Sprintf("The app was not ready after %d seconds, so MACH stopped it.", a.recipe.Timeout)
			break
		}
		select {
		case <-ctx.Done():
			a.problem = "The verification was stopped before the app was ready."
			a.seconds = seconds(time.Since(began))
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
	a.seconds = seconds(time.Since(began))
	if a.ready && a.detached && a.recipe.Stop == "" {
		// Started in the background with no way to stop it: never driven. stop tries the likely command once, to clean up.
		a.ready, a.problem = false, a.stopNeeded()
	}
	if a.ready && a.recipe.Seed != "" {
		a.write(fmt.Sprintf("\n=== seed $ %s\n", a.recipe.Seed))
		argv, env, err := a.command(a.recipe.Seed)
		if err != nil {
			a.ready, a.problem = false, "The seed command did not finish: "+err.Error()+"."
			return false
		}
		res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: a.dir, Env: env, Timeout: max(30, limit/time.Second) * time.Second})
		if err != nil {
			a.ready, a.problem = false, "The seed command did not finish: "+err.Error()+"."
		} else {
			a.write(res.Stdout + res.Stderr + fmt.Sprintf("\n(seed exit code %d)\n", res.Code))
			if res.Code != 0 {
				a.ready, a.problem = false, fmt.Sprintf("The seed command failed (exit code %d).", res.Code)
			}
		}
	}
	return a.ready
}

func seconds(d time.Duration) float64 { return float64(int(d.Seconds()*10+0.5)) / 10 }

func (a *app) logHas(line string) bool {
	data, err := os.ReadFile(a.logPath)
	if err != nil {
		return false
	}
	text := string(data)
	if i := strings.LastIndex(text, "\n=== "); i >= 0 {
		text = text[i:]
	}
	return strings.Contains(text, line)
}

func (a *app) isReady() bool {
	if !a.started {
		return false
	}
	if over, _, _ := a.finished(); over && !a.detached {
		return false
	}
	r := a.recipe.Ready
	if r.Log != "" && !a.logHas(r.Log) {
		return false
	}
	if r.Port != nil && !portOpen(r.Port.N) {
		return false
	}
	if r.URL != "" && !answers(r.URL) {
		return false
	}
	return true
}

// stop is always safe to call: the stop command if any (or, for a background start that did start something, the
// likely one, once), then the whole process group ended.
func (a *app) stop(ctx context.Context) {
	command := a.recipe.Stop
	if command == "" && a.detached && a.needsStop != nil {
		command = *a.needsStop
	}
	ctx = context.WithoutCancel(ctx) // a stopped verification still stops the app
	if command != "" {
		argv, env, err := a.command(command)
		if err == nil {
			res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: a.dir, Env: env, Timeout: 30 * time.Second})
			if err != nil {
				a.write(fmt.Sprintf("\n=== stop command did not finish: %v\n", err))
			} else {
				a.write(fmt.Sprintf("\n=== stop $ %s (exit code %d)\n%s%s", command, res.Code, res.Stdout, res.Stderr))
				a.stoppedHow = append(a.stoppedHow, "stop command")
			}
		} else {
			a.write(fmt.Sprintf("\n=== stop command did not finish: %v\n", err))
		}
	}
	if a.started {
		if over, res, _ := a.finished(); over {
			proc.StopGroup(res.Pid, appGrace) // the start command has ended; what it left in its group has not
		} else {
			a.cancel() // proc.Run asks the group to end, and kills it when the grace has passed
		}
		select {
		case <-a.done:
		case <-time.After(appGrace + 5*time.Second):
		}
		a.stoppedHow = append(a.stoppedHow, "process group ended")
		a.started = false
	}
	if a.log != nil {
		a.log.Close()
		a.log = nil
	}
}

// tail is the last lines of the app's log.
func (a *app) tail(lines int) string {
	data, err := os.ReadFile(a.logPath)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}
