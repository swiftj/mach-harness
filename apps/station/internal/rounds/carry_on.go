package rounds

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// LapsedException is whether the approving decision holds a security exception whose expiry has passed (through its day, UTC).
func LapsedException(decision any) bool {
	d := pyjson.Dict(decision)
	if d == nil || (d.Get("outcome") != "APPROVED" && d.Get("outcome") != "AWAITING_HUMAN") {
		return false
	}
	today := Clock().UTC().Format("2006-01-02")
	latest := pyjson.NewMap()
	if items := pyjson.List(d.Get("exceptions")); items != nil {
		for _, item := range items {
			if m := pyjson.Dict(item); m != nil {
				latest.Set(fmt.Sprintf("%s/%s/%s", pyStr(m.Get("round")), pyStr(m.Get("seat")), pyStr(m.Get("index"))), m)
			}
		}
	}
	for _, key := range latest.Keys() {
		if expires, ok := latest.Get(key).(*pyjson.Map).Get("expires").(string); ok && expires < today {
			return true
		}
	}
	return false
}

// LastFailure is what stopped the ticket last, from the stations' own files: {"station", "round", "findings"} (findings a
// path string, or nil).
func LastFailure(cellroot string) *pyjson.Map {
	summary := loadOr(filepath.Join(cellroot, "evidence", "summary.json"))
	decision := loadOr(filepath.Join(cellroot, "review", "decision.json"))
	type found struct {
		number, order int64
		station, path string
		hasPath       bool
	}
	var all []found
	if s := pyjson.Dict(summary); s != nil && (s.Get("status") == "FAIL_WITH_EVIDENCE" || s.Get("status") == NotProven) {
		station := "verify-unproven"
		if s.Get("status") == "FAIL_WITH_EVIDENCE" {
			station = "verify"
		}
		all = append(all, found{wholeOr0(s.Get("review_loop")) + 1, 0, station, pyJoin(cellroot, "evidence/findings.md"), true})
	}
	if d := pyjson.Dict(decision); d != nil && (d.Get("outcome") == "REJECTED" || d.Get("outcome") == "ESCALATE" || LapsedException(d)) {
		station := "review"
		if d.Get("rejected_by") == "a person" {
			station = "person"
		} else if pyjson.Truthy(d.Get("rejected_by")) {
			station = "merge"
		}
		path, ok := d.Get("findings").(string)
		all = append(all, found{wholeOr0(d.Get("round")), 1, station, pyPath(path), ok && path != ""})
	}
	if len(all) == 0 {
		return pyjson.M("station", nil, "round", nil, "findings", nil)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].number != all[j].number {
			return all[i].number < all[j].number
		}
		return all[i].order < all[j].order
	})
	last := all[len(all)-1]
	var findings any
	if last.hasPath {
		if inside := Inside(cellroot, last.path); inside != "" {
			findings = inside
		}
	}
	return pyjson.M("station", last.station, "round", last.number, "findings", findings)
}

