package config

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"

	"mach/internal/store"
)

// ErrNotAnObject is the error Edit and Set return when .factory/config.json holds something other than one JSON
// object, so no setting can be put in it. A person fixes the file.
var ErrNotAnObject = errors.New(".factory/config.json is not a JSON object")

// Raw is the project's settings file as written, for changing one setting in it: Save would write every default
// beside it. Settings are named by dotted paths ("verify.run", "verify.run.api").
type Raw struct{ top []rawMember }

type rawMember struct {
	name  string
	value jsontext.Value
}

// Edit changes the project's .factory/config.json in place, under its lock: change reads and sets settings in it, and
// the file is written back (whole or not at all) with every other setting, unknown ones too, as it was, in the order
// it was. Defaults the file does not name are not added. A missing or empty file starts as {}. If change returns an
// error nothing is written.
func Edit(project string, change func(*Raw) error) error {
	path := store.In(project).Config()
	unlock, err := store.Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	top, ok := rawObject(data)
	if !ok {
		return ErrNotAnObject
	}
	raw := &Raw{top: top}
	if err := change(raw); err != nil {
		return err
	}
	out := jsontext.Value(encodeObject(raw.top))
	if err := out.Indent(jsontext.WithIndent("  ")); err != nil {
		return err
	}
	return store.WriteFile(path, append(out, '\n'), 0o644)
}

// Set changes one setting in the project's .factory/config.json, as Edit does, and returns the value it replaced (nil
// when the file did not have it).
func Set(project, name string, value any) (replaced jsontext.Value, err error) {
	err = Edit(project, func(r *Raw) error {
		replaced, err = r.Set(name, value)
		return err
	})
	return replaced, err
}

// Get is the setting as the file writes it; nil when the file does not name it.
func (r *Raw) Get(name string) jsontext.Value {
	members := r.top
	parts := strings.Split(name, ".")
	for i, part := range parts {
		value := lookup(members, part)
		if i == len(parts)-1 || value == nil {
			return value
		}
		var ok bool
		if members, ok = rawObject(value); !ok {
			return nil
		}
	}
	return nil
}

// Set puts value at the dotted name, creating the objects on the way; one on the way that is not an object is
// replaced by one. It returns the value it replaced, nil when there was none.
func (r *Raw) Set(name string, value any) (jsontext.Value, error) {
	parts := strings.Split(name, ".")
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("%q is not a setting's name", name)
		}
	}
	return r.SetIn(parts, value)
}

// SetIn is Set with the path given name by name, for a name that may hold a dot or be empty (a key a project chose,
// such as an app type).
func (r *Raw) SetIn(names []string, value any) (jsontext.Value, error) {
	if len(names) == 0 {
		return nil, errors.New("no setting was named")
	}
	data, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("%s cannot be written: %w", strings.Join(names, "."), err)
	}
	var replaced jsontext.Value
	r.top = setIn(r.top, names, jsontext.Value(data), &replaced)
	return replaced, nil
}

func setIn(members []rawMember, parts []string, value jsontext.Value, replaced *jsontext.Value) []rawMember {
	current := lookup(members, parts[0])
	if len(parts) == 1 {
		*replaced = current
		return put(members, parts[0], value)
	}
	inner, _ := rawObject(current) // not an object (or not there): it becomes one
	return put(members, parts[0], encodeObject(setIn(inner, parts[1:], value, replaced)))
}

func lookup(members []rawMember, name string) jsontext.Value {
	for _, m := range members {
		if m.name == name {
			return m.value
		}
	}
	return nil
}

func put(members []rawMember, name string, value jsontext.Value) []rawMember {
	for i, m := range members {
		if m.name == name {
			members[i].value = value
			return members
		}
	}
	return append(members, rawMember{name, value})
}

// rawObject is a JSON object's members in the order written; false when the data is not one valid object.
func rawObject(data []byte) ([]rawMember, bool) {
	if !jsontext.Value(data).IsValid() {
		return nil, false
	}
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil, false
	}
	var out []rawMember
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, false
		}
		name := tok.String() // a token is only good until the next read
		value, err := dec.ReadValue()
		if err != nil {
			return nil, false
		}
		out = append(out, rawMember{name, bytes.Clone(value)})
	}
	return out, true
}

func encodeObject(members []rawMember) jsontext.Value {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		name, _ := jsontext.AppendQuote(nil, m.name)
		b.Write(name)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}
