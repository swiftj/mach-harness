package cleanup

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/config"
	"mach/internal/store"
)

// RaisedCodes are the ways a person can have decided something on a ticket, in the order they are said.
var RaisedCodes = []string{"human-approval", "human-approval-required", "sent-back-by-person", "security-exception", "adr-exception", "escalated", "blocked",
	"needs-person", "merged-by-person", "taken-over-by-person", "replanned-by-person", "abandoned-by-person"}

const takeoversFile = "takeovers.jsonl" // a step a person took over from another worker

// Signal is one way a person decided something on a ticket, and where it is recorded.
type Signal struct{ Code, Where string }

// Raised is every signal found, in RaisedCodes' order. As JSON it is an object from code to where, in that order.
type Raised []Signal

func (r Raised) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, s := range r {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(s.Code)
		v, _ := json.Marshal(s.Where)
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Codes are the codes alone, as the run record keeps them.
func (r Raised) Codes() []string {
	out := []string{}
	for _, s := range r {
		out = append(out, s.Code)
	}
	return out
}

// numbered are folders named like round-2 or previous-3, in numeric order, each with its round. A repeat of a round
// (round-2.1, a re-review after the merge station voided an approval) carries its round's number and sorts after it.
func numbered(folder, prefix string) []struct {
	N    int
	Path string
} {
	re := regexp.MustCompile(`-(\d+)(?:\.(\d+))?$`)
	type item struct {
		n, m int
		path string
	}
	var items []item
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		m := re.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		k, _ := strconv.Atoi(or(m[2], "0"))
		items = append(items, item{n, k, filepath.Join(folder, e.Name())})
	}
	slices.SortFunc(items, func(a, b item) int {
		if a.n != b.n {
			return a.n - b.n
		}
		return a.m - b.m
	})
	out := make([]struct {
		N    int
		Path string
	}, len(items))
	for i, it := range items {
		out[i].N, out[i].Path = it.n, it.path
	}
	return out
}

// jsonLines is every object line of a JSON-lines file holding needle ("" for every line). Never fails.
func jsonLines(path, needle string) []map[string]jsontext.Value {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var found []map[string]jsontext.Value
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if needle != "" && !bytes.Contains(line, []byte(needle)) {
			continue
		}
		var item map[string]jsontext.Value
		if json.Unmarshal(line, &item) == nil && item != nil {
			found = append(found, item)
		}
	}
	return found
}

func str(v jsontext.Value) string {
	var s string
	if json.Unmarshal(v, &s) != nil {
		return ""
	}
	return s
}

func isTrue(v jsontext.Value) bool { return string(v) == "true" }

func present(v jsontext.Value) bool { return len(v) > 0 && string(v) != "null" }

func nonEmptyList(v jsontext.Value) bool {
	var list []jsontext.Value
	return json.Unmarshal(v, &list) == nil && len(list) > 0
}

var blockedLabelRE = regexp.MustCompile(`(?m)^labels:.*\bblocked-requires-sme\b`)

