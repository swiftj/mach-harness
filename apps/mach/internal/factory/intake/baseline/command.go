package baseline

import (
	"context"
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Needs is what `adr baseline` asks of the Factory's routing sheet.
type Needs struct {
	// WaitingForBaseline is the open tickets the routing sheet holds at the baseline stop (run.py
	// tickets_waiting_for_baseline: next_step's needs is "adr-baseline"). Nil: none are listed.
	WaitingForBaseline func(c *cli.Call) []string
	// RunScript is how the skill names this program in the words it is given ("run.py" in 0.38.1).
	RunScript string
}

// ToDraft is one required topic still to draft, with its evidence.
type ToDraft struct {
	Topic                  string   `json:"topic"`
	Description            string   `json:"description"`
	Evidence               []Item   `json:"evidence"`
	NoEvidence             bool     `json:"no_evidence"`
	FromProduct            bool     `json:"from_product"`
	FromDocuments          bool     `json:"from_documents"`
	AppliesTo              []string `json:"applies_to"`
	EvidenceRecordedAt     string   `json:"evidence_recorded_at"`
	EvidenceCommit         *string  `json:"evidence_commit"`
	ReusedFromRecord       bool     `json:"reused_from_record"`
	ReadAtAnEarlierCommit  bool     `json:"read_at_an_earlier_commit"`
	DocumentState          *string  `json:"document_state,omitzero"`
	OpenPointsFromDocument []string `json:"open_points_from_documents,omitzero"`
}

// Waiting is a topic whose ADR exists but does not bind yet.
type Waiting struct {
	Topic string           `json:"topic"`
	ADRs  []map[string]any `json:"adrs"`
	What  string           `json:"what"`
}

// Answer is the whole `adr baseline` answer.
type Answer struct {
	Done                 map[string]any   `json:"done,omitzero"`
	Status               string           `json:"status"`
	Commit               *string          `json:"commit"`
	Required             []string         `json:"required"`
	SettingProblems      []string         `json:"setting_problems"`
	ADRProblems          []string         `json:"adr_problems"`
	Covered              []map[string]any `json:"covered"`
	Waiting              []Waiting        `json:"waiting"`
	ToDraft              []*ToDraft       `json:"to_draft"`
	Record               string           `json:"record"`
	RecordTracked        bool             `json:"record_tracked"`
	RecordWritten        bool             `json:"record_written"`
	Needs                []Need           `json:"needs"`
	NeedsPublished       *NeedsAt         `json:"needs_published"` // null when none is read, as 0.38.1 wrote
	NeedsProblem         *string          `json:"needs_problem"`
	Designs              []Design         `json:"designs"`
	DesignsProblems      []DesignProblem  `json:"designs_problems"`
	DataNote             string           `json:"data_note"`
	Documents            *DocumentsReport `json:"documents"`
	OpenPointsLeft       []map[string]any `json:"open_points_left"`
	ReadyToAccept        []string         `json:"ready_to_accept"`
	DraftedFromDocuments []string         `json:"drafted_from_documents"`
	TicketsWaiting       []string         `json:"tickets_waiting"`
	Landing              adr.Landing      `json:"landing"`
	WriteWith            string           `json:"write_with"`
	SettleWith           string           `json:"settle_with"`
	DocumentsWith        string           `json:"documents_with"`
	Next                 string           `json:"next"`
	BaselineCovered      bool             `json:"baseline_covered"`
}

// NeedsAt is the published technical needs a baseline read: their file, revision and SHA-256.
type NeedsAt struct {
	File     string `json:"file"`
	Revision int    `json:"revision"`
	SHA256   string `json:"sha256"`
}

// Gather is the baseline itself: the required topics, what covers them, and evidence for each still to draft. It writes
// only the record.
func Gather(ctx context.Context, project string, cfg *config.Config, audit *Audit, now time.Time) (*Answer, error) {
	head := adr.Head(ctx, project)
	cov, err := adr.CoverageAt(ctx, project, cfg.ADR, "")
	if err != nil {
		return nil, err
	}
	listing, err := adr.FullListing(ctx, project, cfg.ADR)
	if err != nil {
		return nil, err
	}
	published := PublishedNeeds(ctx, project, head, rules.Redact)
	designs := PublishedDesigns(ctx, project, head, rules.Redact)
	record := LoadRecord(project)
	var r *repo
	var gathered map[string][]Item
	a := &Answer{Status: "BASELINE", Required: cov.Required, SettingProblems: cov.Problems, ADRProblems: cov.ADRProblems, Covered: []map[string]any{},
		Waiting: []Waiting{}, ToDraft: []*ToDraft{}, Record: RecordPath, Needs: ActiveNeeds(published), NeedsProblem: published.Problem,
		Designs: designs.Designs, DesignsProblems: designs.Problems, DataNote: dataNote}
	if head != "" {
		a.Commit = &head
	}
	for _, row := range cov.Topics {
		topic := row.Topic
		if len(row.CoveredBy) > 0 {
			a.Covered = append(a.Covered, map[string]any{"topic": topic, "covered_by": row.CoveredBy})
			continue
		}
		var existing []map[string]any
		for _, rec := range listing.ADRs {
			if slices.Contains(rec.AppliesTo, "topic:"+topic) {
				existing = append(existing, map[string]any{"id": rec.ID, "file": rec.File, "status": rec.Status, "committed": rec.Committed != nil && *rec.Committed,
					"problems": nonNil(rec.Problems), "open_points": nonNil(adr.OpenPoints(rec.Text))})
			}
		}
		if len(existing) > 0 {
			a.Waiting = append(a.Waiting, Waiting{Topic: topic, ADRs: existing,
				What: "An ADR for this topic exists but does not bind yet: an engineer corrects it, accepts it and commits it on the main branch."})
			continue
		}
		entry := record.Topics[topic]
		reused := true
		if entry == nil || entry.Evidence == nil || (len(entry.ADR) > 0 && string(entry.ADR) != "null") {
			if r == nil && head != "" {
				r = newRepo(ctx, project, head)
				var auditCopy *Audit = audit
				gathered = gather(r, auditCopy, rules.Redact)
			}
			evidence := nonNil(gathered[topic])
			entry = &TopicRecord{GatheredAt: store.Stamp(now), Evidence: evidence, Digest: evidenceDigest(evidence), ADR: []byte("null")}
			if head != "" {
				entry.Commit = &head
			}
			record.Topics[topic] = entry
			a.RecordWritten, reused = true, false
		}
		fromProduct := append(NeedItems(published, topic), DesignItems(designs, topic)...)
		a.ToDraft = append(a.ToDraft, &ToDraft{Topic: topic, Description: adr.DescribeTopic(topic), Evidence: append(slices.Clone(entry.Evidence), fromProduct...),
			NoEvidence: len(entry.Evidence) == 0 && len(fromProduct) == 0, FromProduct: len(fromProduct) > 0 && len(entry.Evidence) == 0,
			AppliesTo: []string{"topic:" + topic}, EvidenceRecordedAt: entry.GatheredAt, EvidenceCommit: entry.Commit, ReusedFromRecord: reused,
			ReadAtAnEarlierCommit: reused && deref(entry.Commit) != head})
	}
	if a.RecordWritten {
		if err := SaveRecord(project, record); err != nil {
			return nil, err
		}
	}
	if published.Present && published.Problem == nil {
		a.NeedsPublished = &NeedsAt{File: NeedsFile, Revision: deref(published.Revision), SHA256: deref(published.SHA256)}
	}
	if len(designs.Designs) > 0 {
		a.DataNote += " " + designNote
	}
	return a, nil
}

func checkApplies(items []string) ([]string, []string) {
	return adr.CheckApplies(adr.Field{List: items, IsList: true})
}

// PublishedIDs is the active needs (ID: revision) and the designs published without a problem.
func PublishedIDs(ctx context.Context, project, commit string) (map[string]int, map[string]bool) {
	p := PublishedNeeds(ctx, project, commit, nil)
	needs := map[string]int{}
	if p.Problem == nil {
		for _, n := range ActiveNeeds(p) {
			needs[n.NeedID] = n.Revision
		}
	}
	designs := map[string]bool{}
	for _, d := range PublishedDesigns(ctx, project, commit, nil).Designs {
		designs[d.DesignID] = true
	}
	return needs, designs
}

type flags struct {
	from        cli.List
	show, lines string
	mapFile     string
	decline     cli.List
	forget      string
	noDocuments bool
}

// Commands is `adr baseline`, to be put under the `adr` group with the intent station's other adr verbs.
func Commands(n *Needs) []*cli.Command {
	if n == nil {
		n = &Needs{}
	}
	return []*cli.Command{{Name: "adr", Summary: "architecture decisions", Sub: []*cli.Command{{
		Name: "baseline", Summary: "the required topics, what covers them, and evidence from the repository and the engineer's own technical documents",
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{}
			fs.Var(&f.from, "from", "a technical document or a folder of them to use; may be given more than once")
			fs.StringVar(&f.show, "show", "", "show one document (DOC-NN), fenced as data")
			fs.StringVar(&f.lines, "lines", "", "with --show: the lines to show, such as 40-120")
			fs.StringVar(&f.mapFile, "map", "", "a JSON file with the map of all the documents")
			fs.Var(&f.decline, "decline", "the number of another decision the engineer does not want drafted")
			fs.StringVar(&f.forget, "forget", "", "stop using a document (DOC-NN); the file is left alone")
			fs.BoolVar(&f.noDocuments, "no-documents", false, "the engineer has no technical documents")
			return f
		},
		Run: func(c *cli.Call) (any, error) { return run(c, n) },
	}}}}
}

