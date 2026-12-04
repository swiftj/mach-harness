package tree

import (
	"testing"

	"mach/internal/testkit"
)

func TestVersion(t *testing.T) {
	p := testkit.New(t)
	p.Root = Root("0.50.0")
	var v Version
	p.Mach("version").OK().Into(&v)
	if v.Version != "0.50.0" {
		t.Fatal(v)
	}
}
