package build

// difflib.get_close_matches(word, possibilities, n=1, cutoff=0.6), which argparse 3.15 uses to suggest a choice: the
// SequenceMatcher ratios ported for strings shorter than 200 characters (no junk, no popular characters).

import "sort"

func closeMatches(word string, possibilities []string) string {
	b := []rune(word)
	best, bestScore, found := "", 0.0, false
	for _, x := range possibilities {
		a := []rune(x)
		total := len(a) + len(b)
		ratio := func(matches int) float64 {
			if total == 0 {
				return 1.0
			}
			return 2.0 * float64(matches) / float64(total)
		}
		if ratio(min(len(a), len(b))) < 0.6 || ratio(quickMatches(a, b)) < 0.6 {
			continue
		}
		score := ratio(matchingSize(a, b))
		if score < 0.6 {
			continue
		}
		// heapq.nlargest(1) of (score, x): the highest score, then the greatest string
		if !found || score > bestScore || (score == bestScore && x > best) {
			best, bestScore, found = x, score, true
		}
	}
	return best
}

func quickMatches(a, b []rune) int {
	avail := map[rune]int{}
	for _, r := range b {
		avail[r]++
	}
	matches := 0
	for _, r := range a {
		if avail[r] > 0 {
			matches++
		}
		avail[r]--
	}
	return matches
}

// matchingSize is the sum of the sizes of get_matching_blocks().
func matchingSize(a, b []rune) int {
	b2j := map[rune][]int{}
	for j, r := range b {
		b2j[r] = append(b2j[r], j)
	}
	longest := func(alo, ahi, blo, bhi int) (int, int, int) {
		besti, bestj, bestsize := alo, blo, 0
		j2len := map[int]int{}
		for i := alo; i < ahi; i++ {
			next := map[int]int{}
			for _, j := range b2j[a[i]] {
				if j < blo {
					continue
				}
				if j >= bhi {
					break
				}
				k := j2len[j-1] + 1
				next[j] = k
				if k > bestsize {
					besti, bestj, bestsize = i-k+1, j-k+1, k
				}
			}
			j2len = next
		}
		for besti > alo && bestj > blo && a[besti-1] == b[bestj-1] {
			besti, bestj, bestsize = besti-1, bestj-1, bestsize+1
		}
		for besti+bestsize < ahi && bestj+bestsize < bhi && a[besti+bestsize] == b[bestj+bestsize] {
			bestsize++
		}
		return besti, bestj, bestsize
	}
	type span struct{ alo, ahi, blo, bhi int }
	queue := []span{{0, len(a), 0, len(b)}}
	var sizes []int
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		i, j, k := longest(s.alo, s.ahi, s.blo, s.bhi)
		if k > 0 {
			sizes = append(sizes, k)
			if s.alo < i && s.blo < j {
				queue = append(queue, span{s.alo, i, s.blo, j})
			}
			if i+k < s.ahi && j+k < s.bhi {
				queue = append(queue, span{i + k, s.ahi, j + k, s.bhi})
			}
		}
	}
	sort.Ints(sizes)
	total := 0
	for _, k := range sizes {
		total += k
	}
	return total
}
