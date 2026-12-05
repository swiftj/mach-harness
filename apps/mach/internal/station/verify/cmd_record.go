package verify

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/cli"
)

// evidencePath is a path named relative to the evidence folder, refused if it leaves it.
func (v *vt) evidencePath(name, what string) (string, error) {
	if strings.TrimSpace(name) == "" || filepath.IsAbs(name) {
		return "", refused("outside-evidence", "%s must be named relative to the evidence folder (%s), such as 'consumer-run.log'.", what, v.evidence())
	}
	root, _ := filepath.Abs(v.evidence())
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	path := filepath.Clean(filepath.Join(root, name))
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if rel, err := filepath.Rel(root, path); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", refused("outside-evidence", "'%s' is outside the evidence folder. Save evidence under %s and name it relative to that folder.", name, v.evidence())
	}
	return path, nil
}

// relEvidence is a path inside the evidence folder, relative to it with forward slashes.
func (v *vt) relEvidence(path string) string {
	root, _ := filepath.Abs(v.evidence())
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	rel, _ := filepath.Rel(root, path)
	return filepath.ToSlash(rel)
}

// notSeen is the lines where the check's driver noted that what the spec says was NOT seen, in its latest capture.
func (v *vt) notSeen(id string) []string {
	text, err := readFile(filepath.Join(v.checkDir(id), observedFile))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range splitLines(text) {
		if strings.Contains(line, "NOT seen:") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// passProblem is why MACH's own output says a check did not hold, so it cannot be recorded as a pass; "" when nothing
// says so.
func (v *vt) passProblem(id, proof string) string {
	if u, ok := v.res.Unproven[id]; ok {
		return fmt.Sprintf("%s is marked unproven after %d tries: MACH never saw it hold, so it cannot be recorded as a pass. "+
			"Carry on with the other checks; finish says what happens to it.", id, u.Tries)
	}
	if proof == "tests" {
		var info TestsCheck
		if v.res.TestsProof != nil {
			info = v.res.TestsProof.Checks[id]
		}
		if len(info.Files) == 0 {
			return fmt.Sprintf("No test names %s, so the builder's tests do not prove it. Record a failed check saying which test is missing "+
				"(evidence/%s/%s/%s).", id, checksDir, id, testsLog)
		}
		if info.Passed == nil || !*info.Passed {
			return fmt.Sprintf("A test that names %s did not pass in the run, or the run failed (evidence/%s/%s/%s). Record a failed check with what the run shows.",
				id, checksDir, id, testsLog)
		}
		return ""
	}
	if tries := v.res.Tries[id]; len(tries) > 0 && tries[len(tries)-1].ExitCode != 0 {
		return fmt.Sprintf("The latest capture of %s ended with exit code %d: its driver did not finish. Fix the driver and capture it again, "+
			"or record what you saw as a failure.", id, tries[len(tries)-1].ExitCode)
	}
	if seen := v.notSeen(id); len(seen) > 0 {
		return fmt.Sprintf("The driver for %s noted that the spec was not met: %s. Record it as a failure with that evidence.", id, seen[0])
	}
	return ""
}

// recordInput is one check to record, as the verifier gave it. Evidence is a name, a list of names, or absent.
type recordInput struct {
	ID       any            `json:"id"`
	Result   any            `json:"result"`
	Evidence jsontext.Value `json:"evidence"`
	Note     any            `json:"note"`
}

type checked struct {
	id   string
	rec  Record
	kind string
}

// checkedRecord is one check with every condition a record must meet. It changes nothing.
func (v *vt) checkedRecord(known map[string]Target, in recordInput) (checked, error) {
	id, _ := in.ID.(string)
	target, ok := known[id]
	if !ok {
		return checked{}, refused("unknown-item", "%v is not something this verification must prove. Expected one of: %s.", printable(in.ID), strings.Join(keysInOrder(v, known), ", "))
	}
	result, _ := in.Result.(string)
	if result != "pass" && result != "fail" {
		return checked{}, refused("refused", "%s: the result must be 'pass' or 'fail'.", id)
	}
	if result == "pass" && target.Kind != kindMock {
		proof := target.Proof
		if proof == "" {
			proof = "drive"
		}
		if problem := v.passProblem(id, proof); problem != "" {
			return checked{}, refused("pass-contradicted", "%s cannot be recorded as a pass: %s", id, problem)
		}
	}
	note, _ := in.Note.(string)
	note = strings.Join(strings.Fields(note), " ")
	if len([]rune(note)) < 20 {
		return checked{}, refused("refused", "The note must say what you did and what you observed, in a sentence; for a failure, what was expected and what happened instead.")
	}
	var names []string
	bad := false
	switch {
	case len(in.Evidence) == 0 || string(in.Evidence) == "null":
		names = v.checkFolderFiles(id) // a check's own folder is its evidence unless other files are named
	default:
		var one string
		var many []any
		if json.Unmarshal(in.Evidence, &one) == nil {
			names = []string{one}
		} else if json.Unmarshal(in.Evidence, &many) == nil {
			for _, item := range many {
				s, ok := item.(string)
				if !ok {
					bad = true
				}
				names = append(names, s)
			}
		} else {
			bad = true
		}
	}
	if bad || len(names) == 0 {
		return checked{}, refused("refused", "%s: name at least one evidence file, relative to the evidence folder (or capture it into evidence/%s/%s/, which then serves as its evidence).",
			id, checksDir, id)
	}
	var files []EvidenceFile
	for _, name := range names {
		path, err := v.evidencePath(name, "Evidence")
		if err != nil {
			return checked{}, err
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return checked{}, refused("refused", "Evidence file '%s' does not exist or is empty.", name)
		}
		if float64(st.ModTime().UnixNano())/1e9 < v.res.StartedEpoch-1 {
			return checked{}, refused("stale-evidence", "Evidence file '%s' is older than this verification run. Capture it again; old evidence proves nothing about this build.", name)
		}
		rel := v.relEvidence(path)
		if rel == suiteLog {
			return checked{}, refused("builder-evidence", "The builder's own test run is not evidence for a check. Exercise the behavior yourself and capture that.")
		}
		if contains(autoFiles, rel) {
			return checked{}, refused("station-file-as-evidence", "'%s' is written by the verify station itself and cannot stand as your evidence.", rel)
		}
		if len(v.res.Mocks) > 0 && strings.Split(rel, "/")[0] == mocksDir {
			return checked{}, refused("mock-as-evidence", "'%s' is the product manager's approved design mock, not evidence of this build. Capture the built screen yourself.", rel)
		}
		files = append(files, EvidenceFile{File: rel, SHA256: sha(path), Bytes: st.Size()})
	}
	return checked{id: id, kind: target.Kind, rec: Record{Kind: target.Kind, Result: result, Note: note, Evidence: files}}, nil
}

func printable(x any) string {
	if x == nil {
		return "None"
	}
	return fmt.Sprint(x)
}

func keysInOrder(v *vt, known map[string]Target) []string {
	var out []string
	for _, t := range v.targets() {
		if _, ok := known[t.ID]; ok {
			out = append(out, t.ID)
		}
	}
	for k := range known {
		if !contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// recordsFrom is the checks listed in a records file the verifier wrote with its file tools.
func (v *vt) recordsFrom(source string) ([]recordInput, error) {
	path := source
	if !filepath.IsAbs(source) {
		path = filepath.Join(v.c.Dir, source)
		if !isFile(path) && isFile(v.t.Path(source)) {
			path = v.t.Path(source)
		}
	}
	resolved, _ := filepath.Abs(path)
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	}
	root, _ := filepath.Abs(v.evidence())
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if rel, err := filepath.Rel(root, resolved); err == nil && !strings.HasPrefix(rel, "..") {
		return nil, refused("records-in-evidence", "The records file must not be in the evidence folder, where it would count as evidence. Write it to %s.", v.t.Path(RecordsFile))
	}
	data, err := os.ReadFile(path)
	var raw jsontext.Value
	if err != nil || json.Unmarshal(data, &raw) != nil {
		return nil, refused("records-unreadable", "%s is missing or is not valid JSON.", source)
	}
	var items []recordInput
	var objects []map[string]jsontext.Value
	if json.Unmarshal(raw, &objects) != nil || len(objects) == 0 || json.Unmarshal(raw, &items) != nil {
		return nil, refused("records-invalid", `The records file must be a JSON list of {"id": "AC-01", "result": "pass" or "fail", "evidence": ["<file in the evidence folder>"], `+
			`"note": "<what you did and what you observed>"} objects.`)
	}
	for _, o := range objects {
		if o == nil {
			return nil, refused("records-invalid", `The records file must be a JSON list of {"id": "AC-01", "result": "pass" or "fail", "evidence": ["<file in the evidence folder>"], `+
				`"note": "<what you did and what you observed>"} objects.`)
		}
	}
	count := map[string]int{}
	for _, item := range items {
		count[printable(item.ID)]++
	}
	var repeated []string
	for id, n := range count {
		if n > 1 {
			repeated = append(repeated, id)
		}
	}
	sort.Strings(repeated)
	if len(repeated) > 0 {
		return nil, refused("records-invalid", "The records file lists %s more than once.", strings.Join(repeated, ", "))
	}
	return items, nil
}

type recordFlags struct {
	result, note, from *string
	evidence           *cli.List
}

func (s *station) record() verb {
	return verb{name: "record", args: "<ticket> [<ID>]", summary: "record one proven or failed check with its evidence, or several from a file",
		flags: func(fs *flag.FlagSet) any {
			return &recordFlags{result: fs.String("result", "", "pass or fail"), note: fs.String("note", "", "what you did and what you observed"),
				from:     fs.String("from", "", "a JSON list of checks, each {id, result, evidence, note}, written outside the evidence folder"),
				evidence: list(fs, "evidence", "an evidence file, relative to the evidence folder (repeatable)")}
		},
		run: func(v *vt, f any) (any, error) { return v.record(f.(*recordFlags)) }}
}

func (v *vt) record(f *recordFlags) (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	known := v.targetByID()
	target := v.c.Arg(1)
	var records []checked
	if *f.from != "" {
		if target != "" || *f.result != "" || len(*f.evidence) > 0 || *f.note != "" {
			return nil, refused("refused", "Give either --from with a records file, or one check (ID, --result, --evidence, --note), not both.")
		}
		items, err := v.recordsFrom(*f.from)
		if err != nil {
			return nil, err
		}
		// Every check is validated before any is recorded: a file with one bad entry records nothing.
		for _, item := range items {
			c, err := v.checkedRecord(known, item)
			if err != nil {
				return nil, err
			}
			records = append(records, c)
		}
	} else {
		_, isKnown := known[target]
		hasFolder := isKnown && len(v.checkFolderFiles(target)) > 0
		var missing []string
		for _, m := range []struct {
			name string
			ok   bool
		}{{"an item ID", target != ""}, {"--result", *f.result != ""}, {"--evidence", len(*f.evidence) > 0 || hasFolder}, {"--note", *f.note != ""}} {
			if !m.ok {
				missing = append(missing, m.name)
			}
		}
		if len(missing) > 0 {
			return nil, refused("refused", "record needs %s (or --from with a records file).", strings.Join(missing, ", "))
		}
		in := recordInput{ID: target, Result: *f.result, Note: *f.note}
		if len(*f.evidence) > 0 {
			in.Evidence, _ = json.Marshal([]string(*f.evidence))
		}
		c, err := v.checkedRecord(known, in)
		if err != nil {
			return nil, err
		}
		records = append(records, c)
	}
	at := v.now()
	for _, r := range records {
		r.rec.At = at
		v.res.Records[r.id] = r.rec
	}
	if err := v.save(); err != nil {
		return nil, err
	}
	for _, r := range records {
		var ev []map[string]any
		for _, e := range r.rec.Evidence {
			ev = append(ev, map[string]any{"path": "evidence/" + e.File, "sha256": e.SHA256})
		}
		v.t.Log().Record("verify.check_recorded", "verify", map[string]any{"item": r.id, "kind": r.kind, "result": r.rec.Result, "evidence": ev})
	}
	var remaining []string
	for _, t := range v.targets() {
		if _, ok := v.res.Records[t.ID]; !ok {
			remaining = append(remaining, t.ID)
		}
	}
	var left any = remaining
	if len(remaining) == 0 {
		left = "none; run finish"
	}
	if len(records) == 1 {
		return answer(fields{"status": "RECORDED", "id": records[0].id, "result": records[0].rec.Result, "remaining": left},
			fmt.Sprintf("Recorded %s: %s.", records[0].id, records[0].rec.Result), "Still to record: "+fmt.Sprint(left)), nil
	}
	ids := []string{}
	results := map[string]string{}
	for _, r := range records {
		ids = append(ids, r.id)
		results[r.id] = r.rec.Result
	}
	return answer(fields{"status": "RECORDED", "ids": ids, "results": results, "remaining": left},
		fmt.Sprintf("Recorded %s.", strings.Join(ids, ", ")), "Still to record: "+fmt.Sprint(left)), nil
}
