package normalize

import (
	"encoding/json"
	"regexp"
	"strings"

	"mach/observer/internal/event"
	"mach/observer/internal/redact"
)

// Lifecycle normalises one generation of a cell's lifecycle.jsonl (contract 10.2), live or from
// the cell's archive: the ids depend only on the ticket, the file's generation and the physical
// line, so the live file and its archived copy give the same ids.
//
// It also reconstructs, from the cell's own files (Files), what the contract derives at each
// record (10.6): verify.targets_listed at a verify entry, review.finding from a verdict's vote
// file, artifact.recorded for the artifacts an authoritative record names.
type Lifecycle struct {
	Ticket   string
	Gen      string
	Root     string
	Identity *Identity
	Files    Files                        // the cell's files; nil when none can be read
	Holdouts func(ticket string) []string // holdout check ids for a ticket; nil for none

	key      string
	k        int
	lastSeq  int64
	lastAt   int64
	visits   map[string]*visit // open visit id -> entry
	rounds   map[int64]map[string]string
	started  map[int64]string // round -> review.round_started event id
	decided  map[int64]int64  // round -> review.decided records read (a later start of that round is its repeat)
	stage    string           // the stage the log implies (the last record that carried one)
	lastLine int64
	inVisit  string // the station whose visit the log's latest station.entered opened, until it exits
}

type visit struct {
	enteredMS int64
	eventID   string
	items     map[string]bool
}

// NewLifecycle makes the normaliser for one lifecycle file generation.
func NewLifecycle(ticket, gen, root string, identity *Identity) *Lifecycle {
	return &Lifecycle{Ticket: ticket, Gen: gen, Root: root, Identity: identity, key: event.CellKey(ticket, gen),
		visits: map[string]*visit{}, rounds: map[int64]map[string]string{}, started: map[int64]string{}, decided: map[int64]int64{}}
}

// Key is the partition key.
func (l *Lifecycle) Key() string { return l.key }

// InVisit is the station whose visit is open at the end of the log (the latest station.entered,
// not yet followed by its station.exited), or "". Inside its visit a station writes its own files
// before its exit record, so cell.json may be ahead of the log for as long as the visit lasts.
func (l *Lifecycle) InVisit() string { return l.inVisit }

// ImpliedStage is the stage the log implies, and the last line read.
func (l *Lifecycle) ImpliedStage() (string, int64) { return l.stage, l.lastLine }

var (
	visitRe        = regexp.MustCompile(`^(groom|plan|audit|build|verify|review|human-approval|merge|cleanup)#([1-9][0-9]{0,5})$`)
	gateRe         = regexp.MustCompile(`^[a-z][a-z-]*(?:\.[a-z][a-z_-]*)?$`) // revision 7: an underscore after the dot (merge.landed_overlap, M13)
	taskRe         = regexp.MustCompile(`^(?:(?:R\d+|J|C)-)?T\d+$`)           // revision 9: J-T01, the task the join adds when lanes fail together (M22); C-T01, the task set-commands adds when a changed command leaves the suite or linter failing
	laneRe         = regexp.MustCompile(`^L[1-9][0-9]{0,2}$`)                 // revision 9: a lane of a build (M22): L1, L2, ...
	ruleIDRe       = regexp.MustCompile(`\b(?:(?:FR|INV|AC)-\d{2,}|R\d{1,3})\b`)
	mockIDRe       = regexp.MustCompile(`^MOCK-[1-9][0-9]{0,2}$`)
	lifecycleKinds = map[string]bool{}
)

func init() {
	for _, k := range event.Kinds[21:36] {
		lifecycleKinds[k] = true
	}
}

// scriptOf names the station script that writes a station's records.
func scriptOf(station string) string {
	switch station {
	case "audit":
		return "audit.py"
	case "groom", "plan":
		return "cell.py"
	case "build":
		return "build.py"
	case "verify":
		return "verify.py"
	case "review", "human-approval":
		return "review.py"
	case "merge":
		return "merge.py"
	case "cleanup":
		return "cleanup.py"
	}
	return ""
}

