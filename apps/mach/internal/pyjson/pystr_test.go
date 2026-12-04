package pyjson

import (
	"strings"
	"testing"
)

const strDoc = `[null, true, false, 0, -12, 1.0, 0.1, 1e16, 1e-05, -0.0, "plain", "it's", "both ' and \"", "tab\tnl\ncr\r\\", "\u0000\u001f\u007f\u0085 é​ 中😀", [], {}, [1, "x", [null]], {"a": {"b'": [true, 2.5]}, "": "é"}]`

func TestPyStrIsPythons(t *testing.T) {
	v, err := Loads([]byte(strDoc))
	if err != nil {
		t.Fatal(err)
	}
	want := python(t, "import json,sys; sys.stdout.reconfigure(encoding='utf-8')\nfor x in json.loads(r'''"+strDoc+"'''): sys.stdout.write(str(x) + '\\x1e')")
	var got strings.Builder
	for _, x := range v.([]any) {
		got.WriteString(PyStr(x) + "\x1e")
	}
	if got.String() != want {
		t.Errorf("\n got %q\nwant %q", got.String(), want)
	}
}

func TestCompactIsPythons(t *testing.T) {
	v, err := Loads([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := python(t, "import json,sys; sys.stdout.reconfigure(encoding='utf-8'); sys.stdout.write(json.dumps(json.loads(r'''"+doc+"'''), ensure_ascii=False, separators=(',', ':')))")
	if got := DumpsWith(v, Options{Indent: -1, Compact: true}); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}
