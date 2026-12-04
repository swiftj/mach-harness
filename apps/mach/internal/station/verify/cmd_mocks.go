package verify

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/cli"
	"mach/internal/store"
)

// M14 part C: the product manager's approved pictures, in the ticket's mocks/ (written by intake). For a web, desktop
// or mobile slice each needs a side-by-side record against a capture of the built screen from this run.

var (
	mockAppTypes = []string{"web", "desktop", "mobile"}
	mockFileRE   = regexp.MustCompile(`^[0-9a-f]{64}\.(png|jpg)$`)
	mockResults  = map[string]string{"matches": "matches", "differs": "differs", "cannot-compare": "cannot compare"}
)

type manifestItem struct {
	File    *string        `json:"file"`
	SHA256  string         `json:"sha256"`
	For     *string        `json:"for"`
	Binding jsontext.Value `json:"binding"`
	Note    jsontext.Value `json:"note"`
}

// prepareMocks copies each mock into evidence/mocks/ after checking its hash against the manifest intake wrote. None
// when the ticket has no mocks or its app type has no screen to compare.
func (v *vt) prepareMocks() (map[string]Mock, error) {
	folder := v.t.Path(mocksDir)
	if st, err := os.Lstat(folder); err != nil || !st.IsDir() {
		return nil, nil
	}
	var manifest struct {
		Mocks []manifestItem `json:"mocks"`
	}
	if !readJSON(filepath.Join(folder, "manifest.json"), &manifest) || len(manifest.Mocks) == 0 || !contains(mockAppTypes, v.appType()) {
		return nil, nil
	}
	found := map[string]Mock{}
	os.MkdirAll(v.ev(mocksDir), 0o755)
	for i, item := range manifest.Mocks {
		name := val(item.File)
		source := filepath.Join(folder, name)
		st, err := os.Lstat(source)
		if item.File == nil || !mockFileRE.MatchString(name) || err != nil || !st.Mode().IsRegular() || sha(source) != item.SHA256 ||
			strings.Split(name, ".")[0] != item.SHA256 {
			return nil, refused("mock-changed", "The design mock %s in the ticket's folder is missing or is not the approved picture. Nothing was verified; a person needs to look at it.",
				cut(name, 80))
		}
		data, _ := os.ReadFile(source)
		if err := os.WriteFile(v.ev(mocksDir, name), data, 0o644); err != nil {
			return nil, err
		}
		found[fmt.Sprintf("MOCK-%d", i+1)] = Mock{SHA256: item.SHA256, File: mocksDir + "/" + name, For: item.For, Binding: string(item.Binding) == "true",
			Note: orNull(item.Note)}
	}
	return found, nil
}

// isPicture reports whether a file is a PNG or a JPEG by its first bytes, whatever its name.
func isPicture(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 8)
	n, _ := f.Read(head)
	head = head[:n]
	return bytes.Equal(head, []byte("\x89PNG\r\n\x1a\n")) || bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff})
}

type compareFlags struct {
	result, note        *string
	capture, difference *cli.List
}

func (s *station) compare() verb {
	return verb{name: "compare", args: "<ticket> <MOCK-N>", summary: "record a design mock side by side with a capture of the built screen from this run",
		flags: func(fs *flag.FlagSet) any {
			return &compareFlags{result: fs.String("result", "", "matches, differs or cannot-compare"),
				note:       fs.String("note", "", "what you captured and how it compares; for cannot-compare, why not"),
				capture:    list(fs, "capture", "the capture of the built screen, relative to the evidence folder (repeatable)"),
				difference: list(fs, "difference", "for differs: one difference, in plain words (repeatable)")}
		},
		run: func(v *vt, f any) (any, error) { return v.compare(f.(*compareFlags)) }}
}