// raisedToPerson is whether a person decided something on this ticket, by rule, from what the ticket and the line
// already hold. Never a judgment: nothing found means no record of a person's part.
func raisedToPerson(c *cell, outcome string) Raised {
	found := map[string]string{}
	add := func(code, where string) {
		if _, ok := found[code]; !ok {
			found[code] = where
		}
	}
	review := filepath.Join(c.root, "review")
	folders := []string{}
	for _, r := range numbered(review, "round-") {
		folders = append(folders, r.Path)
	}
	for _, folder := range append(folders, review) {
		var decision, packet map[string]jsontext.Value
		readJSON(filepath.Join(folder, "decision.json"), &decision)
		readJSON(filepath.Join(folder, "packet.json"), &packet)
		where := rel(c.project, folder)
		if present(decision["human_approval"]) {
			add("human-approval", where+"/decision.json human_approval")
		}
		if isTrue(decision["human_approval_required"]) {
			add("human-approval-required", where+"/decision.json human_approval_required")
		} else if isTrue(packet["human_approval_required"]) {
			add("human-approval-required", where+"/packet.json human_approval_required")
		}
		if str(decision["rejected_by"]) == "a person" {
			add("sent-back-by-person", where+"/decision.json rejected_by")
		}
		if nonEmptyList(decision["exceptions"]) {
			add("security-exception", where+"/decision.json exceptions")
		}
		if str(decision["outcome"]) == "ESCALATE" {
			add("escalated", where+"/decision.json outcome ESCALATE")
		}
	}
	if len(c.info.ADRExceptions) > 0 {
		add("adr-exception", "cell.json adr_exceptions")
	}
	if c.info.Stage == "blocked" {
		add("blocked", "cell.json stage blocked")
	}
	ticketFile := filepath.Join(store.In(c.project).Factory(), "tickets", c.id+".md")
	if data, err := os.ReadFile(ticketFile); err == nil {
		if m := regexp.MustCompile(`(?s)^---\n(.*?)\n---`).FindSubmatch(data); m != nil && blockedLabelRE.Match(m[1]) {
			add("blocked", ".factory/tickets/"+c.id+".md label blocked-requires-sme")
		}
	}
	for _, item := range jsonLines(filepath.Join(store.In(c.project).Factory(), "intake", "events.jsonl"), `"`+c.id+`"`) {
		if str(item["type"]) == "human.required" && str(item["ticket_id"]) == c.id {
			add("needs-person", ".factory/intake/events.jsonl human.required")
			break
		}
	}
	if c.info.Merged != nil && c.info.Merged.ByPerson {
		add("merged-by-person", "cell.json merged.by_person")
	}
	for _, item := range jsonLines(filepath.Join(c.root, "lifecycle.jsonl"), "by_person") {
		var data map[string]jsontext.Value
		_ = json.Unmarshal(item["data"], &data)
		if str(item["type"]) == "gate.evaluated" && str(item["station"]) == "merge" && isTrue(data["by_person"]) && str(data["outcome"]) == "pass" {
			add("merged-by-person", "lifecycle.jsonl merge.run by_person")
		}
	}
	if outcome == "merged" && !(c.info.Stage == "merged" && c.info.Merged != nil) {
		add("merged-by-person", "cell.json has no merge recorded by the merge station: the work was landed by hand")
	}
	if len(jsonLines(filepath.Join(c.root, takeoversFile), "")) > 0 {
		add("taken-over-by-person", takeoversFile)
	}
	var states []string
	for _, pattern := range []string{"lanes/*/lane.json", "lanes/*/set-aside/*/lane.json", "plan-history/*/lanes/*/lane.json"} {
		m, _ := filepath.Glob(filepath.Join(c.root, pattern))
		states = append(states, m...)
	}
	slices.Sort(states)
	for _, state := range states {
		var lane struct {
			Earlier []map[string]jsontext.Value `json:"earlier_holders"`
		}
		if readJSON(state, &lane) && slices.ContainsFunc(lane.Earlier, func(h map[string]jsontext.Value) bool { return h != nil && str(h["why"]) == "" }) {
			add("taken-over-by-person", rel(c.project, state)+" earlier_holders")
		}
	}
	var ledger struct {
		Slices map[string]struct {
			TicketID string `json:"ticket_id"`
			Claim    *struct {
				Notes []jsontext.Value `json:"notes"`
			} `json:"claim"`
		} `json:"slices"`
	}
	if readJSON(filepath.Join(store.In(c.project).Factory(), "intake", "ledger.json"), &ledger) {
		for _, entry := range ledger.Slices {
			if entry.TicketID == c.id && entry.Claim != nil && slices.ContainsFunc(entry.Claim.Notes, func(n jsontext.Value) bool { return strings.HasPrefix(str(n), "Taken over from") }) {
				add("taken-over-by-person", ".factory/intake/ledger.json claim notes")
			}
		}
	}
	replans, _ := filepath.Glob(filepath.Join(c.root, "plan-history", "*", "replan.json"))
	slices.Sort(replans)
	byPerson := slices.ContainsFunc(replans, func(p string) bool {
		var r struct {
			By string `json:"by"`
		}
		return readJSON(p, &r) && r.By == "a person"
	})
	if present(c.info.ADRReplans) && string(c.info.ADRReplans) != "[]" {
		add("replanned-by-person", "cell.json adr_replans")
	} else if byPerson {
		add("replanned-by-person", "plan-history/<n>/replan.json by")
	}
	if outcome == "abandoned" {
		add("abandoned-by-person", "mach cleanup run --abandon, given a person's reason")
	}
	var out Raised
	for _, code := range RaisedCodes {
		if where, ok := found[code]; ok {
			out = append(out, Signal{code, where})
		}
	}
	return out
}

// Archive settings: cleanup.archive.
var archiveValues = []string{"none", "raised", "all"}

const archiveDefault = "none"

// archiveSetting is cleanup.archive, and a note when the value given cannot be used (it then reads as the default).
func archiveSetting(cfg *config.Config) (string, string) {
	var section map[string]jsontext.Value
	if cfg == nil || store.Unmarshal(cfg.Rest["cleanup"], &section) != nil {
		return archiveDefault, ""
	}
	value, ok := section["archive"]
	if !ok || string(value) == "null" {
		return archiveDefault, ""
	}
	if s := str(value); slices.Contains(archiveValues, s) {
		return s, ""
	}
	shown := string(value)
	if len(shown) > 60 {
		shown = shown[:60]
	}
	return archiveDefault, fmt.Sprintf(`cleanup.archive in .factory/config.json is %s, which is not one of "none", "raised" or "all", so it reads as the default, "%s".`,
		shown, archiveDefault)
}

// Decision is whether a ticket's archive is kept on this machine, why, and who said so.
type Decision struct {
	Kept        bool   `json:"kept"`
	Setting     string `json:"setting"`
	ChosenBy    string `json:"chosen_by"` // "flag", "setting" or "abandon"
	Published   *bool  `json:"published"`
	Reason      string `json:"reason"`
	SettingNote string `json:"setting_note,omitzero"`
}

// decide is the archive decision: the run's flag first ("keep", "drop" or ""), then the setting.
func decide(cfg *config.Config, raised Raised, flag string) Decision {
	setting, note := archiveSetting(cfg)
	d := Decision{Setting: setting, ChosenBy: "setting", SettingNote: note}
	switch {
	case flag == "keep":
		d.Kept, d.ChosenBy, d.Reason = true, "flag", "A person asked for this ticket's archive to be kept (mach cleanup run --keep-archive)."
	case flag == "drop":
		d.ChosenBy, d.Reason = "flag", "The evidence files were not kept after cleanup: a person asked for no archive of this ticket (mach cleanup run --no-archive)."
	case setting == "all":
		d.Kept, d.Reason = true, `The project keeps every ticket's archive (cleanup.archive is "all").`
	case setting == "none":
		d.Reason = `The evidence files were not kept after cleanup: the project keeps no archives (cleanup.archive is "none").`
	case len(raised) > 0:
		d.Kept, d.Reason = true, fmt.Sprintf(`Kept because a person decided something on this ticket (%s), and cleanup.archive is "raised".`, strings.Join(raised.Codes(), ", "))
	default:
		d.Reason = `The evidence files were not kept after cleanup: cleanup.archive is "raised" and no person decided anything on this ticket.`
	}
	return d
}
