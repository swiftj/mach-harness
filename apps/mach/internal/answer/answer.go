// Package answer is what a command says back. A command returns one value; this package prints it either as JSON (for an
// agent, the Factory Floor, Product Studio, a test) or as words (for a person at a terminal). Nothing else in MACH
// writes to standard output.
package answer

import (
	"fmt"
	"io"

	"mach/internal/refusal"
	"mach/internal/store"
)

// Worded is an answer that can say itself to a person. An answer without it is printed as JSON either way.
type Worded interface{ Words() string }

// Exit codes every command of mach uses.
const (
	Done    = 0 // the command did what was asked
	Refused = 1 // a refusal: the answer says why and what to do next
	Usage   = 2 // the command line was not understood
	Fault   = 3 // the program itself failed; a fault record was written
)

// Out is where answers go.
type Out struct {
	Stdout io.Writer
	Stderr io.Writer
	JSON   bool // --json was given
}

// Encode writes v as indented JSON with a final newline. Map keys are written in sorted order and struct fields in
// declaration order, so the same value always gives the same bytes.
func Encode(w io.Writer, v any) error {
	data, err := store.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// Say prints a command's answer and returns Done.
func (o *Out) Say(v any) int {
	if v == nil {
		return Done
	}
	if w, ok := v.(Worded); ok && !o.JSON {
		fmt.Fprintln(o.Stdout, w.Words())
		return Done
	}
	if s, ok := v.(string); ok && !o.JSON {
		fmt.Fprintln(o.Stdout, s)
		return Done
	}
	if err := Encode(o.Stdout, v); err != nil {
		return o.Fail(err)
	}
	return Done
}

// Refuse prints a refusal and returns Refused. With --json it is an object on standard output, so one reader handles
// both outcomes; without, it is words on standard error.
func (o *Out) Refuse(r *refusal.Refusal) int {
	if o.JSON {
		_ = Encode(o.Stdout, map[string]any{"refused": r})
		return Refused
	}
	fmt.Fprintln(o.Stderr, "Refused: "+r.Message)
	if r.Next != "" {
		fmt.Fprintln(o.Stderr, r.Next)
	}
	return Refused
}

// Fail prints an error that is not a refusal and returns Fault.
func (o *Out) Fail(err error) int {
	if o.JSON {
		_ = Encode(o.Stdout, map[string]any{"fault": map[string]string{"message": err.Error()}})
		return Fault
	}
	fmt.Fprintln(o.Stderr, "mach failed: "+err.Error())
	return Fault
}

// Note writes a line for a person to standard error: progress, a warning. It never carries the answer.
func (o *Out) Note(format string, args ...any) { fmt.Fprintf(o.Stderr, format+"\n", args...) }
