package pyjson

// pathlib and os.path as Python 3.15 does them on POSIX, for the paths the stations print and compare: str(Path(s)),
// Path / part, os.getcwd(), os.path.realpath and Path.resolve(), Path.is_file() / is_dir() / exists(), and the process's
// environment as every child of a Python process receives it.

import (
	"os"
	"runtime"
	"strings"
	"syscall"
)

func isDarwin() bool { return runtime.GOOS == "darwin" }

// Path is str(PurePosixPath(s)): "." for "", repeated slashes and "." parts dropped, ".." kept, a trailing slash taken
// off, exactly two leading slashes kept as they are.
func Path(s string) string {
	root := ""
	if strings.HasPrefix(s, "/") {
		root = "/"
		if strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "///") {
			root = "//"
		}
	}
	var parts []string
	for _, part := range strings.Split(s, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	out := root + strings.Join(parts, "/")
	if out == "" {
		return "."
	}
	return out
}

// Join is str(Path(base) / part / ...): an absolute part starts again from itself.
func Join(base string, parts ...string) string {
	out := Path(base)
	for _, part := range parts {
		if strings.HasPrefix(part, "/") {
			out = part
		} else {
			out = out + "/" + part
		}
	}
	return Path(out)
}

// Getcwd is os.getcwd(): the real path of the working folder (never $PWD), or the OSError Python raises when the
// folder no longer exists.
func Getcwd() (string, error) {
	dir, err := syscall.Getwd()
	if err != nil {
		return "", &os.PathError{Op: "getcwd", Path: ".", Err: err}
	}
	return dir, nil
}

// Resolve is str(Path(p).resolve()) (strict=False): the absolute path with every symbolic link resolved, a part that
// does not exist kept as written. A relative path starts from os.getcwd(), whose failure is the error (OSError).
func Resolve(p string) (string, error) {
	p = Path(p)
	if !strings.HasPrefix(p, "/") {
		cwd, err := Getcwd()
		if err != nil {
			return "", err
		}
		p = cwd + "/" + p
	}
	return Realpath(p), nil
}

// Realpath is os.path.realpath(p) for an absolute path (strict=False), ported from posixpath: links resolved
// component by component, a part that cannot be read taken as written, a loop left where it starts.
func Realpath(filename string) string {
	const sep = "/"
	if !strings.HasPrefix(filename, sep) {
		if cwd, err := Getcwd(); err == nil {
			filename = cwd + sep + filename
		}
	}
	split := strings.Split(strings.TrimRight(filename, sep), sep)
	type item struct {
		name   string
		marker bool
	}
	rest := make([]item, 0, len(split))
	for i := len(split) - 1; i >= 0; i-- {
		rest = append(rest, item{name: split[i]})
	}
	count := len(split)
	path := sep
	seen := map[string]*string{}
	pop := func() item {
		it := rest[len(rest)-1]
		rest = rest[:len(rest)-1]
		return it
	}
	for count > 0 {
		it := pop()
		if it.marker {
			link := pop()
			resolved := path
			seen[link.name] = &resolved
			continue
		}
		name := it.name
		count--
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			path = path[:strings.LastIndex(path, sep)]
			if path == "" {
				path = sep
			}
			continue
		}
		newpath := path + sep + name
		if path == sep {
			newpath = path + name
		}
		info, err := os.Lstat(newpath)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			path = newpath
			continue
		}
		if cached, ok := seen[newpath]; ok {
			if cached != nil {
				path = *cached
			} else {
				path = newpath
			}
			continue
		}
		target, err := os.Readlink(newpath)
		if err != nil {
			path = newpath
			continue
		}
		if strings.HasPrefix(target, sep) {
			path = sep
		}
		seen[newpath] = nil
		rest = append(rest, item{name: newpath}, item{marker: true})
		tparts := strings.Split(target, sep)
		for i := len(tparts) - 1; i >= 0; i-- {
			rest = append(rest, item{name: tparts[i]})
		}
		count += len(tparts)
	}
	return path
}

// IsFile, IsDir and Exists are Path.is_file(), is_dir() and exists(): links followed, any error read as False.
func IsFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func IsDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Environ is os.environ as a Python process sees it, and as every command it starts receives it: the process's own
// environment with Python's start-up locale coercion (PEP 538) applied. Where LC_ALL is empty and the locale LC_CTYPE
// (or else LANG) names is C, POSIX, none, or one the system does not have, Python sets LC_CTYPE=C.UTF-8, unless
// PYTHONCOERCECLOCALE is 0. The order is the process's; a name given twice keeps its first value, as os.environ does.
func Environ() []string {
	values := map[string]string{}
	var order []string
	for _, item := range os.Environ() {
		name, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if _, dup := values[name]; dup {
			continue
		}
		values[name] = value
		order = append(order, name)
	}
	if values["LC_ALL"] == "" && values["PYTHONCOERCECLOCALE"] != "0" {
		ctype := values["LC_CTYPE"]
		if ctype == "" {
			ctype = values["LANG"]
		}
		if ctype == "" || ctype == "C" || ctype == "POSIX" || !localeKnown(ctype) {
			if _, had := values["LC_CTYPE"]; !had {
				order = append(order, "LC_CTYPE")
			}
			values["LC_CTYPE"] = "C.UTF-8"
		}
	}
	out := make([]string, 0, len(order))
	for _, name := range order {
		out = append(out, name+"="+values[name])
	}
	return out
}

// localeKnown is whether setlocale(LC_CTYPE, name) succeeds: on macOS, whether the system has the locale's folder;
// elsewhere it is taken to succeed.
func localeKnown(name string) bool {
	if !isDarwin() {
		return true
	}
	if strings.Contains(name, "/") || name == "." || name == ".." {
		return false
	}
	return IsDir("/usr/share/locale/" + name)
}
