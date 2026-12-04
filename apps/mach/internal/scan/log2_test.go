package scan

import (
	"math"
	"testing"
)

// log2 against Python's math.log2 on every count/length a value up to 400 characters long can give. Python's is the
// C library's log2, which on macOS is not always correctly rounded (about 1 value in 2000 is one ulp off the true
// value); log2 here is correctly rounded, so those few may differ by that one ulp, and by no more.
func TestLog2AsPython(t *testing.T) {
	var xs []float64
	for n := 1; n <= 400; n++ {
		for c := 1; c <= n; c++ {
			xs = append(xs, float64(c)/float64(n))
		}
	}
	var want []float64
	python(t, "import math\njson.dump([math.log2(x) for x in json.load(sys.stdin)], sys.stdout)", xs, &want)
	off := 0
	for i, x := range xs {
		got := log2(x)
		if got != want[i] {
			off++
			if got != math.Nextafter(want[i], math.Inf(1)) && got != math.Nextafter(want[i], math.Inf(-1)) {
				t.Errorf("log2(%v): %v, Python %v: more than one ulp apart", x, got, want[i])
			}
		}
	}
	if off*500 > len(xs) {
		t.Errorf("log2 differs from Python's by an ulp for %d of %d values", off, len(xs))
	}
	t.Logf("log2 is one ulp from Python's for %d of %d values", off, len(xs))
}