func (l *Lifecycle) cellName() string { return event.CellName(l.Ticket, l.k) }

type lifecycleLine struct {
	V           any            `json:"v"`
	Seq         any            `json:"seq"`
	At          any            `json:"at"`
	TicketID    any            `json:"ticket_id"`
	Type        any            `json:"type"`
	Station     any            `json:"station"`
	Visit       any            `json:"visit"`
	Round       any            `json:"round"`
	Attempt     any            `json:"attempt"`
	ExecutionID any            `json:"execution_id"`
	Data        map[string]any `json:"data"`
}

// Line normalises one physical line.
func (l *Lifecycle) Line(line []byte, r Read) []*event.Event {
	l.lastLine = r.Line
	var in lifecycleLine
	err := json.Unmarshal(line, &in)
	if v, ok := redact.Int(in.V); err != nil || !ok || v != 1 {
		return []*event.Event{l.gap("line-"+itoa(r.Line), "unparsable-line", r.Line, r.Line, 1, r)}
	}
	// An implausible time (M6.6 F1) is no time: the line becomes an unparsable-line gap, never an
	// event placed and timed by the bad value.
	at, _, okAt, _ := parseTimeRead(in.At, r.At)
	if r.Line == 1 && l.Identity != nil {
		l.Identity.LearnIncarnation(l.Ticket, l.Gen, at)
	}
	if l.Identity != nil {
		l.k = l.Identity.Incarnation(l.Ticket, l.Gen)
	}
	var out []*event.Event
	if in.Seq != nil {
		if s, ok := redact.Int(in.Seq); ok && s >= 1 {
			if l.lastSeq > 0 && s > l.lastSeq+1 {
				out = append(out, l.gap("seq-"+itoa(l.lastSeq+1)+"-"+itoa(s-1), "missing-seq", l.lastSeq+1, s-1, s-l.lastSeq-1, r))
			}
			if s > l.lastSeq {
				l.lastSeq = s
			}
		}
	}
	ticket, okT := Ticket(in.TicketID)
	typ, _ := in.Type.(string)
	station, _ := in.Station.(string)
	vm := visitRe.FindStringSubmatch(strOf(in.Visit))
	if !okT || ticket != l.Ticket || vm == nil || vm[1] != station || !okAt {
		return append(out, l.gap("line-"+itoa(r.Line), "unparsable-line", r.Line, r.Line, 1, r))
	}
	if !lifecycleKinds[typ] {
		return append(out, l.gap("type-"+itoa(r.Line), "unknown-type", r.Line, r.Line, 1, r))
	}
	writer := "station"
	if station == "cleanup" {
		writer = "cleanup"
	}
	ev := newEvent(typ, event.StreamLifecycle, l.key, r.Line, writer, event.Authoritative)
	ev.ID = event.At(l.key, r.Line)
	ev.Origin.Script = scriptOf(station)
	ev.Origin.SourceVersion = LifecycleVersion
	msTime(ev, at, r)
	l.lastAt = at
	ids := &ev.IDs
	ids.TicketID = ticket
	ids.CellInstance = l.Gen
	ids.Station = station
	ids.VisitID = l.cellName() + "/" + vm[0]
	round := in.Round
	if round == nil {
		round = in.Attempt // a file written before the field was renamed (decision 2)
	}
	if n, ok := redact.Int(round); ok && n >= 1 {
		ids.Round = n
	}
	if x, ok := ExecutionID(in.ExecutionID); ok {
		ids.ExecutionID = x
	} else {
		ev.AddUnknown("ids.execution_id")
	}
	if l.Identity != nil {
		p := l.Identity.ProductOf(ticket)
		ids.SliceID, ids.EpicID, ids.Issue, ids.Revision, ids.ProjectID = p.SliceID, p.EpicID, p.Issue, p.Revision, l.Identity.ProjectID
	}
	cell := event.CellRef(ticket, l.k)
	visitRef := "visit:" + ids.VisitID
	ev.Ref(cell, "station:"+l.cellName()+"/"+station, visitRef)
	if ids.ExecutionID != "" {
		ev.Ref(event.RefExecution(ids.ExecutionID))
	}
	if ids.SliceID != "" {
		ev.Ref(event.RefSlice(ids.SliceID))
	}
	if typ == "station.entered" || typ == "station.exited" {
		if ids.ExecutionID != "" {
			ev.Parent = event.RefExecution(ids.ExecutionID)
		}
	} else {
		ev.Parent = visitRef
	}
	data := in.Data
	if data == nil {
		data = map[string]any{}
	}
	used := map[string]bool{}
	ev.Data = l.data(ev, typ, station, data, used, at)
	for k := range data {
		if !used[k] {
			ev.Withheld++
		}
	}
	if s, ok := ev.Data["stage"].(string); ok && (typ == "station.entered" || typ == "station.exited") {
		l.stage = s
	}
	switch {
	case typ == "station.entered":
		l.inVisit = station
	case typ == "station.exited" && station == l.inVisit:
		l.inVisit = ""
	}
	out = append(out, ev)
	out = append(out, l.reconstruct(ev, data, r)...)
	return out
}

