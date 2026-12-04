package supervise

import (
	"encoding/json/v2"
	"flag"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/models"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Commands is this package's verbs: `mach factory status|start|enable|pause|resume|disable|stop|tick|serve`, the
// internal `factory exec` and `factory wake`, the short forms `mach stop|pause|resume`, `mach requests monitor`, and
// `mach model-used`.
func Commands(n Needs, sys System) []*cli.Command {
	c := &commands{n: n, sys: sys}
	return []*cli.Command{
		{Name: "factory", Summary: "the Factory on this machine: status, start, pause, resume, stop, disable", Sub: []*cli.Command{
			{Name: "status", Summary: "what is in force here and what the supervisor is doing; changes nothing", Run: c.status},
			{Name: "start", Summary: "turn the Factory on here and run it in the background until stopped, in one step; again to change a setting",
				Flags: enableFlags, Run: c.start},
			{Name: "enable", Summary: "the same as factory start", Flags: enableFlags, Run: c.start},
			{Name: "pause", Summary: "dispatch and start nothing new", Run: c.pause},
			{Name: "resume", Summary: "check readiness again, then carry on: the supervisor is started or woken", Flags: resumeFlags, Run: c.resume},
			{Name: "disable", Summary: "revoke automatic execution on this machine; it stays off until started again", Flags: disableFlags, Run: c.disable},
			{Name: "stop", Summary: "end running executions now, and the supervisor; pull or start starts it again", Flags: stopFlags, Run: c.stop},
			{Name: "tick", Summary: "one supervisor pass", Run: c.tick},
			{Name: "serve", Summary: "run the supervisor until stopped, the Factory is disabled here, or (lifetime session) its session ends",
				Flags: serveFlags, Run: c.serve},
			{Name: "exec", Summary: "the detached wrapper of one execution", Args: "<execution>", Hidden: true, Run: c.exec},
			{Name: "wake", Summary: "a note for a running supervisor to look again; called by Git hooks", Hidden: true, Flags: wakeFlags, Run: c.wake},
		}},
		{Name: "stop", Summary: "the same as factory stop: end running executions now, and the supervisor", Flags: stopFlags, Run: c.stop},
		{Name: "pause", Summary: "the same as factory pause", Run: c.pause},
		{Name: "resume", Summary: "the same as factory resume: check readiness again, then carry on", Flags: resumeFlags, Run: c.resume},
		{Name: "requests", Summary: "issues filed by monitoring accounts: take them in; starts no agent", Sub: []*cli.Command{
			{Name: "monitor", Summary: "take in the issues the project's monitoring accounts filed and labelled; reports, starts nothing",
				Flags: func(fs *flag.FlagSet) any { return fs.Bool("dry-run", false, "read and report only; write nothing") }, Run: c.monitor},
		}},
		{Name: "model-used", Summary: "record that a sub-agent ran on another model than the one named, because that one could not be used",
			Flags: modelUsedFlags, Run: c.modelUsed},
	}
}

type commands struct {
	n   Needs
	sys System
}

func (c *commands) open(call *cli.Call) (*Factory, error) { return Open(call, c.n, c.sys) }

// personOnly refuses a command a supervised execution must not run: turning the Factory on or carrying it on is a
// person's.
func personOnly(call *cli.Call) error {
	if call.Env(executor.ExecutionEnv) != "" {
		return refusal.New("person-only", "Turning the Factory on or carrying it on is a person's command; a supervised execution does not do it.").
			Then("The person at the controls runs it.")
	}
	return nil
}

func (c *commands) status(call *cli.Call) (any, error) {
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	return f.Status()
}

type enableFlagValues struct {
	EnableFlags
	autonomy, maxRisk string
	allowTool         cli.List
}

func enableFlags(fs *flag.FlagSet) any {
	v := &enableFlagValues{}
	v.Limits = map[string]*float64{}
	fs.StringVar(&v.autonomy, "autonomy", "", "supervised (default) runs work; observe only takes in and plans")
	limit := func(flagName, limitName, usage string) {
		fs.Func(flagName, usage, func(s string) error {
			n, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return fmt.Errorf("--%s takes a number", flagName)
			}
			v.Limits[limitName] = &n
			return nil
		})
	}
	limit("max-parallel", "max_parallel", "at most this many tickets at once here (default: the project's own ceiling)")
	limit("max-minutes", "max_execution_minutes", "stop one execution after this many minutes")
	limit("max-runs-per-day", "max_runs_per_day", "at most this many executions in 24 hours (default: no limit)")
	limit("budget-per-run", "max_budget_usd_per_run", "spending limit for one execution, in US dollars (default: no limit)")
	limit("budget-per-day", "max_budget_usd_per_day", "spending limit for 24 hours, in US dollars (default: no limit)")
	limit("max-attempts", "max_attempts", "executions that end without moving a ticket, before a person is asked")
	limit("poll-seconds", "poll_seconds", "how often a running supervisor looks again without being woken")
	fs.StringVar(&v.maxRisk, "max-risk", "", "Low, Medium or High: tickets above this risk tier wait for a person")
	fs.BoolVar(&v.NoMerge, "no-merge", false, "never merge unattended here: every ticket stops before the merge station for a person")
	fs.Var(&v.allowTool, "allow-tool", "one more tool an execution may use, such as 'Bash(make test)'")
	fs.BoolVar(&v.AutoSync, "auto-sync", false, "fetch from the shared repository on a timer")
	fs.BoolVar(&v.Hooks, "hooks", false, "add advisory wake-up notes to this repository's Git hooks")
	fs.BoolVar(&v.Persistent, "persistent", false, "install a per-user service that keeps the supervisor running across restarts (macOS)")
	fs.BoolVar(&v.MonitoringRequests, "monitoring-requests", false, "supervised only: also groom and build issues the project's monitoring accounts filed")
	return v
}