func (v *vt) compare(f *compareFlags) (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	id := v.c.Arg(1)
	mock, ok := v.res.Mocks[id]
	if !ok {
		names := sortedKeys(v.res.Mocks)
		listed := strings.Join(names, ", ")
		if listed == "" {
			listed = "none"
		}
		return nil, refused("unknown-mock", "%s is not a design mock this verification compares. Expected one of: %s.", id, listed)
	}
	result, ok := mockResults[*f.result]
	if !ok {
		return nil, refused("refused", "--result must be matches, differs or cannot-compare.")
	}
	note := strings.Join(strings.Fields(*f.note), " ")
	var differences []string
	for _, d := range *f.difference {
		if strings.TrimSpace(d) != "" {
			differences = append(differences, strings.Join(strings.Fields(d), " "))
		}
	}
	if len([]rune(note)) < 20 {
		return nil, refused("refused", "The note must say, in a sentence, what you captured and how it compares; for cannot-compare, why it cannot be compared.")
	}
	if result == "differs" {
		short := len(differences) == 0
		for _, d := range differences {
			if len([]rune(d)) < 10 {
				short = true
			}
		}
		if short {
			return nil, refused("refused", "A mock that differs needs each difference in plain words: --difference \"the button is grey, the mock's is blue\" (repeatable).")
		}
	} else if len(differences) > 0 {
		return nil, refused("refused", "--difference is only for a mock that differs.")
	}
	if result != "cannot compare" && len(*f.capture) == 0 {
		return nil, refused("refused", "Name the capture of the built screen from this run (--capture), relative to the evidence folder.")
	}
	var captures []EvidenceFile
	if len(*f.capture) > 0 {
		raw, _ := json.Marshal([]string(*f.capture))
		c, err := v.checkedRecord(map[string]Target{id: {ID: id, Kind: kindMock}}, recordInput{ID: id, Result: "pass", Evidence: raw, Note: note})
		if err != nil {
			return nil, err
		}
		captures = c.rec.Evidence
	}
	if result != "cannot compare" {
		picture := false
		for _, e := range captures {
			if isPicture(v.ev(e.File)) {
				picture = true
			}
		}
		if !picture {
			return nil, refused("capture-not-a-picture", "The capture must include a picture of the built screen (a PNG or JPEG, judged by its content).")
		}
	}
	copyPath := v.ev(mock.File)
	st, err := os.Stat(copyPath)
	if err != nil || sha(copyPath) != mock.SHA256 {
		return nil, refused("mock-changed", "The design mock evidence/%s changed or disappeared. Start verification again.", mock.File)
	}
	if differences == nil {
		differences = []string{}
	}
	capture := []string{}
	for _, e := range captures {
		capture = append(capture, e.File)
	}
	if v.res.MockRecords == nil {
		v.res.MockRecords = map[string]MockRecord{}
	}
	at := v.now()
	v.res.MockRecords[id] = MockRecord{Result: result, Note: note, Differences: differences, Capture: capture, At: at}
	// Also a check like any other, citing the mock and the capture, so the two are catalogued side by side. Only a
	// binding mock that differs is a failed check; anything else is for the product seat (summary.json mock_findings).
	recResult := "pass"
	if result == "differs" && mock.Binding {
		recResult = "fail"
	}
	recNote := result + ": " + note
	if len(differences) > 0 {
		recNote += " Differences: " + strings.Join(differences, "; ")
	}
	v.res.Records[id] = Record{Kind: kindMock, Result: recResult, At: at, Note: recNote,
		Evidence: append([]EvidenceFile{{File: mock.File, SHA256: mock.SHA256, Bytes: st.Size()}}, captures...)}
	if err := v.save(); err != nil {
		return nil, err
	}
	var remaining []string
	for _, k := range sortedKeys(v.res.Mocks) {
		if _, ok := v.res.MockRecords[k]; !ok {
			remaining = append(remaining, k)
		}
	}
	var left any = remaining
	if len(remaining) == 0 {
		left = "none"
	}
	return answer(fields{"status": "COMPARED", "id": id, "result": result, "binding": mock.Binding, "remaining_mocks": left},
		fmt.Sprintf("%s: %s.", id, result)), nil
}

// mockVerdict is what the mocks add to the verdict: what is still incomplete, each mock with its result, and the
// findings for the review panel's product seat. All empty for a ticket without mocks.
func (v *vt) mockVerdict() ([]string, map[string]SummaryMock, []string) {
	if len(v.res.Mocks) == 0 {
		return nil, nil, nil
	}
	var incomplete, findings []string
	shown := map[string]SummaryMock{}
	for _, id := range sortedKeys(v.res.Mocks) {
		mock := v.res.Mocks[id]
		rec, ok := v.res.MockRecords[id]
		forWhat := val(mock.For)
		if forWhat == "" {
			forWhat = "the whole slice"
		}
		binding := ""
		if mock.Binding {
			binding = ", binding"
		}
		what := fmt.Sprintf("%s (the design mock for %s%s)", id, forWhat, binding)
		if _, recorded := v.res.Records[id]; !ok || !recorded {
			incomplete = append(incomplete, fmt.Sprintf("No side-by-side record for %s. Compare the built screen with it: mach verify compare %s %s ...", what, v.t.ID, id))
			continue
		}
		switch {
		case rec.Result == "differs" && !mock.Binding:
			findings = append(findings, what+" differs: "+strings.Join(rec.Differences, "; "))
		case rec.Result == "cannot compare" && mock.Binding && (v.headless() || !v.driven()):
			findings = append(findings, what+" could not be compared, because this change was verified without a screen: "+rec.Note)
		case rec.Result == "cannot compare" && mock.Binding:
			incomplete = append(incomplete, fmt.Sprintf("%s could not be compared (%s), and it is binding, so it is not proven.", what, rec.Note))
		case rec.Result == "cannot compare":
			findings = append(findings, what+" could not be compared: "+rec.Note)
		}
		shown[id] = SummaryMock{SHA256: mock.SHA256, File: mock.File, For: mock.For, Binding: mock.Binding, Note: mock.Note, Result: rec.Result,
			Differences: rec.Differences, Capture: rec.Capture}
	}
	if findings == nil {
		findings = []string{}
	}
	return incomplete, shown, findings
}

var _ = store.Write
