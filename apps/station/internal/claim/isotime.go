package claim

import (
	"time"
)

// FromISOFormat is Python 3.11+'s datetime.fromisoformat(s), ported from CPython's _pydatetime (and
// checked against the C module by the tests), followed by what every caller here does with the result:
// a naive time is taken as UTC (`moment if moment.tzinfo else moment.replace(tzinfo=timezone.utc)`).
// The time returned is that instant, in UTC; ok is false where Python raises ValueError.
func FromISOFormat(s string) (moment time.Time, ok bool) {
	r := []rune(s)
	if len(r) < 7 {
		return time.Time{}, false
	}
	sep, ok := isoSeparator(r)
	if !ok {
		return time.Time{}, false
	}
	dstr := r[:min(sep, len(r))]
	var tstr []rune
	if sep+1 < len(r) {
		tstr = r[sep+1:]
	} else if sep < len(r) {
		return time.Time{}, false // the C module refuses a separator with no time after it ("2026-12-04T")
	}
	year, month, day, ok := isoDate(dstr)
	if !ok {
		return time.Time{}, false
	}
	hour, minute, second, micro := 0, 0, 0, 0
	offset, aware := 0, false // offset in microseconds east of UTC
	if len(tstr) > 0 {
		var comps [4]int
		var nextDay, badComps, badTZ bool
		comps, offset, aware, nextDay, badComps, badTZ, ok = isoTime(tstr)
		if !ok || badTZ || badComps {
			return time.Time{}, false
		}
		hour, minute, second, micro = comps[0], comps[1], comps[2], comps[3]
		if nextDay && month >= 1 && month <= 12 && day <= daysIn(year, month) {
			day++
			if day > daysIn(year, month) {
				day, month = 1, month+1
				if month > 12 {
					month, year = 1, year+1
				}
			}
		}
	}
	// the datetime constructor's own checks
	if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 || day > daysIn(year, month) ||
		hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 || micro < 0 || micro > 999999 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, micro*1000, time.UTC)
	if aware {
		t = t.Add(-time.Duration(offset) * time.Microsecond)
	}
	return t, true
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func isASCII(r []rune) bool {
	for _, c := range r {
		if c > 0x7f {
			return false
		}
	}
	return true
}

// isoSeparator is _find_isoformat_datetime_separator.
func isoSeparator(d []rune) (int, bool) {
	n := len(d)
	if n == 7 {
		return 7, true
	}
	if d[4] == '-' {
		if d[5] == 'W' {
			if n < 8 {
				return 0, false
			}
			if n > 8 && d[8] == '-' {
				if n == 9 {
					return 0, false
				}
				if n > 10 && isDigit(d[10]) {
					return 8, true
				}
				return 10, true
			}
			return 8, true
		}
		return 10, true
	}
	if d[4] == 'W' {
		idx := 7
		for idx < n && isDigit(d[idx]) {
			idx++
		}
		if idx < 9 {
			return idx, true
		}
		if idx%2 == 0 {
			return 7, true
		}
		return 8, true
	}
	return 8, true
}