func (c *commands) start(call *cli.Call) (any, error) {
	if err := personOnly(call); err != nil {
		return nil, err
	}
	v := call.Flags.(*enableFlagValues)
	if v.autonomy != "" && v.autonomy != "observe" && v.autonomy != "supervised" {
		return nil, cli.Usagef("--autonomy is observe or supervised")
	}
	if v.maxRisk != "" && v.maxRisk != "Low" && v.maxRisk != "Medium" && v.maxRisk != "High" {
		return nil, cli.Usagef("--max-risk is Low, Medium or High")
	}
	v.Autonomy, v.MaxRisk, v.AllowTool = v.autonomy, v.maxRisk, v.allowTool
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	out, err := f.Start(v.EnableFlags)
	if err != nil {
		return nil, err
	}
	if !out.Enabled {
		return nil, refusal.New("not-ready", "The Factory was not turned on: "+out.Why).Then("Put that right, then run /mach factory start again.")
	}
	if out.HeldBy == "" {
		c.afterStart(call, out.FactoryStarted, &out.InWords, out)
	}
	return out, nil
}

// afterStart: a person starting the Factory starts the line: every ticket's rounds count from zero again, and one
// stopped for its rounds carries on; out-of-date apps are replaced. Only once the start really happened.
func (c *commands) afterStart(call *cli.Call, running bool, words *string, out any) {
	if c.n.AfterStart == nil {
		return
	}
	said, fields := c.n.AfterStart(call, running)
	if len(said) > 0 {
		*words = strings.TrimSpace(strings.Join(said, " ") + " " + *words)
	}
	rest := store.Rest{}
	for name, v := range fields {
		if data, err := json.Marshal(v); err == nil {
			rest[name] = data
		}
	}
	switch o := out.(type) {
	case *Enabled:
		o.Rest = rest
	case *Resumed:
		o.Rest = rest
	}
}

func (c *commands) pause(call *cli.Call) (any, error) {
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	return f.Pause()
}

