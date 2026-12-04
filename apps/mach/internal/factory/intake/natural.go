package intake

import (
	"strconv"
	"strings"
)

// naturalCompare orders names with their numbers as numbers: 2 before 10, LOCAL-002 before LOCAL-010.
func naturalCompare(a, b string) int {
	chunks := func(s string) []string {
		var out []string
		at := 0
		for _, i := range naturalRE.FindAllStringIndex(s, -1) {
			out = append(out, s[at:i[0]], s[i[0]:i[1]])
			at = i[1]
		}
		return append(out, s[at:])
	}
	ca, cb := chunks(a), chunks(b)
	for i := 0; i < len(ca) && i < len(cb); i++ {
		if i%2 == 1 {
			x, _ := strconv.Atoi(ca[i])
			y, _ := strconv.Atoi(cb[i])
			if x != y {
				return x - y
			}
		}
		if c := strings.Compare(ca[i], cb[i]); c != 0 {
			return c
		}
	}
	return len(ca) - len(cb)
}
