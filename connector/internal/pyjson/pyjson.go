// Package pyjson reads and writes JSON the way the Python of the machine
// client does: objects keep the order of their keys (a Python `dict`),
// numbers stay exact (integers without limit, floats rendered by `repr`),
// and writing follows `json.dumps(..., ensure_ascii=False, indent=…)` byte
// for byte. The operations return `--json` and lines formatted with `str()`:
// the port must keep the same bytes.
//
// Values: nil, bool, json.Number, string, []any, *Object. When writing, the
// usual Go types (int, int64, float64, []string, sorted map[string]any) are
// accepted too.
//
// Split by responsibility: this file carries the Object type. See read.go
// (Load, raw JSON), semantics.go (the isinstance tests and str()/repr()
// of Python) and write.go (Dumps).
package pyjson

// Object: a JSON object whose keys keep their order (Python dict).
type Object struct {
	keys   []string
	values map[string]any
}

// New: an empty object.
func New() *Object { return &Object{values: map[string]any{}} }

// O builds an object from key, value pairs, in order.
func O(pairs ...any) *Object {
	o := New()
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

// Set sets a value; a key already there keeps its place (like a dict).
func (o *Object) Set(k string, v any) {
	if _, ok := o.values[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.values[k] = v
}

// Get: the value, nil if missing (`dict.get`).
func (o *Object) Get(k string) any {
	if o == nil {
		return nil
	}
	return o.values[k]
}

// Has: is the key there?
func (o *Object) Has(k string) bool {
	if o == nil {
		return false
	}
	_, ok := o.values[k]
	return ok
}

// Del removes a key.
func (o *Object) Del(k string) {
	if !o.Has(k) {
		return
	}
	delete(o.values, k)
	for i, c := range o.keys {
		if c == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// Keys: the keys in order.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return append([]string(nil), o.keys...)
}

// Len: the number of keys.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// MarshalJSON: to send an Object through encoding/json (order kept).
func (o *Object) MarshalJSON() ([]byte, error) { return []byte(Dumps(o, -1)), nil }
