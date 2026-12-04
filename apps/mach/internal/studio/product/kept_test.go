package product

import (
	"bytes"
	"encoding/json/v2"
	"testing"

	"mach/internal/store"
)

type keptInner struct {
	N    int        `json:"n"`
	Rest store.Rest `json:"-"`
}

type keptRecord struct {
	A    Kept[string]    `json:"a,omitzero"`
	B    Kept[int]       `json:"b,omitzero"`
	C    Kept[string]    `json:"c,omitzero"`
	D    Kept[keptInner] `json:"d,omitzero"`
	Rest store.Rest      `json:"-"`
}

// A Kept member is written back as it was read: null as null, a value as itself, a missing key as no key; a Rest
// inside its value survives too.
func TestKeptRoundTrip(t *testing.T) {
	in := []byte(`{"a":null,"b":3,"d":{"n":1,"later":true},"z":1}`)
	var r keptRecord
	if err := store.Unmarshal(in, &r); err != nil {
		t.Fatal(err)
	}
	if !r.A.There() || r.A.Ptr() != nil || r.B.Value() != 3 || r.C.There() || r.D.Value().N != 1 {
		t.Fatalf("read %+v", r)
	}
	out, err := store.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var before, after any
	if err := json.Unmarshal(in, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &after); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(before, json.Deterministic(true))
	a, _ := json.Marshal(after, json.Deterministic(true))
	if !bytes.Equal(a, b) {
		t.Errorf("written %s, read %s", a, b)
	}
	r.A, r.B, r.C = KeepValue("x"), Drop[int](), Keep[string](nil)
	out, _ = store.Marshal(r)
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["b"]; ok || got["a"] != "x" {
		t.Errorf("written %s", out)
	}
	if v, ok := got["c"]; !ok || v != nil {
		t.Errorf("c: written %s", out)
	}
}