// Inside is path when it is a file inside the cell folder (both resolved), else "" (None). path "" is None.
func Inside(cellroot, path string) string {
	if path == "" {
		return ""
	}
	root, target := resolve(cellroot), resolve(path)
	prefix := root + "/"
	if root == "/" {
		prefix = "/"
	}
	if target != root && strings.HasPrefix(target, prefix) {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// PersonWord checks a person's carry-on and returns their name, whitespace folded. guidance "" is None.
func PersonWord(by, via, guidance string) (string, error) {
	if os.Getenv(ExecutionEnv) != "" {
		return "", &RoundsError{"Carrying a stopped ticket on is a person's word, and this runs inside a supervised Factory execution. " +
			"A person carries it on with run.py decide do, or from the Factory Floor.", "unattended"}
	}
	name := strings.Join(pySplit(by), " ")
	if utf8.RuneCountInString(name) < 2 {
		return "", &RoundsError{"--by must name the person who carries the ticket on.", "by-missing"}
	}
	if _, ok := Via[via]; !ok {
		return "", &RoundsError{fmt.Sprintf("--via is terminal or floor, not '%s'.", via), "bad-via"}
	}
	words := pyStrip(guidance)
	if strings.Contains(words, "\x00") || utf8.RuneCountInString(words) > GuidanceLimit {
		return "", &RoundsError{fmt.Sprintf("The guidance must be plain text of at most %d characters. Nothing was changed.", GuidanceLimit), "guidance-too-long"}
	}
	return name, nil
}

type grantArgs struct {
	name, via, words, why string
	loop                  int64
	stage                 any
	station               any // a string, or nil
	failedRound           any // an int64, or nil
	findings              string
	fresh                 bool
}

// grant is _grant: inside the lock, the one round granted (or the fresh set), the guidance file and the carry-on record.
func grant(cellroot string, config any, data *pyjson.Map, g grantArgs) (*pyjson.Map, error) {
	number := g.loop + 2
	if g.fresh {
		data.Set("rounds_base", g.loop+1)
		data.Set("extra_rounds", int64(0))
	}
	grantN := max(number-Last(config, data), 0)
	if g.station == "verify-unproven" && !g.fresh {
		grantN = max(grantN, 1)
	}
	data.Set("extra_rounds", Extra(data)+grantN)
	records := CarriedOn(data)
	count := int64(len(records) + 1)
	var guidanceName any
	if g.words != "" {
		path := filepath.Join(cellroot, fmt.Sprintf("person-guidance-%d.md", count))
		stationKey, _ := g.station.(string)
		after, ok := StoppedBy[stationKey]
		if !ok {
			after = "it stopped"
		}
		var quoted []string
		for _, line := range pySplitlines(g.words) {
			if line != "" {
				quoted = append(quoted, "> "+line)
			} else {
				quoted = append(quoted, ">")
			}
		}
		text := fmt.Sprintf("# A person's guidance for %s, round %d\n\n", filepath.Base(cellroot), number-Base(data)) +
			fmt.Sprintf("%s carried this ticket on after %s. Below are their words, as they gave them: what the builder should do differently in this round. %s\n\n",
				g.name, after, GuidanceFence) + strings.Join(quoted, "\n") + "\n"
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			return nil, err
		}
		guidanceName = filepath.Base(path)
	}
	failed := g.failedRound
	if !pyjson.Truthy(failed) {
		failed = g.loop + 1
	}
	var findings any
	if g.findings != "" {
		rel, ok := relativeTo(g.findings, cellroot)
		if !ok {
			return nil, fmt.Errorf("%s is not in the subpath of %s", pyRepr(pyPath(g.findings)), pyRepr(pyPath(cellroot)))
		}
		findings = rel
	}
	entry := pyjson.M("n", count, "by", g.name, "via", g.via, "recorded_by", Via[g.via], "why", g.why, "at", Now(), "stage_was", g.stage,
		"stopped_at", g.station, "failed_round_number", failed, "round", number-Base(data), "max_rounds", Limit(config, data),
		"round_number", number, "rounds_base", Base(data), "granted", grantN, "findings", findings, "guidance", guidanceName)
	list := make([]any, 0, len(records)+1)
	for _, r := range records {
		list = append(list, r)
	}
	data.Set("carried_on", append(list, entry))
	return entry, nil
}

// say is _say: the lifecycle record, and the answer.
func say(cellroot string, entry, dataAfter *pyjson.Map, via string) *pyjson.Map {
	record(cellroot, pyjson.M("outcome", "carried-on-by-person", "by", entry.Get("why"), "stage", "built", "round", entry.Get("round"),
		"max_rounds", entry.Get("max_rounds"), "round_number", entry.Get("round_number"), "rounds_base", entry.Get("rounds_base"),
		"extra_rounds", Extra(dataAfter), "stopped_at", entry.Get("stopped_at"), "guidance", entry.Get("guidance") != nil, "via", via))
	var findings, guidance any
	if f := entry.Get("findings"); pyjson.Truthy(f) {
		findings = pyJoin(cellroot, pyStr(f))
	}
	if g := entry.Get("guidance"); pyjson.Truthy(g) {
		guidance = pyJoin(cellroot, pyStr(g))
	}
	return pyjson.M("ticket_id", filepath.Base(cellroot), "status", "CARRIED_ON", "by", entry.Get("by"), "why", entry.Get("why"),
		"round", entry.Get("round"), "max_rounds", entry.Get("max_rounds"), "round_number", entry.Get("round_number"), "granted", entry.Get("granted"),
		"stopped_at", entry.Get("stopped_at"), "findings", findings, "guidance", guidance)
}

// MissingBuild is why a stopped ticket cannot be carried on with a fix, as a clause, or "" (None) when it can.
func MissingBuild(cellroot string) string {
	path := filepath.Join(cellroot, "build.json")
	where := "build.json in the ticket's folder"
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return fmt.Sprintf("its build record (%s) is missing", where)
	}
	state := pyjson.Dict(Load(path, nil))
	if state == nil {
		return fmt.Sprintf("its build record (%s) cannot be read", where)
	}
	if !pyjson.Truthy(state.Get("tasks")) {
		return fmt.Sprintf("its build record (%s) lists no build tasks", where)
	}
	return ""
}

