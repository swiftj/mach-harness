package verify

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/work"
)

const (
	reasonLimit = 4000
	whyLimit    = 2000
	triedLeast  = 2 // one failed capture is not enough to call an app undrivable
	triedLimit  = 600
)

var settingNameRE = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// ---- the app cannot be driven here ----

type cannotFlags struct {
	why   *string
	tried *cli.List
}

func (s *station) cannotDrive() verb {
	return verb{name: "cannot-drive", args: "<ticket>", summary: "the app cannot be driven here for a reason outside the build: open driven checks are unproven, not failed",
		flags: func(fs *flag.FlagSet) any {
			return &cannotFlags{why: fs.String("why", "", "what in this environment stops the app being driven"),
				tried: list(fs, "tried", "one thing you did to find out, and what it answered; give it at least twice")}
		},
		run: func(v *vt, f any) (any, error) { return v.cannotDrive(f.(*cannotFlags)) }}
}

// settingsSeen is which setting names these texts mention are set where MACH starts the app, and which are not: names
// only, never a value. The app gets the session's environment, then MACH's additions, then the recipe's env.
func (v *vt) settingsSeen(texts ...string) Seen {
	var names []string
	for _, t := range texts {
		names = append(names, settingNameRE.FindAllString(t, -1)...)
	}
	return v.namesSeen(names)
}

// namesSeen is which of these setting names are set where MACH starts the app, and which are not: names only.
func (v *vt) namesSeen(list []string) Seen {
	names := map[string]bool{}
	for _, n := range list {
		names[n] = true
	}
	env, _ := v.env.For(v.work, nil)
	set := map[string]string{}
	for _, kv := range env {
		k, val, _ := strings.Cut(kv, "=")
		set[k] = val
	}
	if r, _ := v.recipe(); r != nil {
		for k, val := range r.Env {
			set[k] = val
		}
	}
	seen := Seen{Set: []string{}, NotSet: []string{}}
	for _, n := range sortedKeys(names) {
		if set[n] != "" {
			seen.Set = append(seen.Set, n)
		} else {
			seen.NotSet = append(seen.NotSet, n)
		}
	}
	return seen
}

func seenWords(s Seen) string {
	var w []string
	if len(s.Set) > 0 {
		w = append(w, "Set where MACH starts the app: "+strings.Join(s.Set, ", ")+".")
	}
	if len(s.NotSet) > 0 {
		w = append(w, "Not set there: "+strings.Join(s.NotSet, ", ")+".")
	}
	if len(s.Set) == 0 && len(s.NotSet) == 0 {
		w = append(w, "The verifier's words name no setting MACH could look for.")
	}
	if s.AppLog != nil {
		w = append(w, "The app's own output is in evidence/"+*s.AppLog+".")
	} else {
		w = append(w, "MACH has no output from the app.")
	}
	return strings.Join(w, " ")
}

// cannotDriveWords is the verifier's explanation, marked as the verifier's, with what it tried and what MACH saw.
func cannotDriveWords(r *CannotDrive) string {
	s := "The verifier's explanation, which MACH did not check: " + r.Why
	if len(r.Tried) > 0 {
		var parts []string
		for i, t := range r.Tried {
			parts = append(parts, fmt.Sprintf("(%d) %s", i+1, t))
		}
		s += " It tried: " + strings.Join(parts, " ")
	}
	s += " What MACH saw: " + seenWords(r.Seen)
	if r.SignIn != "" {
		s += "\n" + r.SignIn
	}
	return s
}

