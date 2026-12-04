package setup

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

// A settings file is changed here with its members kept in the order a person wrote them: a member is one name and its
// value as written.
type member struct {
	name  string
	value jsontext.Value
}

var errNotObject = errors.New("not a JSON object")

func members(data []byte) ([]member, error) {
	if !jsontext.Value(data).IsValid() {
		return nil, errors.New("not valid JSON")
	}
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil, errNotObject
	}
	var out []member
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		name := tok.String()
		value, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		out = append(out, member{name, bytes.Clone(value)})
	}
	return out, nil
}

func encode(ms []member) jsontext.Value {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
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

func indented(v jsontext.Value) ([]byte, error) {
	v = bytes.Clone(v)
	if err := v.Indent(jsontext.WithIndent("  ")); err != nil {
		return nil, err
	}
	return append(v, '\n'), nil
}

func lookupMember(ms []member, name string) (jsontext.Value, bool) {
	for _, m := range ms {
		if m.name == name {
			return m.value, true
		}
	}
	return nil, false
}

// setJSON sets the value at a path of names in a JSON object, making the objects on the way, and returns the whole file
// indented. Members already there keep their order.
func setJSON(data []byte, names []string, value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	out, err := setIn(data, names, raw)
	if err != nil {
		return nil, err
	}
	return indented(out)
}

func setIn(data []byte, names []string, value jsontext.Value) (jsontext.Value, error) {
	ms, err := members(data)
	if err != nil {
		return nil, err
	}
	inner := value
	if len(names) > 1 {
		current, ok := lookupMember(ms, names[0])
		if !ok || current.Kind() != '{' {
			current = jsontext.Value("{}")
		}
		if inner, err = setIn(current, names[1:], value); err != nil {
			return nil, err
		}
	}
	for i := range ms {
		if ms[i].name == names[0] {
			ms[i].value = inner
			return encode(ms), nil
		}
	}
	return encode(append(ms, member{names[0], inner})), nil
}

// mergeMissing adds to config every setting template has and config does not, at the template's value, section by
// section. A value already there is never changed, whatever it is; a section that is not an object is left as the
// person wrote it. It returns the merged object and the dotted names of what was added (0.38.1: missing_settings).
func mergeMissing(config, template jsontext.Value, prefix string) (jsontext.Value, []string, error) {
	have, err := members(config)
	if err != nil {
		return nil, nil, err
	}
	want, err := members(template)
	if err != nil {
		return nil, nil, err
	}
	var added []string
	for _, w := range want {
		current, ok := lookupMember(have, w.name)
		switch {
		case !ok:
			have = append(have, w)
			added = append(added, prefix+w.name)
		case w.value.Kind() == '{' && current.Kind() == '{':
			merged, more, err := mergeMissing(current, w.value, prefix+w.name+".")
			if err != nil {
				return nil, nil, err
			}
			if len(more) > 0 {
				for i := range have {
					if have[i].name == w.name {
						have[i].value = merged
					}
				}
				added = append(added, more...)
			}
		}
	}
	return encode(have), added, nil
}
