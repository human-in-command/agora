// Reading raw JSON: ordered objects, numbers as json.Number.
package pyjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// ErrUnreadable: not JSON (json.loads would raise ValueError).
var ErrUnreadable = errors.New("unreadable JSON")

// Load: `json.loads`, ordered objects, numbers as json.Number. A single
// value, with at most whitespace around it.
func Load(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := read(d)
	if err != nil {
		return nil, ErrUnreadable
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrUnreadable
	}
	return v, nil
}

func read(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		switch x {
		case '{':
			o := New()
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return nil, err
				}
				key, ok := k.(string)
				if !ok {
					return nil, ErrUnreadable
				}
				v, err := read(d)
				if err != nil {
					return nil, err
				}
				o.Set(key, v)
			}
			if _, err := d.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			l := []any{}
			for d.More() {
				v, err := read(d)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			if _, err := d.Token(); err != nil {
				return nil, err
			}
			return l, nil
		}
		return nil, ErrUnreadable
	default:
		return x, nil
	}
}
