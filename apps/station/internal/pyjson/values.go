package pyjson

// GetOr is dict.get(key, default): the value when the key is there (even None), else def.
func (m *Map) GetOr(key string, def any) any {
	if m == nil {
		return def
	}
	if v, ok := m.vals[key]; ok {
		return v
	}
	return def
}

// Equal is Python's == between two values read from JSON: numbers by value (1 == 1.0, and True == 1, False == 0), strings,
// None, and lists and dicts item by item (dicts regardless of order).
func Equal(a, b any) bool {
	a, b = norm(a), norm(b)
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Map:
		y, ok := b.(*Map)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.Keys() {
			if !y.Has(k) || !Equal(x.Get(k), y.Get(k)) {
				return false
			}
		}
		return true
	}
	return false
}

// number is a value Python compares as a number: int, float and bool.
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// JSONDecodeError is what json.loads raises (a ValueError) for text that is not JSON.
type JSONDecodeError struct{ Msg string }

func (e *JSONDecodeError) Error() string  { return e.Msg }
func (e *JSONDecodeError) PyName() string { return "JSONDecodeError" }
