package commandenv

// A number for each checkout. Every project command receives MACH_CELL_INDEX, a small whole number for the checkout it
// runs in, and MACH_PORT_BASE, the first of ten ports kept for that number. No two checkouts that exist on this machine at
// the same time share a number, and a checkout keeps its number for as long as it exists, so two tickets whose tests
// start a server never meet on one port when each builds its port from these.

import (
	"hash/crc32"
	"os"
	"path/filepath"
	"strconv"

	"mach/internal/store"
)

const (
	portFirst = 20000 // MACH_PORT_BASE is portFirst + PortsEach * MACH_CELL_INDEX
	// PortsEach is how many ports each checkout has, from its port base.
	PortsEach = 10
	// LargestNumber keeps the last checkout's ports below 65536.
	LargestNumber = 4500
	// NumbersFile is the file, one per person, that holds every checkout's number. 0.38.1 keeps the same file, so a
	// machine running both shares one set of numbers.
	NumbersFile = "checkout-numbers.json"
)

// PortBase is the first port kept for a checkout's number.
func PortBase(number int) int { return portFirst + PortsEach*number }

type numbers struct {
	Checkouts map[string]held `json:"checkouts"`
	Rest      store.Rest      `json:"-"`
}

type held struct {
	Number *int       `json:"number"`
	Since  string     `json:"since"`
	Rest   store.Rest `json:"-"`
}

// numberPlaces are where the numbers file may be kept: MACH's folder in the person's cache, then one in the system's
// temporary folder (a sandbox that refuses the first usually allows the second).
func (e *Env) numberPlaces() []string {
	tmp := e.get("TMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	return []string{filepath.Join(e.UserCache(), "mach"), filepath.Join(tmp, "mach-"+strconv.Itoa(max(os.Getuid(), 0)))}
}

// CheckoutNumber is the checkout's number: the one it was given before, or the smallest one no existing checkout holds.
// Asked once per checkout per run. Where no numbers file can be written at all, a number is made from the checkout's path:
// always the same for it, but then two checkouts may share one.
func (e *Env) CheckoutNumber(work string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.checkoutNumber(work)
}

func (e *Env) checkoutNumber(work string) int {
	key, err := filepath.Abs(work)
	if err != nil {
		key = work
	}
	if real, err := filepath.EvalSymlinks(key); err == nil {
		key = real
	}
	if n, ok := e.numbers[key]; ok {
		return n
	}
	number := 0
	for _, folder := range e.NumberPlaces {
		if n, err := e.numberIn(folder, key); err == nil {
			number = n
			break
		}
	}
	if number == 0 {
		number = 1 + LargestNumber/2 + int(crc32.ChecksumIEEE([]byte(key))%uint32(LargestNumber/2))
	}
	number = 1 + (number-1)%LargestNumber
	e.numbers[key] = number
	return number
}

// numberIn keeps key's number in the numbers file in folder, under its lock. A checkout whose folder no longer exists
// gives its number back.
func (e *Env) numberIn(folder, key string) (int, error) {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return 0, err
	}
	path := filepath.Join(folder, NumbersFile)
	unlock, err := store.Lock(path + ".lock")
	if err != nil {
		return 0, err
	}
	defer unlock()
	var file numbers
	if store.Read(path, &file) != nil {
		file = numbers{}
	}
	kept := map[string]held{}
	for name, item := range file.Checkouts {
		if item.Number != nil && (name == key || isDir(name)) {
			kept[name] = item
		}
	}
	var number int
	if item, ok := kept[key]; ok {
		number = *item.Number
	} else {
		taken := map[int]bool{}
		for _, item := range kept {
			taken[*item.Number] = true
		}
		for number = 1; taken[number]; number++ {
		}
		kept[key] = held{Number: &number, Since: store.Stamp(e.now())}
	}
	file.Checkouts = kept
	if err := store.Write(path, file); err != nil {
		return 0, err
	}
	return number, nil
}
