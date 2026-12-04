//go:build unix

package verify

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// standInApp is the stand-in apps a recipe starts (see TestMain).
func standInApp(role string, args []string) int {
	self, _ := os.Executable()
	switch role {
	case "wrapper": // PIDS PORT: serve as a child, both process IDs written down, the MAIL_URL it was started with printed
		child := exec.Command(self, "standin", "serve", args[1])
		if err := child.Start(); err != nil {
			return 1
		}
		os.WriteFile(args[0], []byte(fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)), 0o644)
		mail, ok := os.LookupEnv("MAIL_URL")
		if !ok {
			mail = "None"
		}
		fmt.Println("serving, MAIL_URL=" + mail)
		child.Wait()
		return 0
	case "background": // PID PORT: as docker compose up -d is, serve in its own session, and end at once
		child := exec.Command(self, "standin", "serve", args[1])
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			return 1
		}
		os.WriteFile(args[0], []byte(strconv.Itoa(child.Process.Pid)), 0o644)
		return 0
	case "stop": // PID MARK: end that serve and leave a mark that the stop command ran
		data, _ := os.ReadFile(args[0])
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			syscall.Kill(pid, syscall.SIGTERM)
		}
		f, err := os.OpenFile(args[1], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return 1
		}
		defer f.Close()
		f.WriteString("stopped\n")
		return 0
	}
	fmt.Fprintln(os.Stderr, "no such stand-in:", role)
	return 2
}