func run(c *cli.Call, n *Needs) (any, error) {
	f := c.Flags.(*flags)
	// --from and --decline each take one or more values, as 0.38.1's did ("--from a.md notes/"): the words after them
	// are theirs. Nothing else takes a word of its own.
	switch {
	case len(c.Args) == 0:
	case len(f.from) > 0:
		f.from = append(f.from, c.Args...)
	case len(f.decline) > 0:
		f.decline = append(f.decline, c.Args...)
	default:
		return nil, cli.Usagef("adr baseline takes no words of its own: %s", strings.Join(c.Args, " "))
	}
	if adr.IsUnattended(c.Env) {
		return nil, refusal.New("unattended", "Drafting the architecture decision baseline is an engineer's work, in conversation; a supervised execution does not do it.").
			Then("Run /mach adr baseline from Claude Code.")
	}
	cfg, err := config.Load(c.Project)
	if err != nil {
		return nil, refusal.Newf("bad-config", "The project's settings cannot be read: %v.", err).Then("Fix .factory/config.json and run it again.")
	}
	topics, _ := adr.RequiredTopics(cfg.ADR)
	now := c.Now()
	if f.show != "" {
		return Show(LoadRecord(c.Project), f.show, f.lines, topics, adr.DescribeTopic)
	}
	if f.lines != "" {
		return nil, cli.Usagef("--lines goes with --show")
	}
	done := map[string]any{}
	if len(f.from) > 0 || f.mapFile != "" || len(f.decline) > 0 || f.forget != "" || f.noDocuments {
		record := LoadRecord(c.Project)
		switch {
		case len(f.from) > 0:
			named, err := Name(c.Project, record, f.from, now)
			if err != nil {
				return nil, err
			}
			done["named"] = named
		case f.forget != "":
			out, err := Forget(record, f.forget)
			if err != nil {
				return nil, err
			}
			for k, v := range out {
				done[k] = v
			}
		case f.noDocuments:
			if len(record.Block().Items) > 0 {
				return nil, refusal.New("documents-named", "Technical documents are named for this baseline; forget them first (--forget) if they are not to be used.").
					Then("Forget each with --forget DOC-NN, then record --no-documents.")
			}
			record.Block().NoneAt = ptrTo(store.Stamp(now))
			done["no_documents"] = true
		case len(f.decline) > 0:
			var numbers []int
			for _, s := range f.decline {
				var x int
				if err := json.Unmarshal([]byte(s), &x); err != nil {
					return nil, cli.Usagef("--decline takes the number of another decision")
				}
				numbers = append(numbers, x)
			}
			out, err := Decline(record, numbers, topics, now)
			if err != nil {
				return nil, err
			}
			for k, v := range out {
				done[k] = v
			}
		default:
			raw, err := readMapInput(c, f.mapFile)
			if err != nil {
				return nil, err
			}
			head := adr.Head(c, c.Project)
			needs, designs := PublishedIDs(c, c.Project, head)
			needSet := map[string]bool{}
			for k := range needs {
				needSet[k] = true
			}
			mapped, err := RecordMap(record, raw, topics, MapCheck{Needs: needSet, Designs: designs, CheckApplies: checkApplies,
				Committed: func(p string) bool {
					return head != "" && p != "" && !strings.HasPrefix(p, "/") && !slices.Contains(strings.Split(p, "/"), "..") &&
						gitx.At(c.Project).Has(c, "cat-file", "-e", head+":"+p)
				}}, now)
			if err != nil {
				return nil, err
			}
			done["mapped"] = mapped
		}
		if err := SaveRecord(c.Project, record); err != nil {
			return nil, err
		}
	}
	var audit *Audit
	var a Audit
	if ok, _ := store.ReadOr(store.In(c.Project).AuditReport(), &a); ok {
		audit = &a
	}
	result, err := Gather(c, c.Project, cfg, audit, now)
	if err != nil {
		return nil, err
	}
	if len(done) > 0 {
		result.Done = done
	}
	listing, err := adr.FullListing(c, c.Project, cfg.ADR)
	if err != nil {
		return nil, err
	}
	byID := map[string]*adr.Record{}
	ids := map[string]bool{}
	for _, r := range listing.ADRs {
		if r.ID != nil {
			byID[*r.ID], ids[*r.ID] = r, true
		}
	}
	needs := map[string]int{}
	for _, nd := range result.Needs {
		needs[nd.NeedID] = nd.Revision
	}
	record := LoadRecord(c.Project)
	docs := record.Block()
	shown := Report(record, topics, ids, needs)
	result.Documents = shown
	for _, item := range result.ToDraft {
		var found []Item
		if shown.Fresh() {
			found = TopicItems(docs, item.Topic)
		}
		code := 0
		for _, e := range item.Evidence {
			if !strings.HasPrefix(e.Source, "need:") && !strings.HasPrefix(e.Source, "design:") {
				code++
			}
		}
		item.Evidence = append(item.Evidence, found...)
		item.FromDocuments = len(found) > 0 && code == 0
		item.NoEvidence = item.NoEvidence && len(found) == 0
		if shown.Fresh() {
			if e, ok := docs.Map.Topics[item.Topic]; ok {
				item.DocumentState = ptrTo(e.State)
			}
			_, item.OpenPointsFromDocument = DraftParts(docs, item.Topic, nil, needs)
		}
	}
	result.OpenPointsLeft, result.ReadyToAccept, result.DraftedFromDocuments = []map[string]any{}, []string{}, []string{}
	numbered := func(points []string) []map[string]any {
		out := []map[string]any{}
		for i, p := range points {
			out = append(out, map[string]any{"number": i + 1, "text": p})
		}
		return out
	}
	for _, w := range result.Waiting {
		for _, it := range w.ADRs {
			points, _ := it["open_points"].([]string)
			problems, _ := it["problems"].([]string)
			if deref(it["status"].(*string)) != "proposed" {
				continue
			}
			if len(points) > 0 {
				result.OpenPointsLeft = append(result.OpenPointsLeft, map[string]any{"topic": w.Topic, "id": it["id"], "file": it["file"], "open_points": numbered(points)})
			} else if len(problems) == 0 {
				result.ReadyToAccept = append(result.ReadyToAccept, deref(it["id"].(*string)))
			}
		}
	}
	var toOffer []any
	for _, dec := range shown.Decisions {
		if dec["state"] == "to-offer" {
			toOffer = append(toOffer, dec["n"])
		}
		id, _ := dec["adr"].(string)
		if id == "" {
			continue
		}
		result.DraftedFromDocuments = append(result.DraftedFromDocuments, id)
		r := byID[id]
		if r == nil || r.StatusText() != "proposed" {
			continue
		}
		if points := adr.OpenPoints(r.Text); len(points) > 0 {
			result.OpenPointsLeft = append(result.OpenPointsLeft, map[string]any{"topic": nil, "decision": dec["n"], "id": id, "file": r.File, "open_points": numbered(points)})
		} else if len(r.Problems) == 0 {
			result.ReadyToAccept = append(result.ReadyToAccept, id)
		}
	}
	result.TicketsWaiting = []string{}
	if n.WaitingForBaseline != nil {
		result.TicketsWaiting = nonNil(n.WaitingForBaseline(c))
	}
	result.Landing = adr.LandingOf(cfg.ADR)
	script := orDefault(n.RunScript, "mach")
	result.WriteWith = "For each topic in to_draft: " + script + " adr new --baseline <topic> --title ... --context ... --decision ... " +
		"[--option ...] [--consequence ...] [--applies-to path:...|app:...] [--open-point ...] [--serves TN-NN ...]. " +
		"For a from_product topic, --serves each need drafted from and at least two --option entries. It is written as proposed, commits nothing."
	result.SettleWith = "For each open point: " + script + " adr settle <ADR-NNNN> --point <n> --answer \"<the engineer's answer>\" [--decision \"...\"] [--not-decided]."
	result.DocumentsWith = "adr baseline --from <file or folder>... names technical documents; --show DOC-NN [--lines A-B] reads one; --map <json> " +
		"records the map of all of them; --decline N... records the engineer's no to other decisions; --forget DOC-NN stops using " +
		"one; --no-documents records that there are none. adr new --document-decision N drafts another decision from them."
	offer := "offer the other decisions in documents.decisions marked to-offer, once, as one list: the engineer takes all, some or none; " +
		"draft each taken with adr new --document-decision <n>, and record the rest with --decline."
	settle := " Then settle every open point with the engineer, one question at a time."
	switch {
	case shown.AskForDocuments && len(result.ToDraft) > 0 && len(result.Waiting) == 0:
		result.Next = "Before drafting, find out once from the engineer you are working with whether they have technical documents for this project (architecture notes, a design, " +
			"stack, deployment or coding-standards notes, ADRs in another format; Markdown or text). Name them with --from, or record --no-documents."
	case len(shown.Changed) > 0:
		result.Next = "Tell the engineer what changed in documents.changed; on their word, name each again (--from) or forget it (--forget)."
	case shown.Map != nil && !shown.Fresh():
		result.Next = "Read every technical document whole (--show each DOC-NN; --lines for the rest when it is cut short), then record one map of all " +
			"of them (--map) before drafting anything."
	case len(result.ToDraft) > 0:
		result.Next = "Draft each topic in to_draft."
		if len(toOffer) > 0 {
			result.Next += " Then " + offer
		}
		result.Next += settle
	case len(toOffer) > 0:
		result.Next = strings.ToUpper(offer[:1]) + offer[1:] + settle
	case len(result.OpenPointsLeft) > 0:
		result.Next = "Settle the open points left with the engineer, one question at a time."
	case len(result.ReadyToAccept) > 0:
		result.Next = "Every draft is settled: find out once from the engineer you are working with whether to accept them (adr accept)."
	case len(result.Waiting) > 0:
		result.Next = "Nothing is left to draft or settle. The decisions bind once they are committed on the main branch: offer to put them there the project's way (landing)."
	default:
		result.Next = "Nothing is left to draft or settle. Every required topic is covered: tickets can be planned and built now."
	}
	result.BaselineCovered = len(result.ToDraft) == 0 && len(result.Waiting) == 0
	return result, nil
}

func readMapInput(c *cli.Call, path string) (any, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.Dir, path)
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, docError("%s is not a file, so the map could not be read.", path)
	}
	if fi.Size() > maxInputBytes {
		return nil, docError("%s is larger than %d bytes, so the map was not read.", path, maxInputBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil, docError("%s is not JSON, so the map was not read.", path)
	}
	return v, nil
}
