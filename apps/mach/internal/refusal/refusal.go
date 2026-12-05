// Package refusal is how MACH says no. A refusal is an ordinary result, not a failure of the program: a gate did not
// open, a ticket is not at the stage a command needs, a setting is missing. Every refusal says what was refused, under
// which code (the code is what records and tests go by; the words are for a person), and what to do next.
package refusal

import (
	"errors"
	"fmt"
)

// Refusal is returned as an error by any command or gate that declines.
type Refusal struct {
	Code    string `json:"code"`           // stable, kebab-case: "no-cell", "not-revising"
	Message string `json:"message"`        // one or two sentences for a person
	Next    string `json:"next,omitempty"` // what to do next; never "ask someone else"
}

func (r *Refusal) Error() string {
	if r.Next == "" {
		return r.Message
	}
	return r.Message + " " + r.Next
}

// New refuses under code with a message.
func New(code, message string) *Refusal { return &Refusal{Code: code, Message: message} }

// Newf is New with the message formatted.
func Newf(code, format string, args ...any) *Refusal {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Then adds what to do next and returns the same refusal, so it reads in one line:
//
//	return refusal.New("no-plan", "This ticket has no plan yet.").Then("Run /mach 14 to plan it.")
func (r *Refusal) Then(next string) *Refusal { r.Next = next; return r }

// As finds the refusal inside err, however it was wrapped.
func As(err error) (*Refusal, bool) {
	var r *Refusal
	if errors.As(err, &r) {
		return r, true
	}
	return nil, false
}

// Is reports whether err is a refusal under code.
func Is(err error, code string) bool {
	r, ok := As(err)
	return ok && r.Code == code
}
