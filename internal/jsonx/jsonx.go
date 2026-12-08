// Package jsonx holds the one rule every API response follows: a list is
// never null. Go encodes a nil slice as `null`, and the web calls `.length`
// and `.map` on lists straight away — one nil slice in a response blanked the
// whole app (영향 분석 결과, graph.coupled). Initialising every slice at every
// return site cannot be kept up by hand, so the writers run responses through
// EmptySlices instead and the rule holds for types not written yet.
package jsonx

import (
	"encoding"
	"encoding/json"
	"reflect"
)

var (
	marshalerType     = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// EmptySlices returns v with every nil slice reachable through structs,
// pointers, maps, slices, arrays and interfaces replaced by an empty one, so
// it encodes as [] instead of null. v itself is not modified: anything that
// changes is copied. Fields tagged omitempty stay omitted (an empty slice is
// as empty as a nil one). Types with their own MarshalJSON / MarshalText
// (json.RawMessage, time.Time, …) are left exactly as they are, and so are nil
// pointers, maps and interfaces — null there still means "absent".
func EmptySlices(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	out, changed := fill(rv)
	if !changed {
		return v
	}
	return out.Interface()
}

// fill returns a copy of v with nil slices emptied and whether anything changed.
func fill(v reflect.Value) (reflect.Value, bool) {
	t := v.Type()
	if t.Implements(marshalerType) || t.Implements(textMarshalerType) ||
		reflect.PointerTo(t).Implements(marshalerType) || reflect.PointerTo(t).Implements(textMarshalerType) {
		return v, false
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v, false
		}
		inner, changed := fill(v.Elem())
		if !changed {
			return v, false
		}
		out := reflect.New(t).Elem()
		out.Set(inner)
		return out, true
	case reflect.Pointer:
		if v.IsNil() {
			return v, false
		}
		inner, changed := fill(v.Elem())
		if !changed {
			return v, false
		}
		p := reflect.New(t.Elem())
		p.Elem().Set(inner)
		return p, true
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return v, false // []byte encodes as a base64 string, not a list
		}
		if v.IsNil() {
			return reflect.MakeSlice(t, 0, 0), true
		}
		return fillElems(v, reflect.MakeSlice(t, v.Len(), v.Len()))
	case reflect.Array:
		return fillElems(v, reflect.New(t).Elem())
	case reflect.Map:
		if v.IsNil() {
			return v, false
		}
		out := reflect.MakeMapWithSize(t, v.Len())
		changed := false
		for it := v.MapRange(); it.Next(); {
			e, c := fill(it.Value())
			changed = changed || c
			out.SetMapIndex(it.Key(), e)
		}
		if !changed {
			return v, false
		}
		return out, true
	case reflect.Struct:
		out := reflect.New(t).Elem()
		out.Set(v)
		changed := false
		for i := range t.NumField() {
			f := out.Field(i)
			if !f.CanSet() {
				continue // unexported (an unexported embedded struct's promoted fields are not reached)
			}
			e, c := fill(v.Field(i))
			if c {
				f.Set(e)
				changed = true
			}
		}
		if !changed {
			return v, false
		}
		return out, true
	}
	return v, false
}

// fillElems copies v's elements into out, filling each, and reports whether
// any element changed.
func fillElems(v, out reflect.Value) (reflect.Value, bool) {
	changed := false
	for i := range v.Len() {
		e, c := fill(v.Index(i))
		changed = changed || c
		out.Index(i).Set(e)
	}
	if !changed {
		return v, false
	}
	return out, true
}
