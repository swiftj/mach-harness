package testkit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mach/internal/store"
)

// Redigest records the digests of a ticket's evidence again. A fixture's logs hold this machine's paths in place of
// its placeholders, so their bytes are not the ones 0.38.1 hashed, and a check that the evidence is unchanged since
// verification (review's start, merge) would find every log altered. Redigest goes through every JSON record in the
// ticket's evidence folder (summary.json, results.json, and those of earlier rounds under previous-N/) and, in each
// object that names a "file" beside the record with a "sha256", writes the file's SHA-256 as it is now (and its size,
// where the object has "bytes"). Nothing else in a record changes.
func (p *Project) Redigest(ticket string) {
	p.T.Helper()
	evidence := store.In(p.Dir).Ticket(ticket, "evidence")
	err := filepath.WalkDir(evidence, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && path == evidence {
				return filepath.SkipAll // no evidence yet: nothing to record
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || !jsontext.Value(data).IsValid() {
			return err // a record that is not JSON is left for the test to find
		}
		out := redigest(jsontext.Value(bytes.TrimSpace(data)), filepath.Dir(path))
		if err := out.Indent(jsontext.WithIndent("  ")); err != nil {
			return err
		}
		return store.WriteFile(path, append(out, '\n'), 0o644)
	})
	if err != nil {
		p.T.Fatalf("testkit: recording the evidence digests of %s again: %v", ticket, err)
	}
}

// redigest is the value with every {"file", "sha256"} object's digest made again from the file in dir.
func redigest(v jsontext.Value, dir string) jsontext.Value {
	switch v.Kind() {
	case '[':
		dec := jsontext.NewDecoder(bytes.NewReader(v))
		dec.ReadToken()
		out := []byte{'['}
		for i := 0; dec.PeekKind() != ']'; i++ {
			item, err := dec.ReadValue()
			if err != nil {
				return v
			}
			if i > 0 {
				out = append(out, ',')
			}
			out = append(out, redigest(bytes.Clone(item), dir)...)
		}
		return append(out, ']')
	case '{':
		type member struct {
			name  string
			value jsontext.Value
		}
		dec := jsontext.NewDecoder(bytes.NewReader(v))
		dec.ReadToken()
		var members []member
		index := map[string]int{}
		for dec.PeekKind() != '}' {
			tok, err := dec.ReadToken()
			if err != nil {
				return v
			}
			name := tok.String()
			value, err := dec.ReadValue()
			if err != nil {
				return v
			}
			index[name] = len(members)
			members = append(members, member{name, redigest(bytes.Clone(value), dir)})
		}
		fi, hasFile := index["file"]
		si, hasSum := index["sha256"]
		if hasFile && hasSum && members[fi].value.Kind() == '"' {
			name, _ := jsontext.AppendUnquote(nil, members[fi].value)
			if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(string(name)))); err == nil {
				sum := sha256.Sum256(data)
				members[si].value = jsontext.Value(`"` + hex.EncodeToString(sum[:]) + `"`)
				if bi, ok := index["bytes"]; ok {
					members[bi].value = jsontext.Value(strconv.Itoa(len(data)))
				}
			}
		}
		out := []byte{'{'}
		for i, m := range members {
			if i > 0 {
				out = append(out, ',')
			}
			out, _ = jsontext.AppendQuote(out, m.name)
			out = append(out, ':')
			out = append(out, m.value...)
		}
		return append(out, '}')
	}
	return v
}
