package scan

// log2 as Python's math.log2 gives it: the C library's log2, which is nearly always correctly rounded. Go's
// math.Log2 is often an ulp away, enough to change entropy's last digit, so log2 is worked out here in double-double
// arithmetic (about 32 significant digits) and rounded once. Where the C library itself is an ulp off (about 1 value
// in 2000 on macOS), this is one ulp from Python; entropy only meets a threshold (3.2), so that could show only for a value whose entropy is within an ulp of it.

import (
	"math"
	"math/big"
)

type dd struct{ hi, lo float64 }

func twoSum(a, b float64) dd {
	s := a + b
	bb := s - a
	return dd{s, (a - (s - bb)) + (b - bb)}
}

func quickTwoSum(a, b float64) dd {
	s := a + b
	return dd{s, b - (s - a)}
}

func ddAdd(a, b dd) dd {
	s := twoSum(a.hi, b.hi)
	t := twoSum(a.lo, b.lo)
	s.lo += t.hi
	s = quickTwoSum(s.hi, s.lo)
	s.lo += t.lo
	return quickTwoSum(s.hi, s.lo)
}

func ddMul(a, b dd) dd {
	p := float64(a.hi * b.hi) // float64(): rounded here, never fused into a later add (Go fuses x*y+z on arm64)
	e := math.FMA(a.hi, b.hi, -p)
	e += float64(a.hi*b.lo) + float64(a.lo*b.hi)
	return quickTwoSum(p, e)
}

func ddDiv(a, b dd) dd {
	q1 := a.hi / b.hi
	r := ddAdd(a, ddMul(b, dd{-q1, 0}))
	q2 := r.hi / b.hi
	r = ddAdd(r, ddMul(b, dd{-q2, 0}))
	q3 := r.hi / b.hi
	q := quickTwoSum(q1, q2)
	return ddAdd(q, dd{q3, 0})
}

// log2e is log2(e) as a double-double.
var log2e = func() dd {
	f, _, _ := big.ParseFloat("1.442695040888963407359924681001892137426645954152985934135449406931", 10, 256, big.ToNearestEven)
	hi, _ := f.Float64()
	rest := new(big.Float).SetPrec(256).Sub(f, new(big.Float).SetFloat64(hi))
	lo, _ := rest.Float64()
	return dd{hi, lo}
}()

// log2 of a positive finite x.
func log2(x float64) float64 {
	if x <= 0 || math.IsInf(x, 0) || math.IsNaN(x) {
		return math.Log2(x)
	}
	frac, exp := math.Frexp(x) // x = frac * 2**exp, frac in [0.5, 1)
	if frac == 0.5 {
		return float64(exp - 1)
	}
	if frac < math.Sqrt2/2 {
		frac *= 2
		exp--
	}
	// ln(frac) = 2 atanh(s), s = (frac-1)/(frac+1), |s| < 0.172
	num := dd{frac - 1, 0} // exact: frac is within a factor of two of 1
	den := twoSum(frac, 1)
	s := ddDiv(num, den)
	s2 := ddMul(s, s)
	term, sum := s, s
	for k := 3.0; k <= 61; k += 2 {
		term = ddMul(term, s2)
		sum = ddAdd(sum, ddDiv(term, dd{k, 0}))
	}
	ln := ddMul(sum, dd{2, 0})
	r := ddAdd(ddMul(ln, log2e), dd{float64(exp), 0})
	return r.hi + r.lo
}