// The outcomes the build station records when a person changes a ticket's rounds (rounds.py): a carry-on
// of a stopped ticket (by a person's decision, one more round; or by a person starting the Factory, a
// fresh set), and a reset of the count when a person starts the Factory on a ticket that is not stopped.
const (
	CarriedOnOutcome   = "carried-on-by-person"
	RoundsResetOutcome = "rounds-reset"
)

// carriedOn keeps what such a record says of the rounds, as data.carried_on: the outcome, who gave
// them, the round a person reads and its limit, the round's own number since the ticket began, and the
// rounds that no longer count (rounds_base). Absent on every other record.
func carriedOn(d, in map[string]any, used map[string]bool) {
	outcome, _ := in["outcome"].(string)
	if outcome != CarriedOnOutcome && outcome != RoundsResetOutcome {
		return
	}
	num := func(min int64, keys ...string) any {
		for _, k := range keys {
			if v, ok := in[k]; ok {
				used[k] = true
				if n, ok := redact.Int(v); ok && n >= min && n <= 999 {
					return n
				}
			}
		}
		return nil
	}
	out := map[string]any{"outcome": outcome, "round": num(0, "round"), "max": num(1, "max_rounds"), "number": num(1, "round_number"), "base": num(0, "rounds_base"), "by": nil, "stopped_at": nil}
	if v, ok := in["by"]; ok {
		used["by"] = true
		out["by"] = enum(v, "person-start", "person-decision")
	}
	if v, ok := in["stopped_at"]; ok {
		used["stopped_at"] = true
		out["stopped_at"] = enum(v, "verify", "review", "person", "merge")
	}
	d["carried_on"] = out
}

