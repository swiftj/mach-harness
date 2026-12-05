package product

import (
	"bytes"

	"mach/internal/store"
)

// Kept is a member of a record that 0.38.1 wrote in some records (with a value, or null) and left out of others, as a
// dict-shaped record gained keys one write at a time (the hand-off ledger's slices and seen rows, its published sets).
// It remembers which: a record read and written back holds the key exactly as it was read, null included, and leaves
// out a key that was not there. Give the field `json:",omitzero"`.
//
// A nil pointer or a plain `omitempty` would write a null as no key; a plain pointer would write a missing key as
// null. Readers that do not care use Ptr or Value; a writer says which form 0.38.1 wrote at that step: Keep (the key,
// with the value or null) or Drop (no key).
type Kept[T any] struct {
	v     *T
	there bool
}

// Keep is the member written with the value p points at, or null when p is nil.
func Keep[T any](p *T) Kept[T] { return Kept[T]{v: p, there: true} }

// KeepValue is the member written with v.
func KeepValue[T any](v T) Kept[T] { return Kept[T]{v: &v, there: true} }

// Drop is the member left out of the record.
func Drop[T any]() Kept[T] { return Kept[T]{} }

// Ptr is the value, or nil when the member is null or not there.
func (k Kept[T]) Ptr() *T { return k.v }

// Value is the value, or T's zero value when the member is null or not there.
func (k Kept[T]) Value() T {
	if k.v == nil {
		var zero T
		return zero
	}
	return *k.v
}

// There reports whether the record holds the member (null counts).
func (k Kept[T]) There() bool { return k.there }

// IsZero is true when the member is not there, so `omitzero` leaves it out.
func (k Kept[T]) IsZero() bool { return !k.there }

// MarshalJSON writes the value, or null.
func (k Kept[T]) MarshalJSON() ([]byte, error) {
	if k.v == nil {
		return []byte("null"), nil
	}
	data, err := store.Marshal(k.v) // store's, so a Rest inside T is written too
	return bytes.TrimSpace(data), err
}

// UnmarshalJSON reads the value; null is read as there, with no value.
func (k *Kept[T]) UnmarshalJSON(data []byte) error {
	k.there, k.v = true, nil
	if string(data) == "null" {
		return nil
	}
	v := new(T)
	if err := store.Unmarshal(data, v); err != nil { // store's, so a Rest inside T is filled
		return err
	}
	k.v = v
	return nil
}
