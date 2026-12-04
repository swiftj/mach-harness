package normalize

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mach/observer/internal/testkit"
)

// The stream fixtures (apps/observer/testdata/execution-streams) were cut from real Claude Code runs. These checks
// hold each one to what its README promises: no path, home folder, credential, address, real identifier or long
// text survived the sanitizing.

const fixtureMaxText = 48 // no string in a fixture is longer than this, keys excepted

var (
	fixtureAbsolutePath = regexp.MustCompile(`(^|[\s"'=(:,])(/|~/|[A-Za-z]:\\)[A-Za-z0-9._-]`)
	fixtureHome         = regexp.MustCompile(`(?i)/Users/|/home/|/private/|/var/folders/|/tmp/|\\Users\\`)
	fixtureTokenLike    = regexp.MustCompile(`(^|[^A-Za-z0-9])sk-[A-Za-z0-9_-]{8,}|sk-ant-|(^|[^A-Za-z0-9])gh[pousr]_[A-Za-z0-9]{8,}|` +
		`AKIA[0-9A-Z]{12}|xox[abpr]-|Bearer\s|-----BEGIN|[A-Za-z0-9+/_-]{32,}={0,2}`)
	fixtureEmail    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	fixtureToolID   = regexp.MustCompile(`^(toolu|msg|req)_`)
	fixtureFakeID   = regexp.MustCompile(`^(toolu|msg|req)_FAKE[0-9]+$`)
	fixtureUUID     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	fixtureKeyShape = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
)

// fixtureStrings calls each for every (key, string) in a record; each key is also a string of its own, as "<key>".
func fixtureStrings(v any, key string, each func(key, text string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			each("<key>", k)
			fixtureStrings(val, k, each)
		}
	case []any:
		for _, item := range x {
			fixtureStrings(item, key, each)
		}
	case string:
		each(key, x)
	}
}

func TestTheStreamFixturesHoldNothingPrivate(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(testkit.RepoRoot(), "apps", "observer", "testdata", "execution-streams", "*.jsonl"))
	if len(files) == 0 {
		t.Fatal("no stream fixtures found")
	}
	for _, path := range files {
		name := filepath.Base(path)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if fixtureHome.Match(raw) {
			t.Errorf("%s names a home or temporary folder", name)
		}
		for i, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var record any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("%s:%d: %v", name, i+1, err)
			}
			fixtureStrings(record, "", func(key, text string) {
				at := func(what string) { t.Errorf("%s:%d: %s in %q", name, i+1, what, key) }
				if fixtureAbsolutePath.MatchString(text) {
					at("an absolute path")
				}
				if fixtureToolID.MatchString(text) && !fixtureFakeID.MatchString(text) {
					at("a real identifier")
				}
				if fixtureUUID.MatchString(text) {
					if !strings.HasPrefix(text, "00000000-0000-4000-8000-") {
						at("a real UUID")
					}
					return // UUIDs are re-mapped fakes
				}
				if key == "<key>" {
					if !fixtureKeyShape.MatchString(text) && fixtureTokenLike.MatchString(text) {
						at("a token-like key")
					}
					return // a schema key such as cacheCreationEphemeral5mInputTokens
				}
				if fixtureTokenLike.MatchString(text) {
					at("token-like text")
				}
				if fixtureEmail.MatchString(text) {
					at("an e-mail address")
				}
				if len([]rune(text)) > fixtureMaxText {
					at("long text")
				}
			})
		}
	}
}
