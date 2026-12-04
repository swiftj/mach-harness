// Package loose reads the other stations' records field by field, for the Factory's words about a ticket (decide,
// explain, the time lines). Those records are not this area's: their owners read and write them as typed structs. Here
// each field is read alone and a field of the wrong shape is simply absent, as 0.38.1 read them (load_json and
// isinstance on each field), so one odd field in a record a person or an older version wrote never hides the rest of
// what a person is told. Nothing here writes.
package loose

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"os"
)

// Obj is one JSON object, its members kept as written.
type Obj map[string]jsontext.Value

// Read is the JSON object in the file at path; an empty Obj when the file is missing, unreadable or not an object.
func Read(path string) Obj {
	data, err := os.ReadFile(path)
	if err != nil {
		return Obj{}
	}
	return Parse(data)
}

// Exists reports whether path holds a JSON object.
func Exists(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var o map[string]jsontext.Value
	return json.Unmarshal(data, &o) == nil && o != nil
}

// Parse is data as an object; an empty Obj when it is not one.
func Parse(data []byte) Obj {
	var o map[string]jsontext.Value
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &o) != nil || o == nil {
		return Obj{}
	}
	return Obj(o)
}

// Of is the object a raw value holds; an empty Obj otherwise.
func Of(raw jsontext.Value) Obj {
	if raw.Kind() != '{' {
		return Obj{}
	}
	return Parse(raw)
}

// Lines is every whole JSON object of a log, oldest first; a torn or foreign line is skipped.
func Lines(path string) []Obj {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Obj
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 16<<20)
	for scan.Scan() {
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var o map[string]jsontext.Value
		if json.Unmarshal(line, &o) == nil && o != nil {
			out = append(out, Obj(o))
		}
	}
	return out
}

// Has reports whether the object names k at all (null included).
func (o Obj) Has(k string) bool { _, ok := o[k]; return ok }

// Raw is the member as written; nil when absent.
func (o Obj) Raw(k string) jsontext.Value { return o[k] }

// Null reports whether k is absent or null.
func (o Obj) Null(k string) bool { v, ok := o[k]; return !ok || v.Kind() == 'n' }

// Str is k when it is a string.
func (o Obj) Str(k string) (string, bool) {
	v, ok := o[k]
	if !ok || v.Kind() != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(v, &s) != nil {
		return "", false
	}
	return s, true
}

// S is k when it is a string, else "".
func (o Obj) S(k string) string { s, _ := o.Str(k); return s }

// Num is k when it is a number.
func (o Obj) Num(k string) (float64, bool) {
	v, ok := o[k]
	if !ok || v.Kind() != '0' {
		return 0, false
	}
	var f float64
	if json.Unmarshal(v, &f) != nil {
		return 0, false
	}
	return f, true
}

// Int is k when it is a whole number (never true or false).
func (o Obj) Int(k string) (int, bool) {
	f, ok := o.Num(k)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int(f), true
}

// I is k when it is a whole number, else 0.
func (o Obj) I(k string) int { n, _ := o.Int(k); return n }

// Bool is k when it is true or false.
func (o Obj) Bool(k string) (bool, bool) {
	switch o[k].Kind() {
	case 't':
		return true, true
	case 'f':
		return false, true
	}
	return false, false
}

// True reports whether k is true.
func (o Obj) True(k string) bool { return o[k].Kind() == 't' }

// False reports whether k is false (not merely absent).
func (o Obj) False(k string) bool { return o[k].Kind() == 'f' }

// IsObj reports whether k is an object.
func (o Obj) IsObj(k string) bool { return o[k].Kind() == '{' }

// Obj is k when it is an object, else an empty Obj.
func (o Obj) Obj(k string) Obj { return Of(o[k]) }

// List is k's items when it is a list.
func (o Obj) List(k string) []jsontext.Value {
	v := o[k]
	if v.Kind() != '[' {
		return nil
	}
	var items []jsontext.Value
	if json.Unmarshal(v, &items) != nil {
		return nil
	}
	return items
}

// IsList reports whether k is a list.
func (o Obj) IsList(k string) bool { return o[k].Kind() == '[' }

// Objs is the objects among k's items, in order.
func (o Obj) Objs(k string) []Obj {
	var out []Obj
	for _, item := range o.List(k) {
		if item.Kind() == '{' {
			out = append(out, Parse(item))
		}
	}
	return out
}

// Strs is the strings among k's items, in order.
func (o Obj) Strs(k string) []string {
	var out []string
	for _, item := range o.List(k) {
		var s string
		if item.Kind() == '"' && json.Unmarshal(item, &s) == nil {
			out = append(out, s)
		}
	}
	return out
}

// Members is the object's members whose values are objects, by name.
func (o Obj) Members() map[string]Obj {
	out := map[string]Obj{}
	for k, v := range o {
		if v.Kind() == '{' {
			out[k] = Parse(v)
		}
	}
	return out
}

// Text is a raw value as Python's str() would show a scalar: a string as it is, a number as written, true/false,
// "None" for null. Used only where 0.38.1 printed a value it did not check.
func Text(v jsontext.Value) string {
	switch v.Kind() {
	case '"':
		var s string
		_ = json.Unmarshal(v, &s)
		return s
	case 'n', 0:
		return ""
	}
	return string(v)
}
