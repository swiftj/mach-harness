package commandenv

// A number for each checkout: MACH_CELL_INDEX and MACH_PORT_BASE (checkout_number in command_env.py).

import (
	"fmt"
	"hash/crc32"
	"os"
	"time"

	"mach/station/internal/pyjson"
)

const (
	IndexVariable = "MACH_CELL_INDEX"
	PortVariable  = "MACH_PORT_BASE"
	PortFirst     = 20000 // MACH_PORT_BASE is PortFirst + PortsEach * MACH_CELL_INDEX
	PortsEach     = 10
	NumbersFile   = "checkout-numbers.json"
	LargestNumber = 4500 // PortFirst + PortsEach * LargestNumber + PortsEach stays below 65536
)

// NumberPlaces is number_places(): where the numbers file may be kept, first choice first: MACH's folder in the
// person's cache, then one in the system's temporary folder.
func NumberPlaces(env Env) []string {
	return []string{pjoin(UserCache(env), "mach"), pjoin(gettempdir(), fmt.Sprintf("mach-%d", getuid()))}
}

// PortBase is port_base().
func PortBase(number int) int { return PortFirst + PortsEach*number }

// pymod is Python's % for a positive divisor: never negative.
func pymod(a, b int) int {
	m := a % b
	if m < 0 {
		m += b
	}
	return m
}

// CheckoutNumber is checkout_number(): the checkout's number, the one it was given before or the smallest one no
// existing checkout holds, kept under a lock in one file per person. base nil is os.environ.
func CheckoutNumber(work string, base Env) int {
	mu.Lock()
	defer mu.Unlock()
	return checkoutNumber(ppath(work), copyEnv(base))
}

func checkoutNumber(work string, env Env) int {
	key := realpath(work)
	if n, ok := numbers[key]; ok {
		return n
	}
	number, have := 0, false
	for _, folder := range NumberPlaces(env) {
		if n, ok := numberIn(folder, key); ok {
			number, have = n, true
			break
		}
	}
	if !have {
		number = 1 + LargestNumber/2 + int(crc32.ChecksumIEEE([]byte(key))%uint32(LargestNumber/2))
	}
	number = 1 + pymod(number-1, LargestNumber)
	numbers[key] = number
	return number
}

// heldNumber is item["number"] when isinstance(item.get("number"), int): a bool is an int in Python.
func heldNumber(v any) (int, bool) {
	switch x := v.(type) {
	case int64:
		return int(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func numberIn(folder, key string) (int, bool) {
	if os.MkdirAll(folder, 0o777) != nil {
		return 0, false
	}
	path := pjoin(folder, NumbersFile)
	handle, err := os.OpenFile(pjoin(folder, NumbersFile+".lock"), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o666)
	if err != nil {
		return 0, false
	}
	defer handle.Close()
	unlock, err := lockFile(handle)
	if err != nil {
		return 0, false
	}
	defer unlock()
	var data any
	if text, ok := readText(path, false); ok {
		if v, err := pyjson.Loads([]byte(text)); err == nil {
			data = v
		}
	}
	held := pyjson.NewMap()
	if m := pyjson.Dict(data); m != nil {
		if checkouts := pyjson.Dict(m.Get("checkouts")); checkouts != nil {
			for _, name := range checkouts.Keys() {
				item := pyjson.Dict(checkouts.Get(name))
				if item == nil {
					continue
				}
				if _, ok := heldNumber(item.Get("number")); ok && (name == key || isDir(name)) {
					held.Set(name, item)
				}
			}
		}
	}
	var number int
	if held.Has(key) {
		number, _ = heldNumber(pyjson.Dict(held.Get(key)).Get("number"))
	} else {
		taken := map[int]bool{}
		for _, name := range held.Keys() {
			n, _ := heldNumber(pyjson.Dict(held.Get(name)).Get("number"))
			taken[n] = true
		}
		for n := 1; n < len(taken)+2; n++ {
			if !taken[n] {
				number = n
				break
			}
		}
		held.Set(key, pyjson.M("number", number, "since", time.Now().UTC().Format("2006-01-02T15:04:05")+"+00:00"))
	}
	written := pjoin(folder, fmt.Sprintf(".%s.%d", NumbersFile, os.Getpid()))
	text := pyjson.DumpsWith(pyjson.M("checkouts", held), pyjson.Options{Indent: 1, EnsureASCII: true, SortKeys: true}) + "\n"
	if os.WriteFile(written, []byte(text), 0o666) != nil {
		return 0, false
	}
	if os.Rename(written, path) != nil {
		return 0, false
	}
	return number, true
}
