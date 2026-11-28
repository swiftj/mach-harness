package redact

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
)

// RulesDigest is the SHA-256 of the rules an event is kept by when it is stored (Allow,
// RequiredIDs, Enums), written out in a fixed order. The index is rebuilt when Version changes;
// RulesDigestForVersion beside Version records the rules that Version was set for, and a test fails
// when they differ, so a key added to the allow-list without a new Version cannot leave an index of
// events stripped under the old rules.
func RulesDigest() string {
	var b strings.Builder
	var shape func(s *Shape)
	shape = func(s *Shape) {
		switch s.kind {
		case shapeScalar:
			b.WriteString("s")
		case shapeList:
			b.WriteString("[")
			shape(s.elem)
			b.WriteString("]")
		case shapeMap:
			b.WriteString("<")
			shape(s.elem)
			b.WriteString(">")
		case shapeObject:
			b.WriteString("{")
			for _, k := range sortedKeys(s.keys) {
				b.WriteString(strconv.Quote(k) + ":")
				shape(s.keys[k])
				b.WriteString(",")
			}
			b.WriteString("}")
		}
	}
	for _, k := range sortedKeys(Allow) {
		b.WriteString("allow " + strconv.Quote(k) + " ")
		shape(Allow[k])
		b.WriteString("\n")
	}
	for _, k := range sortedKeys(RequiredIDs) {
		b.WriteString("ids " + strconv.Quote(k) + " " + strings.Join(RequiredIDs[k], ",") + "\n")
	}
	for _, k := range sortedKeys(Enums) {
		for _, f := range sortedKeys(Enums[k]) {
			b.WriteString("enum " + strconv.Quote(k) + " " + strconv.Quote(f) + " " + strings.Join(Enums[k][f], ",") + "\n")
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
