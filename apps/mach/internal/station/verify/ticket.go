package verify

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// vt is one verification of one ticket, for the length of a command: the ticket's record, its settings, the spec,
// the build's report and results.json as they stand.
type vt struct {
	c     *cli.Call
	n     *Needs
	t     *work.Ticket
	cell  *work.Cell
	cfg   *config.Config
	set   settings
	res   *Results
	spec  specFile
	build buildReport
	work  string
	env   *commandenv.Env

	tags        map[string]string
	named       map[string]bool
	tagFindings *[]string
	targetsMemo []Target
}

// specFile is the part of spec.json the station reads.
type specFile struct {
	Scenarios []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Steps []Step `json:"steps"`
	} `json:"scenarios"`
	DecisionMatrix *struct {
		Rules []struct {
			ID              string         `json:"id"`
			Conditions      jsontext.Value `json:"conditions"`
			ExpectedOutcome jsontext.Value `json:"expected_outcome"`
			SideEffects     jsontext.Value `json:"side_effects"`
		} `json:"rules"`
	} `json:"decision_matrix"`
}

// buildReport is the part of the build station's build-report.json the station reads. Never written here.
type buildReport struct {
	Status     string `json:"status"`
	Head       string `json:"head"`
	Baseline   string `json:"baseline"`
	ReviewLoop int    `json:"review_loop"`
	FinishedAt string `json:"finished_at"`
	Tests      struct {
		Command string   `json:"command"`
		Passed  *bool    `json:"passed"`
		RanOn   string   `json:"ran_on"`
		Scope   *string  `json:"scope"`
		Log     string   `json:"log"`
		Seconds *float64 `json:"seconds"`
	} `json:"tests"`
	TestFiles              []string       `json:"test_files"`
	TestFileCommand        string         `json:"test_file_command"`
	Deviations             jsontext.Value `json:"deviations"`
	TestsPassingOnFirstRun jsontext.Value `json:"tests_passing_on_first_run"`
	found                  bool
}

// open reads a ticket for a verify command. A ticket MACH has not started is refused under no-cell.
func open(c *cli.Call, n *Needs, id string) (*vt, error) {
	t, err := work.Find(c, id)
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	v := &vt{c: c, n: n, t: t, cell: cell, cfg: cfg, set: readSettings(cfg), work: t.Work(cell)}
	if v.res, _, err = ReadResults(t); err != nil {
		v.res = &Results{} // 0.38.1 read an unreadable results.json as none
	}
	if v.res.Records == nil {
		v.res.Records = map[string]Record{}
	}
	readJSON(t.Path("spec.json"), &v.spec)
	v.build.found = readJSON(t.Path("build-report.json"), &v.build)
	v.env = commandenv.New(t.Project, c.Environ, c.Now)
	return v, nil
}

// readJSON reads a record another station wrote, as 0.38.1 did: what cannot be read is nothing.
func readJSON(path string, v any) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(data, v) == nil
}

func (v *vt) now() string      { return store.Stamp(v.c.Now()) }
func (v *vt) evidence() string { return v.t.Path("evidence") }
func (v *vt) ev(name ...string) string {
	return filepath.Join(append([]string{v.evidence()}, name...)...)
}
func (v *vt) checkDir(id string) string { return v.ev(checksDir, id) }
func (v *vt) appType() string           { return work.Val(v.cell.AppType) }

func (v *vt) head() string { return gitx.At(v.work).Head(v.c) }

func (v *vt) save() error { return store.Write(v.ev(ResultsFile), v.res) }

// requireStarted refuses a command when verification has not started for this build.
func (v *vt) requireStarted() error {
	if v.res.StartedAt == "" || v.res.Head != v.head() {
		return refusal.Newf("not-started", "Verification has not started for this build of %s.", v.t.ID).
			Then("Run: mach verify start " + v.t.ID)
	}
	return nil
}

// setCell changes cell.json's stage and verification.
func (v *vt) setCell(stage work.Stage, verification string) error {
	cell, err := v.t.Update(func(c *work.Cell) error {
		c.Stage = stage
		c.Verification = work.VerifiedAs(verification)
		return nil
	})
	if err == nil {
		v.cell = cell
	}
	return err
}

func sha(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))
}

func isFile(path string) bool { st, err := os.Stat(path); return err == nil && st.Mode().IsRegular() }
func isDir(path string) bool  { st, err := os.Stat(path); return err == nil && st.IsDir() }

// fsNow is the file system's own clock, read by writing a file: evidence is judged fresh by its file times, so the
// start of a run is taken from the same clock, never the command's.
func fsNow(dir string) float64 {
	f, err := os.CreateTemp(dir, ".mach-clock-*")
	if err != nil {
		return float64(time.Now().UnixNano()) / 1e9
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)
	st, err := os.Stat(name)
	if err != nil {
		return float64(time.Now().UnixNano()) / 1e9
	}
	return float64(st.ModTime().UnixNano()) / 1e9
}

// evidenceFiles is every file of this run's evidence, relative to the evidence folder: not an earlier run's
// (previous-<n>/) and not hidden.
func (v *vt) evidenceFiles() []string {
	var out []string
	root := v.evidence()
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && strings.HasPrefix(strings.Split(rel, "/")[0], "previous-") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasPrefix(d.Name(), ".") && d.Type().IsRegular() {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// checkFolderFiles is every file in evidence/checks/<ID>/, relative to the evidence folder: that check's own evidence.
func (v *vt) checkFolderFiles(id string) []string {
	var out []string
	root := v.evidence()
	filepath.WalkDir(v.checkDir(id), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

// testCommand is the project's test command: the build's, else the settings'.
func (v *vt) testCommand() string {
	if strings.TrimSpace(v.build.Tests.Command) != "" {
		return v.build.Tests.Command
	}
	if cmd, ok := v.cfg.Build.Commands["test"]; ok {
		return cmd
	}
	if cmds := auditCommands(v.cfg); cmds["test"] != "" {
		return cmds["test"]
	}
	return ""
}

func auditCommands(cfg *config.Config) map[string]string {
	out := map[string]string{}
	raw, ok := cfg.Audit.Rest["commands"]
	if !ok {
		return out
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for k, val := range m {
			if s, ok := val.(string); ok {
				out[k] = s
			}
		}
	}
	return out
}

func words(format string, args ...any) string { return fmt.Sprintf(format, args...) }
