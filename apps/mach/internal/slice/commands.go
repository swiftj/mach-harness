package slice

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"mach/internal/cli"
	"mach/internal/policies"
	"mach/internal/refusal"
)

// Commands are the area `mach slice`:
//
//	mach slice check <spec> [--ready] [--export] [--registry <dir>]... [--principles <file>] [--shipped <file>] [--policies <file>]
func Commands() []*cli.Command {
	return []*cli.Command{{Name: "slice", Summary: "slice specifications", Sub: []*cli.Command{{
		Name:      "check",
		Summary:   "check a slice spec against the template and its grammar; refused under slice-invalid while it has errors",
		Args:      "<spec>",
		NoProject: true,
		Flags: func(fs *flag.FlagSet) any {
			f := &checkFlags{}
			fs.BoolVar(&f.ready, "ready", false, "also refuse while open questions remain, to confirm the spec is ready for engineering")
			fs.BoolVar(&f.export, "export", false, "answer with the spec as read, every decision rule expanded into test cases")
			fs.Var(&f.registries, "registry", "another specs/slices folder sharing this ID space (repeatable), checked for duplicate and reserved IDs")
			fs.StringVar(&f.principles, "principles", "", "the project's product principles (a principles.json); every active one must then be answered")
			fs.StringVar(&f.shipped, "shipped", "", "the shipped rules (`mach current --json` or its rules list); the effects section is then required")
			fs.StringVar(&f.policies, "policies", "", "the project's policy packs as listed in JSON; every active pack that applies must then be answered")
			return f
		},
		Run: runCheck,
	}}}}
}

type checkFlags struct {
	ready, export                 bool
	registries                    cli.List
	principles, shipped, policies string
}

// Check is the answer of `mach slice check`.
type Check struct {
	Spec     string    `json:"spec"`
	Status   string    `json:"status"` // "passed", or "ready" with --ready
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	Findings []Finding `json:"findings"`
	Model    *Model    `json:"model,omitzero"` // with --export
}

// Words are the findings one per line, then the outcome.
func (c Check) Words() string {
	var b strings.Builder
	for _, f := range c.Findings {
		b.WriteString(describe(c.Spec, f) + "\n")
	}
	fmt.Fprintf(&b, "%s: %d error(s), %d warning(s)", strings.ToUpper(c.Status), c.Errors, c.Warnings)
	return b.String()
}

func describe(spec string, f Finding) string {
	where := spec
	if f.Line != 0 {
		where = fmt.Sprintf("%s:%d", spec, f.Line)
	}
	return fmt.Sprintf("%s: %s: %s [%s]", where, f.Severity, f.Message, f.Rule)
}

func runCheck(c *cli.Call) (any, error) {
	f := c.Flags.(*checkFlags)
	if len(c.Args) != 1 {
		return nil, cli.Usagef("name one spec, such as specs/slices/SLICE-001-short-name.md")
	}
	path := from(c, c.Args[0])
	text, err := readText(path)
	if err != nil {
		return nil, refusal.Newf("spec-unreadable", "%s cannot be read: %v.", c.Args[0], err).Then("Check the path and that the file is UTF-8 text.")
	}
	o := Options{Ready: f.ready}
	if f.principles != "" {
		data, err := os.ReadFile(from(c, f.principles))
		if err == nil {
			o.Principles, err = ReadPrinciples(data)
		}
		if err != nil {
			return nil, refusal.Newf("principles-unreadable", "%s cannot be read as the principles: %v.", f.principles, err).
				Then("Give the project's principles.json, as Product Studio publishes it.")
		}
	}
	if f.shipped != "" {
		data, err := os.ReadFile(from(c, f.shipped))
		if err == nil {
			o.Shipped, err = ReadShipped(data)
		}
		if err != nil {
			return nil, refusal.Newf("shipped-unreadable", "%s cannot be read as the shipped rules: %v.", f.shipped, err).
				Then("Give the output of `mach current --json`, or its rules list.")
		}
	}
	if f.policies != "" {
		packs, err := policies.LoadPacks(from(c, f.policies))
		if err != nil {
			return nil, refusal.Newf("policies-unreadable", "%s cannot be read as the policy packs: %v.", f.policies, err).
				Then("Give the policy packs as MACH lists them in JSON.")
		}
		o.Policies = packs
	}
	registries := make([]string, len(f.registries))
	for i, dir := range f.registries {
		registries[i] = from(c, dir)
	}
	o.Others = SiblingSpecs(path, registries)
	findings, model := Analyze(text, filepath.Base(path), o)
	errs := Errors(findings)
	check := Check{Spec: c.Args[0], Status: "passed", Errors: errs, Warnings: len(findings) - errs, Findings: findings}
	if f.ready {
		check.Status = "ready"
	}
	if errs > 0 {
		// Exit 1 says the spec is not valid; the message carries every finding with its rule code.
		lines := []string{fmt.Sprintf("%s has %d error(s) and %d warning(s):", c.Args[0], errs, len(findings)-errs)}
		for _, f := range findings {
			lines = append(lines, describe(c.Args[0], f))
		}
		return nil, refusal.New("slice-invalid", strings.Join(lines, "\n")).Then("Fix each error in the spec, then check it again.")
	}
	if f.export {
		check.Model = model
	}
	return check, nil
}

// from is a path given on the command line, read from the folder the command was run in.
func from(c *cli.Call, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(c.Dir, path)
}

// readText is a spec's text: UTF-8, a leading byte order mark dropped.
func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return "", fmt.Errorf("it is not UTF-8 text")
	}
	return string(data), nil
}

// SiblingSpecs reads the other specs beside spec and in each registry folder (other specs/slices folders sharing the
// same ID space: the project's own and other tickets'). A file name seen first wins, because a ticket's working copy
// repeats every spec already on the main branch. A spec that cannot be read is listed with no text.
func SiblingSpecs(spec string, registries []string) map[string]string {
	others := map[string]string{}
	for _, folder := range append([]string{filepath.Dir(spec)}, registries...) {
		paths, _ := filepath.Glob(filepath.Join(folder, "SLICE-*.md"))
		sort.Strings(paths)
		for _, p := range paths {
			name := filepath.Base(p)
			if _, seen := others[name]; seen || name == filepath.Base(spec) {
				continue
			}
			text, err := readText(p)
			if err != nil {
				text = ""
			}
			others[name] = text
		}
	}
	return others
}
