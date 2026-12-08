package build

import (
	"os"
	"slices"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/station/build/brief"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/pysource"
	"mach/internal/station/build/suite"
)

// open reads a ticket's build for a command, its lanes told to say when one finishes.
func (s *station) open(c *cli.Call, id string) (*core.Build, error) {
	b, err := core.Open(c, id)
	if err != nil {
		return nil, err
	}
	lanework.Wire(b)
	return b, nil
}

// suite is the tests of a build, with what the suite package takes from the rest of the station.
func (s *station) suite(b *core.Build) *suite.Suite { return suite.New(b, SuiteHooks()) }

// SuiteHooks are what the suite package takes from the rest of the build station: the Python test reader and the
// ticket's own files.
func SuiteHooks() suite.Hooks {
	return suite.Hooks{TestsIn: testsIn, TicketFiles: checks.TicketFiles}
}

// laneHooks are what the lanes' work takes from the rest of the build station.
func laneHooks() lanework.Hooks {
	return lanework.Hooks{Suite: SuiteHooks(),
		SpecExcerpt: func(b *core.Build, ids []string) any { return brief.SpecExcerpt(b, ids) },
		BriefPath:   brief.Path,
		ADRsForTask: func(b *core.Build, t *core.Task) any { return brief.ForTask(b, t) },
		ExpectedRed: joinedRedAsExpected}
}

// mainHooks are what resolve-main takes from the rest of the build station: the whole suite run on the resolved merge,
// with the whole suite's time limit.
func (s *station) mainHooks() mainline.Hooks {
	return mainline.Hooks{RunSuite: func(b *core.Build, command string) (*core.Result, error) {
		return b.RunCommand(command, seconds(s.suite(b).SuiteLimit()), "")
	}}
}

// testsIn is the Python test reader in the shape the suite package takes: each test and its fingerprint.
func testsIn(source string) (map[string]string, bool) {
	tests := pysource.TestsIn(source)
	if tests == nil {
		return nil, false
	}
	return tests.Fingerprint, true
}

// lines joins the non-empty lines.
func lines(items ...string) string {
	var out []string
	for _, s := range items {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n")
}

func head[T any](items []T, n int) []T { return items[:min(n, len(items))] }

func sortedSet(items []string) []string {
	out := slices.Clone(items)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{}
	}
	return out
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func spaced(s string) string {
	if s == "" {
		return ""
	}
	return " " + s
}

func short10(s string) string { return s[:min(10, len(s))] }

func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func seconds(n int) time.Duration { return time.Duration(n) * time.Second }