func component(s []rune, n int) (int, bool) {
	if len(s) != n {
		return 0, false
	}
	v := 0
	for _, c := range s {
		if !isDigit(c) {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, true
}

func sub(r []rune, from, to int) []rune {
	if from > len(r) {
		from = len(r)
	}
	if to > len(r) {
		to = len(r)
	}
	if to < from {
		to = from
	}
	return r[from:to]
}

// isoDate is _parse_isoformat_date.
func isoDate(d []rune) (year, month, day int, ok bool) {
	if n := len(d); n != 7 && n != 8 && n != 10 || !isASCII(d) {
		return 0, 0, 0, false
	}
	if year, ok = component(d[0:4], 4); !ok {
		return
	}
	hasSep := 0
	if d[4] == '-' {
		hasSep = 1
	}
	pos := 4 + hasSep
	if string(sub(d, pos, pos+1)) == "W" {
		pos++
		week, ok2 := component(sub(d, pos, pos+2), 2)
		if !ok2 {
			return 0, 0, 0, false
		}
		pos += 2
		dayno := 1
		if len(d) > pos {
			if (string(sub(d, pos, pos+1)) == "-") != (hasSep == 1) {
				return 0, 0, 0, false
			}
			pos += hasSep
			if dayno, ok2 = component(sub(d, pos, pos+1), 1); !ok2 {
				return 0, 0, 0, false
			}
		}
		return isoWeek(year, week, dayno)
	}
	if month, ok = component(sub(d, pos, pos+2), 2); !ok {
		return
	}
	pos += 2
	if (string(sub(d, pos, pos+1)) == "-") != (hasSep == 1) {
		return 0, 0, 0, false
	}
	pos += hasSep
	day, ok = component(sub(d, pos, pos+2), 2)
	return
}

// isoWeek is _isoweek_to_gregorian.
func isoWeek(year, week, day int) (int, int, int, bool) {
	if year < 1 || year > 9999 {
		return 0, 0, 0, false
	}
	if !(0 < week && week < 53) {
		bad := true
		if week == 53 {
			first := int(time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Weekday()) // Sunday 0; Python's ordinal % 7 is the same
			if first == 4 || (first == 3 && leap(year)) {
				bad = false
			}
		}
		if bad {
			return 0, 0, 0, false
		}
	}
	if !(0 < day && day < 8) {
		return 0, 0, 0, false
	}
	jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
	monday := jan4.AddDate(0, 0, -((int(jan4.Weekday()) + 6) % 7))
	t := monday.AddDate(0, 0, (week-1)*7+(day-1))
	if t.Year() < 1 || t.Year() > 9999 {
		return 0, 0, 0, false
	}
	return t.Year(), int(t.Month()), t.Day(), true
}

func leap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func daysIn(y, m int) int {
	return [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[m-1] + map[bool]int{true: 1}[m == 2 && leap(y)]
}

var fractionCorrection = []int{100000, 10000, 1000, 100, 10}

// hhmmssff is _parse_hh_mm_ss_ff.
func hhmmssff(t []rune) ([4]int, bool) {
	var comps [4]int
	pos := 0
	hasSep := false
	for comp := 0; comp < 3; comp++ {
		v, ok := component(sub(t, pos, pos+2), 2)
		if !ok {
			return comps, false
		}
		comps[comp] = v
		pos += 2
		next := string(sub(t, pos, pos+1))
		if comp == 0 {
			hasSep = next == ":"
		}
		if next == "" || comp >= 2 {
			break
		}
		if hasSep && next != ":" {
			return comps, false
		}
		if hasSep {
			pos++
		}
	}
	if pos < len(t) {
		if t[pos] != '.' && t[pos] != ',' {
			return comps, false
		}
		pos++
		rest := t[pos:]
		if len(rest) == 0 {
			return comps, false
		}
		for _, c := range rest {
			if !isDigit(c) {
				return comps, false
			}
		}
		take := min(len(rest), 6)
		v := 0
		for _, c := range rest[:take] {
			v = v*10 + int(c-'0')
		}
		if take < 6 {
			v *= fractionCorrection[take-1]
		}
		comps[3] = v
	}
	return comps, true
}

func index(r []rune, c rune) int {
	for i, x := range r {
		if x == c {
			return i
		}
	}
	return -1
}

// isoTime is _parse_isoformat_time: the components, the offset (microseconds east), whether there is one,
// and the three outcomes fromisoformat checks after it.
func isoTime(t []rune) (comps [4]int, offset int, aware, nextDay, badComps, badTZ, ok bool) {
	n := len(t)
	if n < 2 || !isASCII(t) {
		return
	}
	tz := index(t, '-') + 1
	if tz == 0 {
		tz = index(t, '+') + 1
	}
	if tz == 0 {
		tz = index(t, 'Z') + 1
	}
	timestr := t
	if tz > 0 {
		timestr = t[:tz-1]
	}
	comps, ok = hhmmssff(timestr)
	if !ok {
		return
	}
	ok = false
	if comps[0] == 24 {
		if comps[1] == 0 && comps[2] == 0 && comps[3] == 0 {
			comps[0] = 0
			nextDay = true
		} else {
			badComps = true
		}
	}
	if tz == n && t[n-1] == 'Z' {
		aware = true
	} else if tz > 0 {
		tzstr := t[tz:]
		if l := len(tzstr); l == 0 || l == 1 || l == 3 || t[tz-1] == 'Z' {
			return
		}
		tzc, ok2 := hhmmssff(tzstr)
		if !ok2 {
			return
		}
		aware = true
		if tzc != [4]int{} {
			if tzc[0] > 23 || tzc[1] > 59 || tzc[2] > 59 {
				badTZ = true
			} else {
				offset = ((tzc[0]*60+tzc[1])*60+tzc[2])*1000000 + tzc[3]
				if t[tz-1] == '-' {
					offset = -offset
				}
			}
		}
	}
	ok = true
	return
}
