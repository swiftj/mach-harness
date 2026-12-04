//go:build windows

package notify

// privateProblem: Windows keeps a user's files private through the folder's access list, which MACH does not read.
func privateProblem(string) string { return "" }
