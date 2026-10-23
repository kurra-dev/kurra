// Package wirecheck reports struct fields that were left unwired. A struct of
// dependencies marks each field `wire:"required"` or `wire:"optional"`; the
// process that fills the struct asks Missing which required fields are still
// unset before it starts serving, instead of discovering a nil at request time.
//
// Only forgotten assignments are caught. A required field that is set to a
// non-nil wrapper around a nil value looks wired.
package wirecheck

import "reflect"

// Tag is the struct tag key.
const Tag = "wire"

// Tag values.
const (
	Required = "required"
	Optional = "optional"
)

// Missing returns the names of the fields of s that are tagged required and
// unset, in declaration order. s may be a struct or a pointer to one; anything
// else, and a nil pointer, yields nil.
//
// A field is unset when it is a nil pointer, map, slice, func, channel or
// interface. An interface holding a value is unset when that value is itself
// one of those and nil, so a typed nil pointer stored in an interface counts.
// Every other value, a struct held by an interface included, is set.
func Missing(s any) []string {
	return collect(s, func(f reflect.StructField, v reflect.Value) bool {
		return f.Tag.Get(Tag) == Required && unset(v)
	})
}

// Unclassified returns the names of the fields of s whose wire tag is absent
// or is neither "required" nor "optional". The value must match exactly, so a
// typo or an option such as "required,x" is reported.
func Unclassified(s any) []string {
	return collect(s, func(f reflect.StructField, _ reflect.Value) bool {
		switch f.Tag.Get(Tag) {
		case Required, Optional:
			return false
		}
		return true
	})
}

// Misplaced returns the names of the fields of s tagged required whose type
// cannot be checked for being unset: anything but an interface, pointer, map,
// func or channel. A slice is rejected too: Missing would treat a nil slice as
// unset, but an empty one is a legitimate value for every slice field.
func Misplaced(s any) []string {
	return collect(s, func(f reflect.StructField, _ reflect.Value) bool {
		if f.Tag.Get(Tag) != Required {
			return false
		}
		switch f.Type.Kind() {
		case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Func, reflect.Chan:
			return false
		}
		return true
	})
}

// collect returns the names of the fields of s for which pick is true.
func collect(s any, pick func(reflect.StructField, reflect.Value) bool) []string {
	v := reflect.ValueOf(s)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	var names []string
	t := v.Type()
	for i := range t.NumField() {
		if f := t.Field(i); pick(f, v.Field(i)) {
			names = append(names, f.Name)
		}
	}
	return names
}

// unset reports whether v holds nothing. The kind is checked before IsNil,
// which panics on any other kind.
func unset(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	case reflect.Interface:
		return v.IsNil() || unset(v.Elem())
	}
	return false
}