// CannotCarryOn is the one sentence a person reads when a stopped ticket cannot be carried on with a fix, or "" when it can.
func CannotCarryOn(cellroot string) string {
	missing := MissingBuild(cellroot)
	if missing == "" {
		return ""
	}
	return fmt.Sprintf("MACH cannot carry this ticket on with a fix because %s, and a fix round continues that build; put that record back as the build left it, "+
		"then look at the ticket again and Carry on with a fix is offered.", missing)
}

// CarryOnOpts are carry_on's keyword arguments. An empty Via is "terminal", an empty Why "person-decision"; an empty Guidance
// or Start is None.
type CarryOnOpts struct {
	By, Via, Guidance, Why string
	Fresh                  bool
	Start                  string
}

func contains(list []string, v any) bool {
	for _, item := range list {
		if v == item {
			return true
		}
	}
	return false
}

// CarryOn is a person's carry-on of a stopped ticket; with Fresh (a person's start), its rounds also count from zero again.
// Returns what was recorded; a *RoundsError, with nothing changed, when it cannot be carried on. Any other error is one the
// Python raises as an exception of its own (a file that could not be written).
func CarryOn(cellroot string, config any, opts CarryOnOpts) (*pyjson.Map, error) {
	via, why := opts.Via, opts.Why
	if via == "" {
		via = "terminal"
	}
	if why == "" {
		why = "person-decision"
	}
	name, err := PersonWord(opts.By, via, opts.Guidance)
	if err != nil {
		return nil, err
	}
	ticket := filepath.Base(cellroot)
	cell := pyjson.Dict(Load(filepath.Join(cellroot, "cell.json"), nil))
	if cell == nil {
		return nil, &RoundsError{fmt.Sprintf("MACH has no work for %s on this machine.", ticket), "no-cell"}
	}
	stage := cell.Get("stage")
	decision := loadOr(filepath.Join(cellroot, "review", "decision.json"))
	expired := (stage == "approved" || stage == "awaiting-human") && LapsedException(decision)
	if stage != "blocked" && contains(KnownStages, stage) && !expired {
		return nil, &RoundsError{fmt.Sprintf("%s has not stopped for a person (its stage is '%s'), so there is nothing to carry on: "+
			"the line carries it on by itself. Nothing was changed.", ticket, pyStr(stage)), "not-stopped"}
	}
	if MissingBuild(cellroot) != "" {
		return nil, &RoundsError{CannotCarryOn(cellroot) + " Nothing was changed.", "not-started"}
	}
	state := pyjson.Dict(loadOr(filepath.Join(cellroot, "build.json")))
	failure := LastFailure(cellroot)
	loop := wholeOr0(state.Get("loop"))

	// held: the allowance, read afresh under the cell's rounds lock, written when the block ends without an error.
	handle, err := os.OpenFile(filepath.Join(cellroot, Lock), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return nil, err
	}
	defer handle.Close() // closing releases the lock
	if err := syscall.Flock(int(handle.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	found := Allowance(cellroot)
	data := pyjson.NewMap()
	for _, key := range Keys {
		if found.Has(key) {
			data.Set(key, found.Get(key))
		}
	}
	findings, _ := failure.Get("findings").(string)
	entry, err := grant(cellroot, config, data, grantArgs{name: name, via: via, words: pyStrip(opts.Guidance), why: why, loop: loop, stage: stage,
		station: failure.Get("station"), failedRound: failure.Get("round"), findings: findings, fresh: opts.Fresh})
	if err != nil {
		return nil, err
	}
	if opts.Start != "" {
		entry.Set("start", opts.Start)
	}
	// The stage, read afresh: it is set to 'built' only while it is still the one the ticket stopped at.
	freshCell := pyjson.Dict(Load(filepath.Join(cellroot, "cell.json"), nil))
	if freshCell == nil || !pyEqual(freshCell.Get("stage"), stage) {
		var now any
		if freshCell != nil {
			now = freshCell.Get("stage")
		}
		return nil, &RoundsError{fmt.Sprintf("%s moved on while it was being carried on (its stage is now '%s'). Nothing was changed.", ticket, pyStr(now)), "moved"}
	}
	freshCell.Update(pyjson.M("stage", "built", "updated_at", Now()))
	if err := WriteWhole(filepath.Join(cellroot, "cell.json"), freshCell); err != nil {
		return nil, err
	}
	after := data.Copy()
	if err := WriteWhole(filepath.Join(cellroot, File), data); err != nil {
		return nil, err
	}
	return say(cellroot, entry, after, via), nil
}
