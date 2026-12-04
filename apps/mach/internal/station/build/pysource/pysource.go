// Package pysource reads a Python project's test files without Python: which tests a file defines, each with a
// fingerprint of its code, so the build station can tell which tests a task added or changed (0.38.1: build.py
// tests_in, read by tests_of_this_task and the setup command's check of one test at a time).
//
// Python's ast module is not used. The source is read by this package's own tokenizer and parser of Python 3.12 to
// 3.15 (tokens.go, parse.go): it refuses exactly what ast.parse refuses, and a test's fingerprint is equal for two
// versions of it exactly when ast.dump's would be (parentheses, quoting, number spelling, comments and layout make no
// difference; everything else does). The fingerprints themselves are not ast.dump's text: compare them, do not show them.
package pysource

import "strings"

// Tests are the tests a Python test file defines.
type Tests struct {
	// Names in the order the file first defines them: "Class.test_name" for a method of a class at the top of the
	// file, "test_name" for a function at the top. A name defined twice keeps its first place and its last code, as a
	// Python dict filled in file order does.
	Names []string
	// Fingerprint is each test's code, read as ast.dump reads it.
	Fingerprint map[string]string
}

// TestsIn is the tests a Python test file defines, from its source; nil when the source is not Python that parses (the
// station then judges the task as if it could not read its tests). Only functions and methods whose names start with
// "test" count, and only at the top of the file or in a class at the top: what unittest and pytest collect.
func TestsIn(source string) *Tests {
	body, err := pyParseModule(source)
	if err != nil {
		return nil
	}
	found := &Tests{Names: []string{}, Fingerprint: map[string]string{}}
	add := func(name string, node *pyNode) {
		if _, seen := found.Fingerprint[name]; !seen {
			found.Names = append(found.Names, name)
		}
		found.Fingerprint[name] = node.Dump()
	}
	isFunc := func(n *pyNode) bool { return n.kind == "FunctionDef" || n.kind == "AsyncFunctionDef" }
	for _, node := range body {
		switch {
		case isFunc(node) && strings.HasPrefix(node.s, "test"):
			add(node.s, node)
		case node.kind == "ClassDef":
			for _, item := range node.kids[2].kids {
				if isFunc(item) && strings.HasPrefix(item.s, "test") {
					add(node.s+"."+item.s, item)
				}
			}
		}
	}
	return found
}

// Changed are the tests of now that are new or whose code differs from before's (0.38.1: the comparison in
// tests_of_this_task), in now's order. A nil before is a file that did not exist: every test is new.
func Changed(now, before *Tests) []string {
	var out []string
	if now == nil {
		return nil
	}
	for _, name := range now.Names {
		if before == nil {
			out = append(out, name)
			continue
		}
		if old, ok := before.Fingerprint[name]; !ok || old != now.Fingerprint[name] {
			out = append(out, name)
		}
	}
	return out
}