// laneOf is a lane's name as the build station writes it (L1, L2, ...), or null.
func laneOf(v any) any {
	if s, ok := v.(string); ok && laneRe.MatchString(s) {
		return s
	}
	return nil
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func (l *Lifecycle) gap(detail, reason string, from, to, count int64, r Read) *event.Event {
	g := gapEvent(event.ObserverID("gap", l.key+":"+detail), l.key, reason, from, to, count, nil, r)
	g.AnchorKey, g.AnchorSeq = l.key, from
	g.IDs.TicketID, g.IDs.CellInstance = l.Ticket, l.Gen
	g.Ref(event.CellRef(l.Ticket, l.k))
	return g
}

// counts keeps a record's other integer and boolean facts (contract 10.2, "counts").
var countKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func counts(data map[string]any, used map[string]bool) map[string]any {
	out := map[string]any{}
	for k, v := range data {
		if used[k] || !countKey.MatchString(k) || len(out) >= 32 {
			continue
		}
		switch x := v.(type) {
		case bool:
			out[k] = x
			used[k] = true
		case float64:
			if n, ok := redact.Int(x); ok {
				out[k] = n
				used[k] = true
			}
		}
	}
	return out
}

func stationAction(station string) any {
	switch station {
	case "audit", "groom", "plan", "build", "verify", "review", "merge", "cleanup":
		return station
	}
	return nil
}

func (l *Lifecycle) data(ev *event.Event, typ, station string, in map[string]any, used map[string]bool, at int64) map[string]any {
	get := func(k string) any { used[k] = true; return in[k] }
	d := map[string]any{}
	vid := ev.IDs.VisitID
	switch typ {
	case "station.entered":
		d["station"] = station
		d["stage"] = stage(get("stage"))
		if _, rev := in["revision"]; rev {
			get("revision")
			d["action"] = "revise"
		} else {
			d["action"] = stationAction(station)
		}
		d["resumed"] = boolOr(get("resumed"), false)
		uv := get("unclosed_visit")
		if s, ok := uv.(string); ok && visitRe.MatchString(s) {
			d["unclosed_visit"] = s
		} else {
			d["unclosed_visit"] = nil
		}
		d["head"] = commitOrNil(get("head"))
		get("round")
		carriedOn(d, in, used)
		d["counts"] = counts(in, used)
		l.visits[vid] = &visit{enteredMS: at, eventID: ev.ID, items: map[string]bool{}}
	case "station.exited":
		d["station"] = station
		out, ok := redact.Label(get("outcome"))
		require(ev, d, "outcome", nullStr(out, ok), "unknown")
		d["stage"] = stage(get("stage"))
		if v := l.visits[vid]; v != nil {
			d["duration_ms"] = at - v.enteredMS
			ev.Cause = &event.Cause{EventID: v.eventID, Basis: "identity"}
			delete(l.visits, vid)
		} else {
			d["duration_ms"] = nil
			ev.AddUnknown("data.duration_ms")
		}
		d["closed_by"] = enum(get("closed_by"), "cleanup")
		d["head"] = commitOrNil(get("head"))
		get("round")
		// The plan's exit records the facts the plan fixed (D11): app type and risk tier, as
		// strings; contracts and tasks stay counts.
		if _, ok := in["app_type"]; ok {
			d["app_type"] = nullStr(redact.Token(get("app_type")))
		}
		if _, ok := in["risk"]; ok {
			d["risk"] = enum(get("risk"), risks...)
		}
		// Revision 8 (M18): the groom station's exit says when the ticket is a small change, whether it
		// became a full slice and by which rule's code (never the person's words). Absent for every
		// other ticket, so its exit is exactly as before.
		if _, ok := in["kind"]; ok && station == "groom" {
			d["kind"] = enum(get("kind"), "small")
			d["widened"] = boolOrNil(get("widened"))
			d["widened_rule"] = enum(get("widened_rule"), SmallRules...)
		}
		carriedOn(d, in, used)
		d["counts"] = counts(in, used)
	case "gate.evaluated":
		gate, _ := get("gate").(string)
		if !gateRe.MatchString(gate) || len(gate) > 60 {
			d["gate"] = station
			ev.AddUnknown("data.gate")
		} else {
			d["gate"] = gate
		}
		verdict := map[string]string{"pass": "passed", "refuse": "refused", "override": "overridden"}[strOf(get("outcome"))]
		require(ev, d, "verdict", nullStr(verdict, verdict != ""), "refused")
		reason, okR := redact.Label(get("reason_code"))
		if !okR {
			reason, okR = redact.Token(in["reason_code"])
		}
		d["reason_code"] = nullStr(reason, okR)
		get("overridden_by_reason")
		var subject any
		subjectKey := ""
		for _, k := range []string{"task", "item", "seat"} {
			if s, ok := redact.ID(get(k)); ok && len(s) <= 60 && subject == nil {
				subject, subjectKey = s, k
			}
		}
		d["subject"] = subject
		d["status"] = nil
		if gate == "verify.verdict" {
			d["status"] = enum(reason, "PASS", "FAIL_WITH_EVIDENCE", "NEEDS_PERSON") // NEEDS_PERSON (0.29.0): a stop for a person, not a failure
		} else if gate == "verify.finish" && verdict == "refused" && reason == "incomplete-evidence" {
			d["status"] = "INCOMPLETE_EVIDENCE"
		}
		tier, okTier := redact.Label(get("audit_tier"))
		if len(tier) > 20 {
			okTier = false
		}
		d["audit_tier"] = nullStr(tier, okTier)
		// Revision 9 (M22): a build gate about one lane names it (build.join's lane-set-aside). Absent on
		// every other evaluation, so those are served exactly as before.
		if _, ok := in["lane"]; ok && station == "build" {
			d["lane"] = laneOf(get("lane"))
		}
		carriedOn(d, in, used)
		d["counts"] = counts(in, used)
		if s, ok := subject.(string); ok && strings.Contains(gate, "review") {
			// A seat: one of MACH's four by any key, as before, or a project's extra seat named as the seat.
			if seat := seatOf(s); seat != nil && (subjectKey == "seat" || fixedSeat(s)) {
				ev.IDs.Seat = s
			}
		}
		ref := "gate:" + l.cellName() + "/" + event.Enc(d["gate"].(string))
		if ev.IDs.Round > 0 {
			ref += "#" + itoa(ev.IDs.Round)
		}
		ev.Ref(ref)
	case "build.task_completed":
		task, _ := get("task").(string)
		if !taskRe.MatchString(task) {
			task = "T0"
			ev.AddUnknown("data.task_id")
		}
		d["task_id"] = task
		require(ev, d, "kind", enum(get("kind"), "test", "impl", "contract", "refactor", "docs"), "impl")
		require(ev, d, "step", enum(get("step"), "red", "green", "done"), "done")
		d["first_run"] = enum(get("first_run"), "pass", "fail", "not-run")
		d["suite"] = enum(get("suite"), "unknown", "red", "green")
		d["commit"] = commitOrNil(get("commit"))
		// Revision 9 (M22): a task built in a lane names its lane, and its commit is then the lane's own
		// commit, made at that moment (the join lands a copy under another id, which build.json records).
		// Absent for a task built in the cell, so its event is exactly as before.
		if _, ok := in["lane"]; ok {
			d["lane"] = laneOf(get("lane"))
		}
		if c, ok := d["commit"].(string); ok {
			ref := "artifact:" + l.cellName() + ":commit/" + c
			ev.Artifacts = append(ev.Artifacts, event.Artifact{Ref: ref, Commit: c})
			ev.Ref(ref)
		}
	case "verify.check_recorded":
		target, ok := redact.ID(get("item"))
		if !ok || len(target) > 40 {
			target = "unknown"
			ev.AddUnknown("data.target_id")
		}
		d["target_id"] = target
		kind := enum(get("kind"), "scenario", "matrix rule", "holdout", "design mock") // revision 7: a mock compared (M14 part C)
		if kind == nil {
			kind = targetKindOf(target)
			ev.Infer("data.target_kind", "label")
		}
		d["target_kind"] = kind
		require(ev, d, "result", enum(get("result"), "pass", "fail"), "fail")
		evidence := []any{}
		for _, item := range arr(get("evidence")) {
			e := obj(item)
			p, okP := redact.RelPath(e["path"])
			sum, okS := redact.Commit(e["sha256"])
			if !okP || !okS || len(evidence) >= 64 {
				continue
			}
			var size any
			if l.Files != nil {
				if _, n, ok := l.Files.Hash(p); ok {
					size = n
				}
			}
			evidence = append(evidence, map[string]any{"file": p, "sha256": sum, "bytes": size})
			ref := "artifact:" + l.cellName() + ":" + p + "@" + sum[:min(12, len(sum))]
			ev.Artifacts = append(ev.Artifacts, event.Artifact{Ref: ref, SHA256: sum})
			ev.Ref(ref)
		}
		d["evidence"] = evidence
		v := l.visits[ev.IDs.VisitID]
		d["rerecorded"] = v != nil && v.items[target]
		if v != nil {
			v.items[target] = true
		}
	case "review.round_started":
		require(ev, d, "risk", enum(get("risk"), risks...), "Medium")
		require(ev, d, "max_rounds", intOrNil(get("max_rounds")), int64(3))
		d["tuning"] = boolOr(get("tuning"), false)
		require(ev, d, "approvals_needed", intOrNil(get("approvals_needed")), int64(0))
		d["human_approval_required"] = boolOr(get("human_approval_required"), false)
		models := obj(get("models"))
		// Revision 12 (0.52.0): a project's extra seats sit on the panel by their own names; an
		// advisory one (its vote never changes the outcome) is listed in advisory_seats and marked
		// advisory on its panel entry. Both appear only when the record names advisory seats.
		advisory := map[string]bool{}
		advisorySeats := []any{}
		_, namesAdvisory := in["advisory_seats"]
		for _, s := range arr(get("advisory_seats")) {
			if seat, ok := seatOf(s).(string); ok && !advisory[seat] && len(advisorySeats) < 32 {
				advisory[seat] = true
				advisorySeats = append(advisorySeats, seat)
			}
		}
		panel := []any{}
		m := map[string]string{}
		for _, s := range arr(get("seats")) {
			seat, ok := seatOf(s).(string)
			if !ok || len(panel) >= 32 {
				continue
			}
			model, okM := redact.Name(models[seat])
			m[seat] = model
			entry := map[string]any{"seat": seat, "model": nullStr(model, okM)}
			if advisory[seat] {
				entry["advisory"] = true
			}
			panel = append(panel, entry)
		}
		d["panel"] = panel
		if namesAdvisory {
			d["advisory_seats"] = advisorySeats
		}
		d["delta"] = boolOr(get("delta"), false)
		get("round")
		r := ev.IDs.Round
		_, again := l.started[r]
		d["restarted"] = again
		// Revision 7 (M13 merge check): a start of a judging round that was already decided is its
		// repeat (review/round-N.k, opened after the merge station voided the approval); it uses no
		// judging round. Counted from the decisions this log recorded before it.
		d["repeat"] = l.decided[r]
		if l.decided[r] > 0 {
			ev.Infer("data.repeat", "decided-before")
		}
		l.rounds[r] = m
		l.started[r] = ev.ID
		gate := "gate:" + l.cellName() + "/review#" + itoa(r)
		ev.Ref(gate)
		for _, p := range panel {
			ev.Ref("seat:" + l.cellName() + "/review#" + itoa(r) + "/" + p.(map[string]any)["seat"].(string))
		}
	case "review.verdict_submitted":
		seat := seatOf(get("seat"))
		require(ev, d, "seat", seat, "general")
		if s, ok := seat.(string); ok {
			ev.IDs.Seat = s
			ev.Ref("seat:" + l.cellName() + "/review#" + itoa(ev.IDs.Round) + "/" + s)
		} else {
			ev.IDs.Seat = "general"
		}
		require(ev, d, "vote", vote(get("vote")), "REJECT")
		require(ev, d, "blockers", intOrNil(get("blockers")), int64(0))
		require(ev, d, "notes", intOrNil(get("notes")), int64(0))
		rules := []any{}
		for _, rule := range arr(get("rules")) {
			if s, ok := rule.(string); ok && ruleIDRe.MatchString(s) && len(s) <= 12 && len(rules) < 50 {
				rules = append(rules, s)
			}
		}
		d["rules"] = rules
		get("round")
		var model any
		if s, ok := seat.(string); ok {
			if m := l.rounds[ev.IDs.Round][s]; m != "" {
				model = m
			}
		}
		d["model"] = model
		// Revision 12 (0.52.0): an advisory seat's verdict (never counted toward the outcome), and a
		// seat that handed in free text only (its vote is NONE). Each appears only when true.
		if b, ok := get("advisory").(bool); ok && b {
			d["advisory"] = true
		}
		if b, ok := get("text").(bool); ok && b {
			d["text"] = true
		}
	case "review.decided":
		// Revision 13 (0.54.0): NOTES_TO_FIX, a round the panel approved whose notes go back to the builder once. Not a
		// rejection: it uses no judging round, and the review of the fix is a repeat of the same round.
		require(ev, d, "outcome", enum(get("decision"), "APPROVED", "AWAITING_HUMAN", "REJECTED", "ESCALATE", "NOTES_TO_FIX"), "REJECTED")
		require(ev, d, "approvals", intOrNil(get("approvals")), int64(0))
		require(ev, d, "approvals_needed", intOrNil(get("needed")), int64(0))
		votes := map[string]any{}
		for k, v := range obj(get("votes")) {
			if seat := seatOf(k); seat != nil && len(votes) < 32 {
				if vv := vote(v); vv != nil {
					votes[k] = vv
				}
			}
		}
		d["votes"] = votes
		// Revision 12 (0.52.0): votes holds the counting seats only; the advisory seats' votes and
		// their findings' count come apart, and are never counted as approvals. Only when recorded.
		if _, ok := in["advisory_votes"]; ok {
			advisoryVotes := map[string]any{}
			for k, v := range obj(get("advisory_votes")) {
				if seat := seatOf(k); seat != nil && len(advisoryVotes) < 32 {
					if vv := vote(v); vv != nil {
						advisoryVotes[k] = vv
					}
				}
			}
			d["advisory_votes"] = advisoryVotes
		}
		if _, ok := in["advisory_findings"]; ok {
			d["advisory_findings"] = intOrNil(get("advisory_findings"))
		}
		require(ev, d, "blockers", intOrNil(get("blockers")), int64(0))
		d["security_veto"] = boolOr(get("security_veto"), false)
		d["human_approval_required"] = boolOr(get("human_approval_required"), false)
		get("round")
		if id, ok := l.started[ev.IDs.Round]; ok {
			ev.Cause = &event.Cause{EventID: id, Basis: "identity"}
		}
		l.decided[ev.IDs.Round]++
		ev.Ref("gate:" + l.cellName() + "/review#" + itoa(ev.IDs.Round))
	case "human.approval_recorded":
		d["by_role"] = "person"
		d["note_given"] = boolOr(get("note_given"), false)
		get("round")
		// The person's answer, an enumerated code (M9): APPROVED or SENT_BACK, any case; a
		// synthetic history's "approve" is APPROVED. Anything else is not kept (null), and reads
		// as an approval.
		d["decision"] = humanDecision(get("decision"))
		ev.Ref(event.RefActor("person"))
	case "review.exception_recorded":
		// A person's exception to a security blocker (M12): which findings, by seat and place, and what the round
		// became. Who decided and why stay in the cell's decision.json; the lifecycle line never carries them.
		findings := []any{}
		for _, item := range arr(get("findings")) {
			f := obj(item)
			seat, okS := seatOf(f["seat"]).(string)
			index, okI := redact.Int(f["index"])
			if !okS || !okI || index < 1 || len(findings) >= 16 {
				continue
			}
			findings = append(findings, map[string]any{"seat": seat, "index": index, "impact": enum(f["impact"], "critical", "high", "medium", "low")})
		}
		d["findings"] = findings
		d["expires_given"] = boolOr(get("expires_given"), false)
		d["renewal"] = boolOr(get("renewal"), false)
		d["outcome"] = enum(get("outcome"), "APPROVED", "AWAITING_HUMAN", "REJECTED", "ESCALATE")
		get("round")
		ev.Ref(event.RefActor("person"))
	case "review.scan_recorded":
		// What the security scan flagged in one review round and how it was answered (M12): booleans and counts only.
		// File names, package names, previews and the reviewers' reasons stay in the cell's decision.json.
		d["enabled"] = boolOr(get("enabled"), false)
		d["flagged"] = boolOr(get("flagged"), false)
		d["panel_raised"] = boolOr(get("panel_raised"), false)
		for _, k := range []string{"secret_candidates", "real", "not_a_secret", "overridden_by_builder", "dependencies", "dependencies_added",
			"acceptable", "concerns", "lockfile_only"} {
			if n, ok := redact.Int(get(k)); ok && n >= 0 {
				d[k] = n
			} else {
				d[k] = nil
			}
		}
		get("round")
	case "merge.completed":
		require(ev, d, "method", enum(get("method"), "local", "pr"), "local")
		for _, k := range []string{"merge_commit", "approved_commit", "landed_commit"} {
			d[k] = commitOrNil(get(k))
		}
		d["revalidated"] = boolOr(get("revalidated"), false)
		d["pull_request"] = intOrNil(get("pull_request"))
		// Revision 7 (M13): the change record merge.py wrote before landing, from the cell's own
		// cell.json (the lifecycle line does not carry it): its path, shown as text, and SHA-256.
		d["change_record"] = nil
		if l.Files != nil {
			if data, ok := l.Files.Read("cell.json", 1<<20); ok {
				var cell map[string]any
				if json.Unmarshal(data, &cell) == nil {
					if rec := ChangeRecord(cell["change_record"]); rec != nil {
						d["change_record"] = rec
						ev.Infer("data.change_record", "cell-file")
					}
				}
			}
		}
		if c, ok := d["merge_commit"].(string); ok {
			ref := "artifact:" + l.cellName() + ":commit/" + c
			ev.Artifacts = append(ev.Artifacts, event.Artifact{Ref: ref, Commit: c})
			ev.Ref(ref)
		}
	case "cleanup.completed":
		require(ev, d, "outcome", enum(get("outcome"), "merged", "abandoned"), "merged")
		archive, ok := redact.RelPath(get("archive"))
		if len(archive) > 200 {
			ok = false
		}
		d["archive"] = nullStr(archive, ok)
		d["bundle"] = boolOr(get("bundle"), false)
		d["uncommitted_saved"] = boolOr(get("uncommitted_saved"), false)
	case "ticket.parked":
		// 0.37.0: a person set the ticket aside ("not now"). Who and their words stay in cell.json's
		// "parked" record (served by name only on the ticket's own reply); the line keeps codes.
		get("by")
		why, _ := get("why").(string)
		d["by_role"] = "person"
		d["via"] = enum(get("via"), "terminal", "floor")
		d["stage"] = stage(get("stage"))
		d["reason_given"] = strings.TrimSpace(why) != ""
		ev.Ref(event.RefActor("person"))
	case "ticket.unparked":
		get("by")
		d["by_role"] = "person"
		d["via"] = enum(get("via"), "terminal", "floor")
		d["how"] = enum(get("how"), "named", "decide", "command")
		ev.Ref(event.RefActor("person"))
	}
	return d
}

func vote(v any) any {
	s, _ := v.(string)
	return enum(strings.ToUpper(s), "APPROVE", "REJECT", "NONE") // NONE (0.52.0): a seat that handed in free text only
}

func targetKindOf(id string) string {
	switch {
	case strings.HasPrefix(id, "H-"):
		return "holdout"
	case mockIDRe.MatchString(id):
		return "design mock"
	case regexp.MustCompile(`^R\d+$`).MatchString(id):
		return "matrix rule"
	}
	return "scenario"
}