func (v *vt) cannotDrive(f *cannotFlags) (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	why := oneLine(*f.why)
	if len([]rune(why)) < 10 || len([]rune(why)) > whyLimit {
		return nil, refused("no-reason", "--why must say, in a sentence of at most %d characters, what in this environment stops the app being "+
			"driven (for example: no sign-in is set up, so every address answers 503). Nothing was recorded.", whyLimit)
	}
	var tried []string
	for _, t := range *f.tried {
		if t = oneLine(t); len([]rune(t)) >= 10 {
			tried = append(tried, cut(t, triedLimit))
		}
	}
	if len(tried) < triedLeast {
		return nil, refused("not-tried", "One failed capture does not show that the app cannot be driven. Give --tried at least %d times, each "+
			"saying one thing you did and what it answered: for example what the app's own log (evidence/%s) says, and what the sign-in's first "+
			"address answered when asked directly. Settings reach the app from the session MACH runs in, including names a recipe may not hold, "+
			"so do not say a setting is kept from the app unless you looked. Nothing was recorded.", triedLeast, appLog)
	}
	var driven, open []string
	for _, t := range v.targets() {
		if t.Proof == "drive" {
			driven = append(driven, t.ID)
			if _, ok := v.res.Records[t.ID]; !ok {
				open = append(open, t.ID)
			}
		}
	}
	if len(driven) == 0 {
		return nil, refused("nothing-driven", "No check of this verification is driven, so there is nothing to mark. Nothing was recorded.")
	}
	if len(open) == 0 {
		return nil, refused("nothing-open", "Every driven check already has a result (%s), so nothing was recorded. A check that was recorded as failed "+
			"stays failed; run finish.", strings.Join(driven, ", "))
	}
	at := v.now()
	if v.res.Unproven == nil {
		v.res.Unproven = map[string]Unproven{}
	}
	for _, id := range open {
		tries := v.res.Tries[id]
		failed := 0
		for _, t := range tries {
			if t.ExitCode != 0 {
				failed++
			}
		}
		var last *string
		if isFile(filepath.Join(v.checkDir(id), runLog)) {
			l := checksDir + "/" + id + "/" + runLog
			last = &l
		}
		v.res.Unproven[id] = Unproven{Tries: len(tries), FailedTries: failed, At: at, LastOutput: last,
			Reason: "the app could not be driven here: " + why, Environment: true}
	}
	_, points := v.entryPoints()
	seen := v.settingsSeen(append([]string{why, points}, tried...)...)
	if isFile(v.ev(appLog)) {
		l := appLog
		seen.AppLog = &l
	}
	v.res.CannotDrive = &CannotDrive{Why: why, At: at, Checks: open, Tried: tried, Seen: seen, SignIn: v.signInNote(why, tried, open)}
	if err := v.save(); err != nil {
		return nil, err
	}
	code := "cannot-drive"
	v.t.Log().Gate("verify", "verify.cannot_drive", "refuse", &code, false, map[string]any{"checks": len(open)})
	var failed []string
	for _, id := range sortedKeys(v.res.Records) {
		if v.res.Records[id].Result == "fail" {
			failed = append(failed, id)
		}
	}
	var namedAndSet []string
	for _, n := range seen.Set {
		if strings.Contains(why, n) {
			namedAndSet = append(namedAndSet, n)
		}
	}
	out := fields{"status": "RECORDED", "ticket_id": v.t.ID, "unproven": open, "why": why, "tried": tried, "mach_saw": seenWords(seen)}
	if v.res.CannotDrive.SignIn != "" {
		out["sign_in"] = v.res.CannotDrive.SignIn
	}
	if len(namedAndSet) > 0 {
		out["check_your_words"] = strings.Join(namedAndSet, ", ") + " is set where MACH starts the app. If your sentence says the app does not get it, " +
			"that is wrong: find what really stopped the app and run cannot-drive again with it. The later sentence replaces this one."
	}
	next := "Run finish. The ticket stops for a person, who puts the environment right and has the same build verified again; no round is used."
	if len(failed) > 0 {
		out["still_failed"] = failed
		next = "Run finish. The checks recorded as failed still send the ticket back to the builder."
	}
	out["next"] = next
	return answer(out), nil
}

// ---- a person sets the verdict aside ----

type personFlags struct {
	by, via, reason *string
	check           *cli.List
}

func personFlagSet(fs *flag.FlagSet, withChecks bool) *personFlags {
	f := &personFlags{by: fs.String("by", "", "the person who decides"), via: fs.String("via", "", "where the person decided: terminal or floor")}
	if withChecks {
		f.reason = fs.String("reason", "", "their reason, in their own words")
		f.check = list(fs, "check", "a check that could not be proven, such as AC-03 (repeatable)")
	}
	return f
}

func via(s string) (string, error) {
	switch s {
	case "":
		return "terminal", nil
	case "terminal", "floor":
		return s, nil
	}
	return "", refused("refused", "--via is terminal or floor.")
}