type resumeFlagValues struct {
	retry    cli.List
	retryAll bool
}

func resumeFlags(fs *flag.FlagSet) any {
	v := &resumeFlagValues{}
	fs.Var(&v.retry, "retry", "a ticket waiting for a person that may be run again")
	fs.BoolVar(&v.retryAll, "retry-all", false, "every ticket waiting for a person may be run again")
	return v
}

func (c *commands) resume(call *cli.Call) (any, error) {
	if err := personOnly(call); err != nil {
		return nil, err
	}
	v := call.Flags.(*resumeFlagValues)
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	out, err := f.Resume(v.retry, v.retryAll)
	if err != nil {
		return nil, err
	}
	if out.Resumed {
		running := out.CarryOn.Supervisor == "started" || out.CarryOn.Supervisor == "woken"
		c.afterStart(call, running, &out.CarryOn.InWords, out)
	}
	return out, nil
}

func disableFlags(fs *flag.FlagSet) any {
	return fs.Bool("stop", false, "also stop executions that are running now")
}

func (c *commands) disable(call *cli.Call) (any, error) {
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	return f.Disable(*call.Flags.(*bool))
}

func stopFlags(fs *flag.FlagSet) any {
	return fs.String("execution", "", "only this execution; the supervisor goes on")
}

func (c *commands) stop(call *cli.Call) (any, error) {
	only := *call.Flags.(*string)
	if only != "" && !executor.ValidExecutionID(only) {
		return nil, cli.Usagef("'%s' is not an execution ID", only)
	}
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	return f.Stop(only)
}

func (c *commands) tick(call *cli.Call) (any, error) {
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	return f.Once()
}

type serveFlagValues struct {
	interval, sessionPid, maxTicks int
	lifetime, startedBy            string
}

func serveFlags(fs *flag.FlagSet) any {
	v := &serveFlagValues{}
	fs.IntVar(&v.interval, "interval", 0, "seconds between passes (default: the policy's poll_seconds)")
	fs.StringVar(&v.lifetime, "lifetime", "background", "session or background")
	fs.IntVar(&v.sessionPid, "session-pid", 0, "the Claude Code process a session supervisor belongs to")
	fs.StringVar(&v.startedBy, "started-by", "", "who started it")
	fs.IntVar(&v.maxTicks, "max-ticks", 0, "stop after this many passes")
	return v
}

func (c *commands) serve(call *cli.Call) (any, error) {
	if err := personOnly(call); err != nil {
		return nil, err
	}
	v := call.Flags.(*serveFlagValues)
	if v.lifetime != "session" && v.lifetime != "background" {
		return nil, cli.Usagef("--lifetime is session or background")
	}
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	return f.Serve(time.Duration(v.interval)*time.Second, v.maxTicks, v.lifetime, v.sessionPid, v.startedBy)
}

func (c *commands) exec(call *cli.Call) (any, error) {
	id := call.Arg(0)
	if !executor.ValidExecutionID(id) {
		return nil, cli.Usagef("'%s' is not an execution ID", id)
	}
	ran, err := executor.Wrap(call, c.sys.Exec, call.Project, id, call.Environ)
	if err != nil {
		return nil, err
	}
	if !ran {
		return nil, refusal.Newf("not-prepared", "Execution %s was not prepared, or was started once already; an execution never runs twice.", id).
			Then("The supervisor starts a new execution on its next pass.")
	}
	return nil, nil
}

func wakeFlags(fs *flag.FlagSet) any { return fs.String("event", "manual", "what happened") }

// wake is called by Git hooks: it must never fail or print.
func (c *commands) wake(call *cli.Call) (any, error) {
	f, err := c.open(call)
	if err == nil {
		f.Wake(*call.Flags.(*string))
	}
	return nil, nil
}

