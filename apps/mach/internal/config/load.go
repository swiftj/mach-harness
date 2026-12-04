package config

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"reflect"
	"strings"

	"mach/internal/store"
)

// A wrong setting never stops MACH. Read takes each setting the file gives on its own: one of the wrong JSON type
// keeps its default and is reported as a Problem, and every other setting is read as given. A map setting is read entry
// by entry, so one bad entry is left out and reported while the others are kept; a map or a list the file gives replaces
// the default whole. Only a file that is not JSON at all, or not an object of settings, is an error.

// Problem is one setting in the file that could not be used because it is the wrong type.
type Problem struct {
	Setting string // the dotted path, as "factory.max_parallel"
	Found   string // what the file holds there, as JSON (cut short when long)
	Want    string // what the setting must be: "a whole number", "true or false", ...
	Default string // the default used instead, as JSON; "" for an entry of a map, which is left out
}

// Sentence is the problem said to a person, with what to do about it.
func (p Problem) Sentence() string {
	used := "so MACH uses its default, " + p.Default
	if p.Default == "" {
		used = "so MACH leaves it out"
	}
	return fmt.Sprintf("%s in .factory/config.json is %s, which is not %s, %s. Fix it, or remove it to use the default.",
		p.Setting, p.Found, p.Want, used)
}

func (p Problem) String() string { return p.Sentence() }

// Read is the project's settings, as Load gives them, and the problems with the settings the file gives. A project
// with no settings file has the defaults and no problems. A file that is not JSON, or not a JSON object, is an error
// that names it and says what to do.
func Read(project string) (*Config, []Problem, error) {
	c := Default()
	path := store.In(project).Config()
	data, err := os.ReadFile(path)
	if store.Missing(err) {
		return c, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading the settings file %s: %w", path, err)
	}
	raw := jsontext.Value(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if !raw.IsValid(jsontext.AllowDuplicateNames(true)) || raw.Kind() != '{' {
		return nil, nil, fmt.Errorf("the settings file %s is not a JSON object of settings, so MACH cannot read it. "+
			"Fix the file (or remove it to use the defaults), then try again", path)
	}
	var problems []Problem
	decode(reflect.ValueOf(c).Elem(), raw, "", &problems)
	return c, problems, nil
}

var (
	restType   = reflect.TypeFor[store.Rest]()
	valueType  = reflect.TypeFor[jsontext.Value]()
	unmarshal1 = reflect.TypeFor[json.Unmarshaler]()
	unmarshal2 = reflect.TypeFor[json.UnmarshalerFrom]()
)

// decode reads raw into v, which holds the default. A struct is read member by member, the members it has no field for
// kept in its Rest; a map entry by entry into a new map; anything else whole, into a new value.
func decode(v reflect.Value, raw jsontext.Value, path string, problems *[]Problem) {
	t := v.Type()
	if raw.Kind() == 'n' && t != valueType && t.Kind() != reflect.Pointer {
		return // null: not given, the default stands (0.38.1 read a null setting as a missing one)
	}
	custom := reflect.PointerTo(t).Implements(unmarshal1) || reflect.PointerTo(t).Implements(unmarshal2)
	switch {
	case t.Kind() == reflect.Struct && !custom:
		names, members, ok := object(raw)
		if !ok {
			*problems = append(*problems, problem(path, raw, v))
			return
		}
		rest := store.Rest{}
		known := map[string]bool{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if f.Type == restType || name == "-" || !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			known[name] = true
			if member, in := members[name]; in {
				decode(v.Field(i), member, join(path, name), problems)
			}
		}
		for _, name := range names {
			if !known[name] {
				rest[name] = members[name]
			}
		}
		if field, ok := t.FieldByName("Rest"); ok && field.Type == restType {
			if len(rest) == 0 {
				rest = nil
			}
			v.FieldByIndex(field.Index).Set(reflect.ValueOf(rest))
		}
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && !custom:
		names, members, ok := object(raw)
		if !ok {
			*problems = append(*problems, problem(path, raw, v))
			return
		}
		m := reflect.MakeMapWithSize(t, len(names))
		for _, name := range names {
			item := reflect.New(t.Elem())
			if err := store.Unmarshal(members[name], item.Interface()); err != nil {
				p := problem(join(path, name), members[name], item.Elem())
				p.Default = ""
				*problems = append(*problems, p)
				continue
			}
			m.SetMapIndex(reflect.ValueOf(name).Convert(t.Key()), item.Elem())
		}
		v.Set(m)
	default:
		fresh := reflect.New(t)
		if err := store.Unmarshal(raw, fresh.Interface()); err != nil {
			*problems = append(*problems, problem(path, raw, v))
			return
		}
		v.Set(fresh.Elem())
	}
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// problem is a setting of the wrong type, v its default.
func problem(path string, raw jsontext.Value, v reflect.Value) Problem {
	found := string(raw)
	if c := raw.Clone(); c.Compact() == nil {
		found = string(c)
	}
	if len(found) > 60 {
		found = found[:57] + "..."
	}
	shown, err := store.Marshal(v.Interface())
	def := strings.TrimSpace(string(shown))
	if err == nil {
		value := jsontext.Value(shown)
		if value.Compact() == nil {
			def = string(value)
		}
	}
	if len(def) > 80 {
		def = def[:77] + "..."
	}
	return Problem{Setting: path, Found: found, Want: want(v.Type()), Default: def}
}

// want says what a value of type t is, for a person.
func want(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.String:
		return "text"
	case reflect.Slice, reflect.Array:
		if t == valueType {
			return "a usable value"
		}
		return "a list of " + plural(want(t.Elem()))
	case reflect.Map, reflect.Struct:
		return "an object"
	case reflect.Pointer:
		return want(t.Elem()) + " or null"
	}
	return "a usable value"
}

func plural(what string) string {
	switch what {
	case "text":
		return "text values"
	case "true or false":
		return "true or false values"
	}
	for _, a := range []string{"a ", "an "} {
		if strings.HasPrefix(what, a) {
			what = strings.TrimPrefix(what, a)
			if !strings.HasSuffix(what, "s") && !strings.Contains(what, " or ") {
				what += "s"
			}
			return what
		}
	}
	return what
}

// object is a JSON object's member names in the order written, and its members; false when raw is not an object.
func object(raw jsontext.Value) (names []string, members map[string]jsontext.Value, ok bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowDuplicateNames(true))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil, nil, false
	}
	members = map[string]jsontext.Value{}
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, nil, false
		}
		name := tok.String()
		value, err := dec.ReadValue()
		if err != nil {
			return nil, nil, false
		}
		if _, seen := members[name]; !seen {
			names = append(names, name)
		}
		members[name] = value.Clone()
	}
	return names, members, true
}
