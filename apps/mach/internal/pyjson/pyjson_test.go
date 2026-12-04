package pyjson

import (
	"os/exec"
	"testing"
)

// The cases are written by Python itself, so the comparison is with the real json module.
func python(t *testing.T, code string) string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", code).Output()
	if err != nil {
		t.Skipf("python3 is not here: %v", err)
	}
	return string(out)
}

const doc = `{"b": 1, "a": [1.0, 0.1, 1e16, 1.5e-07, 123456789.125, -0.0, true, null, "é\u2028\t\"x\\", "😀"], "n": {}, "l": [], "z": {"k": [{"d": 2}]}}`

func TestPrettyIsPythons(t *testing.T) {
	v, err := Loads([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		opts Options
		code string
	}{
		{Options{Indent: 2}, "indent=2, ensure_ascii=False"},
		{Options{Indent: -1, EnsureASCII: true}, ""},
		{Options{Indent: -1}, "ensure_ascii=False"},
		{Options{Indent: 2, EnsureASCII: true, SortKeys: true}, "indent=2, sort_keys=True"},
	} {
		want := python(t, "import json,sys; sys.stdout.reconfigure(encoding='utf-8'); sys.stdout.write(json.dumps(json.loads(r'''"+doc+"'''), "+c.code+"))")
		if got := DumpsWith(v, c.opts); got != want {
			t.Errorf("%s:\n got %s\nwant %s", c.code, got, want)
		}
	}
}

func TestOrderAndWholeNumbers(t *testing.T) {
	m := M("z", 1, "a", 2.0, "list", []string{"x"})
	m.Set("z", 3)
	if got := Dumps(m); got != `{"z": 3, "a": 2.0, "list": ["x"]}` {
		t.Fatal(got)
	}
	if m.Pop("a") != 2.0 || Dumps(m) != `{"z": 3, "list": ["x"]}` {
		t.Fatal(Dumps(m))
	}
}