func (s *station) again() verb {
	return verb{name: "again", args: "<ticket>", summary: "a person's decision: set the last verdict aside and verify the same build again",
		flags: func(fs *flag.FlagSet) any { return personFlagSet(fs, false) },
		run: func(v *vt, f any) (any, error) {
			p := f.(*personFlags)
			return v.again(*p.by, *p.via)
		}}
}

// Again is a person's decision: the last verdict is set aside and the same build is verified again, with no round
// used (the Factory's decide do verify-again calls it).
func Again(c *cli.Call, n Needs, ticket, by, where string) (any, error) {
	v, err := open(c, &n, ticket)
	if err != nil {
		return nil, err
	}
	return v.again(by, where)
}

func (v *vt) again(by, where string) (any, error) {
	if work.EnvOf(v.c).Supervised() {
		return nil, refused("not-a-person", "Verifying a build again is a person's decision, and this runs inside a supervised Factory execution. "+
			"Nothing was recorded; a person decides it with /mach decide.")
	}
	name := oneLine(by)
	if len([]rune(name)) < 2 {
		return nil, refused("by-missing", "--by must name the person who decides. Nothing was recorded.")
	}
	place, err := via(where)
	if err != nil {
		return nil, err
	}
	summary, _, _ := ReadSummary(v.t)
	stage, status := v.cell.Stage, summary.Status
	waiting := (stage == work.Blocked && status == NeedsPerson) || (stage == work.Built && status == FailWithEvidence)
	if !waiting || summary.SetAside != nil {
		return nil, refused("no-verdict", "%s has no verdict to set aside: its last verification neither failed nor stopped for a check that could "+
			"not be proven. Nothing was recorded; /mach decide %s shows what it waits for. A verification that is under way and cannot be finished "+
			"is begun again with 'mach verify start %s': it keeps the evidence so far beside the new and uses no round.", v.t.ID, v.t.ID, v.t.ID)
	}
	if summary.Head != v.head() {
		return nil, refused("code-changed", "The ticket's code changed after it was verified, so the build is verified again as its next step anyway. Nothing was recorded.")
	}
	summary.SetAside = &SetAsideBy{By: name, At: v.now(), Via: place, Was: status}
	if err := store.Write(v.ev(SummaryFile), summary); err != nil {
		return nil, err
	}
	if err := v.setCell(work.Built, SetAside); err != nil {
		return nil, err
	}
	code := "verify-again"
	v.t.Log().Gate("verify", "verify.again", "pass", &code, false, map[string]any{"was": status})
	return answer(fields{"status": "SET_ASIDE", "ticket_id": v.t.ID, "by": name, "was": status,
		"next": v.t.ID + " is built and its next step is verification, from the start, on the same build. The earlier evidence is kept beside the new. No round was used."}), nil
}

// ---- checks owed after release ----

func (s *station) afterRelease() verb {
	return verb{name: "after-release", args: "<ticket>", summary: "a person's decision: checks that could not be proven here are proven after release",
		flags: func(fs *flag.FlagSet) any { return personFlagSet(fs, true) },
		run: func(v *vt, f any) (any, error) {
			p := f.(*personFlags)
			return v.afterRelease(*p.check, *p.by, *p.reason, *p.via)
		}}
}

// AfterRelease is a person's decision: the named checks, which could not be proven here, are proven after release
// (the Factory's decide do after-release calls it).
func AfterRelease(c *cli.Call, n Needs, ticket string, checks []string, by, reason, where string) (any, error) {
	v, err := open(c, &n, ticket)
	if err != nil {
		return nil, err
	}
	return v.afterRelease(checks, by, reason, where)
}

