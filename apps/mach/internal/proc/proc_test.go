package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	ctx := context.Background()
	res, err := Run(ctx, Cmd{Argv: []string{"sh", "-c", "echo out; echo err >&2; exit 3"}})
	if err != nil || res.Code != 3 || res.Stdout != "out\n" || res.Stderr != "err\n" || res.OK() {
		t.Fatal(res, err)
	}
	var missing *NotFound
	if _, err := Run(ctx, Cmd{Argv: []string{"mach-no-such-program"}}); !errors.As(err, &missing) {
		t.Fatalf("a program that is not installed: %v", err)
	}
	res, _ = Run(ctx, Cmd{Argv: []string{"sh", "-c", `printf 'a\377b'`}})
	if res.Stdout != "a�b" {
		t.Fatalf("%q", res.Stdout)
	}
	res, _ = Run(ctx, Cmd{Argv: []string{"sh", "-c", `printf 'a\377b'; printf '\377' >&2`}, Bytes: true})
	if res.Stdout != "a\xffb" || res.Stderr != "�" {
		t.Fatalf("output's bytes kept, errors as text: %q %q", res.Stdout, res.Stderr)
	}
	res, _ = Run(ctx, Cmd{Argv: []string{"sh", "-c", "cat; echo $MACH_X"}, Stdin: strings.NewReader("in "), Env: Env("MACH_X=1")})
	if res.Stdout != "in 1\n" {
		t.Fatalf("%q", res.Stdout)
	}
}

// A run past its limit ends with 124, and what the program started dies with it.
func TestTheLimitKillsTheWholeGroup(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "still-alive")
	began := time.Now()
	res, err := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "(sleep 1; touch " + mark + ") & sleep 30"}, Timeout: 200 * time.Millisecond})
	if err != nil || !res.TimedOut || res.Code != 124 {
		t.Fatal(res, err)
	}
	if time.Since(began) > 10*time.Second {
		t.Fatal("the run was not cut short")
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a child of the killed program lived on")
	}
}

func TestSplitAndQuote(t *testing.T) {
	for line, want := range map[string][]string{
		`npm test`:                   {"npm", "test"},
		`  go   test ./...  `:        {"go", "test", "./..."},
		`sh -c 'make "all" && x'`:    {"sh", "-c", `make "all" && x`},
		`echo "a \"b\" $c" d\ e ''`:  {"echo", `a "b" $c`, "d e", ""},
		`python3 -m pytest "my dir"`: {"python3", "-m", "pytest", "my dir"},
		``:                           nil,
	} {
		got, err := Split(line)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q %v", line, got, err)
		}
	}
	for _, bad := range []string{`a 'b`, `a "b`, `a \`} {
		if _, err := Split(bad); err == nil {
			t.Errorf("%q was split", bad)
		}
	}
	for _, word := range []string{"plain-word_1./x", "two words", "it's", "", `a"b$c`} {
		if got, err := Split(Quote(word)); err != nil || len(got) != 1 || got[0] != word {
			t.Errorf("%q quoted as %q read back as %q", word, Quote(word), got)
		}
	}
}
