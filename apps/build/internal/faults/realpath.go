package faults

import (
	"os"
	"strings"
)

// realpath is Python's os.path.realpath(filename) (strict=False), ported from posixpath: symbolic links are resolved
// component by component, a part that does not exist is kept as written, and ".." drops the part resolved before it.
func realpath(filename string) string {
	const sep = "/"
	if !strings.HasPrefix(filename, sep) {
		// Python starts from os.getcwd(), which holds no link; Go's Getwd may answer $PWD, so its parts are resolved too.
		cwd, err := os.Getwd()
		if err != nil {
			cwd = sep
		}
		filename = cwd + sep + filename
	}
	parts := strings.Split(strings.TrimRight(filename, sep), sep)
	// rest is a stack: the last element is popped first. A nil marker means the link below it was resolved.
	type item struct {
		name   string
		marker bool
	}
	var rest []item
	for i := len(parts) - 1; i >= 0; i-- {
		rest = append(rest, item{name: parts[i]})
	}
	count := len(rest)
	path := sep
	seen := map[string]*string{}
	for count > 0 {
		top := rest[len(rest)-1]
		rest = rest[:len(rest)-1]
		if top.marker {
			link := rest[len(rest)-1]
			rest = rest[:len(rest)-1]
			resolved := path
			seen[link.name] = &resolved
			continue
		}
		count--
		name := top.name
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
		if known, ok := seen[newpath]; ok {
			if known != nil {
				path = *known
				continue
			}
			path = newpath // a loop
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
		targetParts := strings.Split(target, sep)
		for i := len(targetParts) - 1; i >= 0; i-- {
			rest = append(rest, item{name: targetParts[i]})
		}
		count += len(targetParts)
	}
	return path
}