func (v *vt) afterRelease(checks []string, by, reason, where string) (any, error) {
	if work.EnvOf(v.c).Supervised() {
		return nil, refused("not-a-person", "Marking a check proven after release is a person's decision, and this runs inside a supervised Factory execution. "+
			"Nothing was recorded; a person decides it with /mach decide.")
	}
	summary, _, _ := ReadSummary(v.t)
	if summary.Status != NeedsPerson {
		return nil, refused("not-unproven", "%s is not stopped for checks that could not be proven, so nothing was recorded. /mach decide %s shows what it waits for.", v.t.ID, v.t.ID)
	}
	if summary.Head != v.head() {
		return nil, refused("code-changed", "The ticket's code changed after it was verified, so nothing was recorded. Verify it again; a check that still "+
			"cannot be proven stops it for a person again.")
	}
	name := oneLine(by)
	reason = strings.TrimSpace(reason)
	if len([]rune(name)) < 2 {
		return nil, refused("by-missing", "--by must name the person who decides. Nothing was recorded.")
	}
	if reason == "" || strings.ContainsRune(reason, 0) || len([]rune(reason)) > reasonLimit {
		return nil, refused("no-reason", "--reason must give the person's reason, in their own words, as plain text of at most %d characters. Nothing was recorded.", reasonLimit)
	}
	place, err := via(where)
	if err != nil {
		return nil, err
	}
	unproven := map[string]Unproven{}
	for id, u := range summary.UnprovenChecks {
		if c, ok := summary.Checks[id]; !ok || c.Result != "fail" {
			unproven[id] = u
		}
	}
	var named, failed, stray []string
	for _, id := range checks {
		if !contains(named, id) {
			named = append(named, id)
		}
	}
	for _, id := range named {
		if c, ok := summary.Checks[id]; ok && c.Result == "fail" {
			failed = append(failed, id)
		}
		if _, ok := unproven[id]; !ok {
			stray = append(stray, id)
		}
	}
	if len(failed) > 0 {
		return nil, refused("check-failed", "%s failed, and a failed check is never let through. Nothing was recorded; carry the ticket on with a fix instead.",
			strings.Join(failed, ", "))
	}
	if len(named) == 0 || len(stray) > 0 {
		msg := ""
		if len(stray) > 0 {
			verbWord := "are"
			if len(stray) == 1 {
				verbWord = "is"
			}
			msg = fmt.Sprintf("%s %s not among the checks that could not be proven. ", strings.Join(stray, ", "), verbWord)
		}
		options := strings.Join(sortedKeys(unproven), ", ")
		if options == "" {
			options = "none"
		}
		return nil, refused("unknown-item", "%sName one or more of %s with --check. Nothing was recorded.", msg, options)
	}
	head := v.head()
	at := v.now()
	var deferred map[string]Deferred
	var left []string
	cell, err := v.t.Update(func(c *work.Cell) error {
		decided := map[string]AfterReleaseMark{}
		maps.Copy(decided, c.ProvenAfterRelease)
		for _, id := range named {
			decided[id] = AfterReleaseMark{By: name, Reason: reason, Via: place, At: at, Head: head}
		}
		c.ProvenAfterRelease = decided
		v.cell = c
		deferred = v.deferredChecks(unproven)
		for _, id := range sortedKeys(unproven) {
			if _, ok := deferred[id]; !ok {
				left = append(left, id)
			}
		}
		mine := func(line string, ids []string) bool {
			for _, id := range ids {
				if strings.HasPrefix(line, id+" (") {
					return true
				}
			}
			return false
		}
		unprovenIDs := sortedKeys(unproven)
		var others, keep []string
		for _, line := range summary.Failures {
			if !mine(line, unprovenIDs) {
				others = append(others, line)
			} else if mine(line, left) {
				keep = append(keep, line)
			}
		}
		summary.Deferred, summary.OwedAfterRelease = deferred, sortedKeys(deferred)
		summary.Failures = append(append([]string{}, others...), keep...)
		if len(left) == 0 && len(others) == 0 {
			summary.Status = Pass
			c.Stage = work.Verified
			c.Verification = work.VerifiedAs(Pass)
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	v.cell = cell
	if err := store.Write(v.ev(SummaryFile), summary); err != nil {
		return nil, err
	}
	code := "proven-after-release"
	v.t.Log().Gate("verify", "verify.after_release", "pass", &code, false, map[string]any{"checks": len(named), "left": len(left)})
	if left == nil {
		left = []string{}
	}
	next := "Ready for the review station: each check owed after release is shown to every seat."
	if summary.Status != Pass {
		next = strings.Join(left, ", ") + " still could not be proven, so the ticket waits for a person: /mach decide " + v.t.ID + "."
	}
	return answer(fields{"ticket_id": v.t.ID, "status": summary.Status, "deferred": sortedKeys(deferred), "left": left, "owed_after_release": owedWords(deferred),
		"next": next}), nil
}

// ---- status and the screen check ----

func (s *station) status() verb {
	return verb{name: "status", args: "<ticket>", reads: true, summary: "show what is proven, failed and remaining",
		run: func(v *vt, _ any) (any, error) { return v.status() }}
}

func (v *vt) status() (any, error) {
	targets := v.targets()
	proven, failed, remaining := []string{}, []string{}, []string{}
	for _, t := range targets {
		r, ok := v.res.Records[t.ID]
		_, un := v.res.Unproven[t.ID]
		switch {
		case ok && r.Result == "pass":
			proven = append(proven, t.ID)
		case ok && r.Result == "fail":
			failed = append(failed, t.ID)
		}
		if !ok && !un {
			remaining = append(remaining, t.ID)
		}
	}
	var verification any
	if v.cell.Verification.Value != "" {
		verification = v.cell.Verification.Value
	}
	out := fields{"ticket_id": v.t.ID, "stage": string(v.cell.Stage), "verification": verification,
		"started": v.res.StartedAt != "" && v.res.Head == v.head(), "proven": proven, "failed": failed, "remaining": remaining, "proof": nil}
	if v.res.StartedAt != "" {
		out["proof"] = v.proof().Proof
	}
	if len(v.res.Unproven) > 0 {
		out["unproven"] = sortedKeys(v.res.Unproven)
	}
	if len(v.res.Tries) > 0 {
		ft := map[string]int{}
		for id, list := range v.res.Tries {
			for _, t := range list {
				if t.ExitCode != 0 {
					ft[id]++
				}
			}
			if _, ok := ft[id]; !ok {
				ft[id] = 0
			}
		}
		out["failed_tries"] = ft
	}
	if len(v.res.Mocks) > 0 {
		var left []string
		for _, k := range sortedKeys(v.res.Mocks) {
			if _, ok := v.res.MockRecords[k]; !ok {
				left = append(left, k)
			}
		}
		if left == nil {
			left = []string{}
		}
		out["mocks_remaining"] = left
	}
	if v.res.StartedAt != "" {
		if mode := v.evidenceMode(); mode != nil {
			out["evidence_mode"], out["evidence_mode_why"], out["required_evidence"] = mode.Mode, mode.Why, kindLines(v.required())
			if mode.Mode == "headless" {
				out["capture_instead"] = v.captureInstead()
			}
		}
	}
	say := []string{fmt.Sprintf("%s is %s. Proven: %d; failed: %d; remaining: %s.", v.t.ID, v.cell.Stage, len(proven), len(failed), listOrNone(remaining))}
	return answer(out, say...), nil
}

func listOrNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

func (s *station) browserCheck() verb {
	return verb{name: "browser-check", args: "<ticket>", summary: "check again whether a browser (or the screen) can be captured here, and record it",
		run: func(v *vt, _ any) (any, error) { return v.browserCheck() }}
}

func (v *vt) browserCheck() (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	check := v.screenCheck(v.c)
	if check == nil {
		why := "This app type is verified without a screen; nothing to check."
		if mode := v.evidenceMode(); mode != nil {
			why = mode.Why
		}
		return answer(fields{"status": "NOT_TRIED", "app_type": v.appType(), "why": why, "required_evidence": kindLines(v.required())}, why), nil
	}
	v.res.BrowserCheck = check
	if err := v.save(); err != nil {
		return nil, err
	}
	if !check.CanCapture && v.set.screen == "require" {
		return nil, refused("no-screen-capture", "%s", v.requireStop(check))
	}
	headless := v.headless()
	status, mode := "CAN_CAPTURE", "screen"
	if !check.CanCapture {
		status = "NO_SCREEN"
	}
	if headless {
		mode = "headless"
	}
	out := fields{"status": status, "browser_check": check, "browser_route": routeOf(check, v.work), "evidence_mode": mode, "required_evidence": kindLines(v.required()),
		"next": "Capture the screenshots and the recording, then record each check."}
	if headless {
		out["capture_instead"] = v.captureInstead()
		out["next"] = out["capture_instead"]
	}
	return answer(out), nil
}

var (
	_ = os.Stat
	_ = sort.Strings
)