func (c *commands) monitor(call *cli.Call) (any, error) {
	f, err := c.open(call)
	if err != nil {
		return nil, err
	}
	if _, err := f.requireLine(); err != nil {
		return nil, err
	}
	if c.n.Tracker == nil {
		return nil, notJoined("the ticket station's tracker")
	}
	taken := f.newMonitor().TakeIn(*call.Flags.(*bool))
	if taken.Problem != nil {
		return nil, refusal.New("monitoring-not-read", *taken.Problem).Then("Set tickets.provider to github and list the monitoring accounts in tickets.github.monitor_accounts.")
	}
	return &taken, nil
}

type modelUsedValues struct{ asked, used, why, tier, ticket string }

func modelUsedFlags(fs *flag.FlagSet) any {
	v := &modelUsedValues{}
	fs.StringVar(&v.asked, "asked", "", "the model the step named")
	fs.StringVar(&v.used, "used", "", "the model the sub-agent ran on")
	fs.StringVar(&v.why, "why", "", "what the refusal said (only its reason is kept, never the words)")
	fs.StringVar(&v.tier, "tier", "", "the tier, when the step was for one: planning, contracts, build or utility")
	fs.StringVar(&v.ticket, "ticket", "", "the ticket the sub-agent worked on")
	return v
}

var modelNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]/@-]{0,99}$`)

// ModelUsed is what model-used recorded.
type ModelUsed struct {
	Recorded        models.Change `json:"recorded"`
	RememberedUntil *string       `json:"remembered_until"`
	Said            string        `json:"said"`
}

// Words says it.
func (m *ModelUsed) Words() string { return m.Said }

// modelUsed: a sub-agent could not start on the model its step named and ran on another. The refused model is
// remembered for a while, so later steps start on the one that works, and the change is recorded where status shows
// it. Only what happened is recorded.
func (c *commands) modelUsed(call *cli.Call) (any, error) {
	v := call.Flags.(*modelUsedValues)
	if v.asked == "" || v.used == "" || v.why == "" {
		return nil, cli.Usagef("give --asked, --used and --why")
	}
	for _, value := range []string{v.asked, v.used} {
		if !modelNameRE.MatchString(value) {
			return nil, refusal.Newf("not-a-model", "'%s' is not a model name.", cutTo(value, 40)).Then("Give the names exactly as the step and the sub-agent used them.")
		}
	}
	if v.asked == v.used {
		return nil, refusal.New("no-change", "--asked and --used are the same model, so there is no change to record.").Then("Record only a sub-agent that ran on another model.")
	}
	if v.tier != "" && v.tier != "planning" && v.tier != "contracts" && v.tier != "build" && v.tier != "utility" {
		return nil, cli.Usagef("--tier is planning, contracts, build or utility")
	}
	if v.ticket != "" && !executor.ValidTicketID(v.ticket) {
		return nil, refusal.Newf("bad-ticket", "'%s' is not a usable ticket ID.", v.ticket).Then("Give the ticket's ID as MACH shows it.")
	}
	code, why := models.Classify(v.why)
	if code == "" {
		code, why = "refused", "a sub-agent could not start on it"
	}
	where := "a conversation"
	if scope := call.Env(executor.ExecutionEnv); executor.ValidExecutionID(scope) {
		where = "execution " + scope
	}
	if v.ticket != "" {
		where += ", ticket " + v.ticket
	}
	state := models.Load(call.Project)
	now := call.Now()
	entry := state.Remember(v.asked, code, why, where, now)
	change := state.RecordChange(v.tier, v.asked, v.used, why, where, now)
	if err := models.Save(call.Project, state); err != nil {
		return nil, err
	}
	said := v.used + " ran instead of " + v.asked + ", because " + why + "."
	out := &ModelUsed{Recorded: change}
	if entry != nil {
		out.RememberedUntil = &entry.Until
		said += " Until " + entry.Until + " MACH starts that work on the next model that can be used here, without asking " + v.asked + " first."
	} else {
		said += " " + v.asked + " is not one of MACH's tiers' models, so later steps still ask for it first."
	}
	out.Said = said
	return out, nil
}
