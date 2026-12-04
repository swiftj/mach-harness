package build

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// BuildError is build.py's BuildError: a gate refused. main prints "refused: <Message>" on stderr, records the refusal
// in the lifecycle log with Code, and exits 1.
type BuildError struct {
	Message string
	Code    string
}

func (e *BuildError) Error() string { return e.Message }

// PyName is the Python class this error stands for.
func (e *BuildError) PyName() string { return "BuildError" }

// Refuse is `raise BuildError(message, code=code)`: return it as the error. An empty code is "not-recorded", Python's
// default.
func Refuse(message, code string) error {
	if code == "" {
		code = "not-recorded"
	}
	return &BuildError{Message: message, Code: code}
}

// Refusef is Refuse with the message formatted by fmt.Sprintf.
func Refusef(code, format string, args ...any) error {
	return Refuse(fmt.Sprintf(format, args...), code)
}

// AsBuildError is `isinstance(exc, BuildError)`: the refusal inside err, if it is one.
func AsBuildError(err error) (*BuildError, bool) {
	var b *BuildError
	if errors.As(err, &b) {
		return b, true
	}
	return nil, false
}

// ValueError and OSError are Python's, for a Go function to return where build.py raises (or catches) one. Errors from
// the os package (*fs.PathError, *os.LinkError, *os.SyscallError, syscall.Errno, *exec.Error) count as OSError already.
type ValueError struct{ Msg string }

func (e *ValueError) Error() string  { return e.Msg }
func (e *ValueError) PyName() string { return "ValueError" }

type OSError struct {
	Name string // the subclass: "FileNotFoundError", "PermissionError", ...; "" is OSError itself
	Msg  string
}

func (e *OSError) Error() string { return e.Msg }
func (e *OSError) PyName() string {
	if e.Name == "" {
		return "OSError"
	}
	return e.Name
}

// pyNamed is an error that names its Python class (lifecycle, faults and pyjson use the same method).
type pyNamed interface{ PyName() string }

var osErrors = map[string]bool{"OSError": true, "FileNotFoundError": true, "FileExistsError": true, "PermissionError": true,
	"IsADirectoryError": true, "NotADirectoryError": true, "TimeoutError": true, "InterruptedError": true, "BlockingIOError": true,
	"ChildProcessError": true, "ConnectionError": true, "BrokenPipeError": true, "ProcessLookupError": true, "IOError": true}

var valueErrors = map[string]bool{"ValueError": true, "UnicodeDecodeError": true, "UnicodeEncodeError": true, "UnicodeError": true,
	"JSONDecodeError": true}

// PyClass is the name of the Python exception class err stands for: its PyName when it has one, "OSError" for the os
// package's errors, "ValueError" for a text that is not UTF-8 as the helper packages report it, else "Exception" (an
// error no `except (OSError, ValueError)` catches).
func PyClass(err error) string {
	if err == nil {
		return ""
	}
	var named pyNamed
	if errors.As(err, &named) {
		return named.PyName()
	}
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	var sysErr *os.SyscallError
	var errno syscall.Errno
	var execErr *exec.Error
	switch {
	case errors.As(err, &pathErr), errors.As(err, &linkErr), errors.As(err, &sysErr), errors.As(err, &errno), errors.As(err, &execErr):
		return "OSError"
	}
	if strings.HasPrefix(err.Error(), "'utf-8' codec can't decode") {
		return "UnicodeDecodeError"
	}
	return "Exception"
}

// IsOSError and IsValueError are `except OSError` and `except ValueError`: whether that clause catches err.
func IsOSError(err error) bool    { return err != nil && osErrors[PyClass(err)] }
func IsValueError(err error) bool { return err != nil && valueErrors[PyClass(err)] }

// Exception is a Python exception that build.py does not catch, carried by panic so it ends the program as Python's
// traceback does (faults.Install records it; exit code 1). Catch turns it back into an error where build.py has
// `except Exception`.
type Exception struct {
	Err error
}

func (e *Exception) Error() string { return e.Err.Error() }
func (e *Exception) Unwrap() error { return e.Err }

// Raise ends the step with an exception build.py would not catch: panic(&Exception{err}).
func Raise(err error) {
	panic(&Exception{Err: err})
}

// Catch is `try: run() except Exception as exc: ...`: run's error, or a panic inside it, as an error (a panic that is
// not an error becomes one). A refusal is caught too, as `except Exception` catches BuildError.
func Catch(run func() error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			switch x := value.(type) {
			case *Exception:
				err = x.Err
			case error:
				err = x
			default:
				err = fmt.Errorf("%v", x)
			}
		}
	}()
	return run()
}

// pyException is a Python exception no `except (OSError, ValueError)` catches (KeyError, AttributeError, TypeError,
// IndexError), for what build.py would fail on with a traceback.
type pyException struct{ Name, Msg string }

func (e *pyException) Error() string  { return e.Name + ": " + e.Msg }
func (e *pyException) PyName() string { return e.Name }
