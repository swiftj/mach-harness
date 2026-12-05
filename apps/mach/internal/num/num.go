// Package num rounds numbers that a person or the Factory Floor sees.
//
// Every number MACH records or shows is rounded as MACH 0.38.1 did (Python's round) and as the Factory Floor's host
// does (apps/observer, metrics.RoundObserve): to the nearest decimal of the value as it is held, a tie going to the
// even digit. So 0.5625 to three places is 0.562 in the record, in the answer and on the Floor, and 2.5 seconds reads
// "2 s". math.Round (a tie away from zero) is not used for these.
package num

import (
	"math"
	"strconv"
)

// Round is v to the given number of decimal places, a tie to even.
func Round(v float64, places int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'f', places, 64), 64)
	if err != nil {
		return v
	}
	return r
}

// Whole is v to the nearest whole number, a tie to even.
func Whole(v float64) int { return int(math.RoundToEven(v)) }
