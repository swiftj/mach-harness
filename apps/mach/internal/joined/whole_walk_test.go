package joined_test

import (
	"strings"
	"testing"

	"mach/internal/answer"
	"mach/internal/testkit"
)

// Every read-only command of the Factory, with --json, on every 0.38.1 fixture: none ends as a fault (exit 3) or a usage
// error (exit 2), none is refused where 0.38.1 answers, and none changes a file of the project: the walk found none
// that writes even a cache under .factory/local.
func TestWholeWalkOfTheFactorysReadsOnEveryFixture(t *testing.T) {
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, m, notices := f1Fixture(t, name)
			ticket := "2" // waiting-on-dependency: the one ticket with a folder
			if ids := tickets(t, p); len(ids) > 0 {
				ticket = ids[0]
			}
			commands := [][]string{
				{"status"}, {"next", ticket}, {"where"}, {"preflight"}, {"schedule", ticket}, {"current"},
				{"product", "status"}, {"product", "plan"}, {"decide"}, {"explain", ticket}, {"factory", "status"}, {"notify", "status"},
				{"adr", "list"}, {"adr", "overview"}, {"policy", "list"}, {"help"}, {"doctor", "--quick", "--no-models"},
				{"release", "status"}, {"eval", "status"}, {"bands"}, {"requests", "monitor", "--dry-run"}, {"product", "events"},
			}
			// The refusals 0.38.1 gives on these projects too:
			refusedAsIn0381 := map[string]string{
				// The fixtures have no MACH install in .claude; 0.38.1's evals.py describe raised EvalError ("MACH's files
				// in .claude cannot be read as the run's plugin") for a project install it could not read.
				"eval status": "eval-refused",
				// The fixtures' ticket provider is local or names no monitoring account; 0.38.1's monitor gave its problem
				// with exit 1 (CALLERS.md row 101).
				"requests monitor --dry-run": "monitoring-not-read",
			}
			before := f1Files(t, p.Dir)
			ended := map[int]int{}
			for _, argv := range commands {
				r := p.Mach(argv...)
				ended[r.Code]++
				switch {
				case r.Code == answer.Fault || r.Code == answer.Usage:
					t.Errorf("mach %s ended with %d\nstdout: %s\nstderr: %s", strings.Join(argv, " "), r.Code, r.Stdout, r.Stderr)
				case r.Code == answer.Refused:
					var got struct {
						Refused struct {
							Code string `json:"code"`
						} `json:"refused"`
					}
					r.Into(&got)
					if want, ok := refusedAsIn0381[strings.Join(argv, " ")]; !ok || got.Refused.Code != want {
						t.Errorf("mach %s refused, where 0.38.1 answers: %s", strings.Join(argv, " "), r.Stdout)
					}
				}
			}
			if changed := f1Changed(before, f1Files(t, p.Dir)); len(changed) > 0 {
				t.Errorf("the reads changed %v", changed)
			}
			if len(m.launched) != 0 || notices.sent() != 0 {
				t.Errorf("a read launched %v and sent %d notices", m.launched, notices.sent())
			}
			t.Logf("%d commands: %d answered, %d refused", len(commands), ended[answer.Done], ended[answer.Refused])
		})
	}
}
