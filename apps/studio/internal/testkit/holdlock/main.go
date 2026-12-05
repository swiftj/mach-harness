//go:build unix

// holdlock holds an interview's lock from another process, for the host's tests (testkit.HoldLock):
// holdlock <lock file> <pid> takes the file's exclusive lock, writes {"pid", "since"} into it (its
// own process ID when pid is 0), says "held", and waits to be killed.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: holdlock <lock file> <pid>")
		os.Exit(2)
	}
	pid, err := strconv.Atoi(os.Args[2])
	if err != nil {
		os.Exit(2)
	}
	if pid == 0 {
		pid = os.Getpid()
	}
	file, err := os.OpenFile(os.Args[1], os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	file.Truncate(0)
	data, _ := json.Marshal(map[string]any{"pid": pid, "since": "2026-11-11T12:00:00Z"})
	file.WriteAt(data, 0)
	fmt.Println("held")
	time.Sleep(60 * time.Second)
}
