package faults

import "syscall"

// uname is os.uname()'s sysname, release and machine, as platform.system(), release() and machine() give them.
func uname() (string, string, string) {
	var u syscall.Utsname
	if syscall.Uname(&u) != nil {
		return "", "", ""
	}
	text := func(field [65]int8) string {
		b := make([]byte, 0, len(field))
		for _, c := range field {
			if c == 0 {
				break
			}
			b = append(b, byte(c))
		}
		return string(b)
	}
	return text(u.Sysname), text(u.Release), text(u.Machine)
}
