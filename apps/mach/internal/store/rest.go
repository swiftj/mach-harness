package store

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"reflect"
	"sort"
	"strings"
	"sync"
)

// Rest holds the members of a JSON object that its struct has no field for. Give a record struct the field
//
//	Rest store.Rest `json:"-"`
//
// and Read fills it and Write writes it back after the struct's own fields, so nothing another version wrote is lost.
// It works at any depth: in a struct inside a struct, in a list of structs, in a map of structs.
type Rest map[string]jsontext.Value

var restType = reflect.TypeFor[Rest]()

// Unmarshal reads JSON into v as encoding/json does, and then fills every Rest inside v.
func Unmarshal(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return err
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && !rv.IsNil() && holdsRest(rv.Type()) {
		fillRest(rv.Elem(), data)
	}
	return nil
}

// compact is v as JSON on one line, every Rest inside it written after its struct's own fields.
func compact(v any) ([]byte, error) {
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	if rv := reflect.ValueOf(v); rv.IsValid() && holdsRest(rv.Type()) {
		data = addRest(rv, data)
	}
	return data, nil
}

type field struct {
	name  string
	index []int
}

type shape struct {
	fields []field // the struct's own JSON members, through embedded structs
	rest   []int   // the index path of its Rest field; nil if it has none
}

var shapes, holds sync.Map

func shapeOf(t reflect.Type) *shape {
	if s, ok := shapes.Load(t); ok {
		return s.(*shape)
	}
	s := &shape{}
	var walk func(t reflect.Type, prefix []int)
	walk = func(t reflect.Type, prefix []int) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			index := append(append([]int(nil), prefix...), i)
			tag := f.Tag.Get("json")
			name, _, _ := strings.Cut(tag, ",")
			switch {
			case f.Type == restType && f.IsExported():
				if s.rest == nil {
					s.rest = index
				}
			case tag == "-" || !f.IsExported() && !f.Anonymous:
			case f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct:
				walk(f.Type, index)
			default:
				if name == "" {
					name = f.Name
				}
				s.fields = append(s.fields, field{name, index})
			}
		}
	}
	walk(t, nil)
	shapes.Store(t, s)
	return s
}

// holdsRest reports whether a value of type t can have a Rest somewhere inside it.
func holdsRest(t reflect.Type) bool {
	if h, ok := holds.Load(t); ok {
		return h.(bool)
	}
	holds.Store(t, false) // a type that refers to itself is settled by its other fields
	h := false
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		h = t != restType && holdsRest(t.Elem())
	case reflect.Struct:
		s := shapeOf(t)
		h = s.rest != nil
		for _, f := range s.fields {
			h = h || holdsRest(t.FieldByIndex(f.index).Type)
		}
	}
	holds.Store(t, h)
	return h
}

func fillRest(v reflect.Value, raw jsontext.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			fillRest(v.Elem(), raw)
		}
	case reflect.Struct:
		var members map[string]jsontext.Value
		if json.Unmarshal(raw, &members) != nil {
			return
		}
		s := shapeOf(v.Type())
		for _, f := range s.fields {
			if member, ok := members[f.name]; ok {
				if fv := v.FieldByIndex(f.index); holdsRest(fv.Type()) {
					fillRest(fv, member)
				}
				delete(members, f.name)
			}
		}
		if s.rest != nil {
			if len(members) == 0 {
				members = nil
			}
			v.FieldByIndex(s.rest).Set(reflect.ValueOf(Rest(members)))
		}
	case reflect.Slice, reflect.Array:
		var items []jsontext.Value
		if json.Unmarshal(raw, &items) != nil {
			return
		}
		for i := 0; i < v.Len() && i < len(items); i++ {
			fillRest(v.Index(i), items[i])
		}
	case reflect.Map:
		var members map[string]jsontext.Value
		if v.Type().Key().Kind() != reflect.String || json.Unmarshal(raw, &members) != nil {
			return
		}
		for _, key := range v.MapKeys() {
			if member, ok := members[key.String()]; ok {
				item := reflect.New(v.Type().Elem()).Elem() // a map's values cannot be changed in place
				item.Set(v.MapIndex(key))
				fillRest(item, member)
				v.SetMapIndex(key, item)
			}
		}
	}
}

// addRest returns raw, the JSON of v, with every Rest inside v added to its object.
func addRest(v reflect.Value, raw jsontext.Value) jsontext.Value {
	if raw.Kind() == 'n' {
		return raw
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() && holdsRest(v.Elem().Type()) {
			return addRest(v.Elem(), raw)
		}
	case reflect.Struct:
		names, members, ok := object(raw)
		if !ok {
			return raw
		}
		s := shapeOf(v.Type())
		for _, f := range s.fields {
			if member, in := members[f.name]; in {
				if fv := v.FieldByIndex(f.index); holdsRest(fv.Type()) {
					members[f.name] = addRest(fv, member)
				}
			}
		}
		if s.rest != nil {
			rest := v.FieldByIndex(s.rest).Interface().(Rest)
			extra := make([]string, 0, len(rest))
			for name := range rest {
				if _, own := members[name]; !own { // the struct's own field wins over a stale copy in Rest
					extra = append(extra, name)
					members[name] = rest[name]
				}
			}
			sort.Strings(extra)
			names = append(names, extra...)
		}
		return join('{', '}', names, members)
	case reflect.Slice, reflect.Array:
		var items []jsontext.Value
		if json.Unmarshal(raw, &items) != nil || len(items) != v.Len() {
			return raw
		}
		members := map[string]jsontext.Value{}
		names := make([]string, len(items))
		for i := range items {
			names[i] = string(rune(i)) // only a distinct key; never written
			members[names[i]] = addRest(v.Index(i), items[i])
		}
		return join('[', ']', names, members)
	case reflect.Map:
		names, members, ok := object(raw)
		if !ok || v.Type().Key().Kind() != reflect.String {
			return raw
		}
		for _, key := range v.MapKeys() {
			if member, in := members[key.String()]; in {
				members[key.String()] = addRest(v.MapIndex(key), member)
			}
		}
		return join('{', '}', names, members)
	}
	return raw
}

// object is a JSON object's member names in the order written, and its members.
func object(raw jsontext.Value) (names []string, members map[string]jsontext.Value, ok bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil, nil, false
	}
	members = map[string]jsontext.Value{}
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, nil, false
		}
		name := tok.String() // a token is only good until the next read
		value, err := dec.ReadValue()
		if err != nil {
			return nil, nil, false
		}
		names = append(names, name)
		members[name] = value.Clone()
	}
	return names, members, true
}

func join(open, shut byte, names []string, members map[string]jsontext.Value) jsontext.Value {
	var b bytes.Buffer
	b.WriteByte(open)
	for i, name := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		if open == '{' {
			key, _ := json.Marshal(name)
			b.Write(key)
			b.WriteByte(':')
		}
		b.Write(members[name])
	}
	b.WriteByte(shut)
	return b.Bytes()
}
