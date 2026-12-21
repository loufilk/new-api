package kitutil

import (
	"bytes"
	"reflect"
	"strings"
)

type detachVisitKey struct {
	ptr uintptr
	typ reflect.Type
}

// DetachStringsAndBytes returns a copy of v with every string replaced by
// strings.Clone and every byte slice (including named types such as
// json.RawMessage) replaced by bytes.Clone, walking pointers, structs, slices,
// arrays, maps, and interfaces. Unexported (unsettable) struct fields are
// copied as they are and may still share memory with the original backing
// array; for the relay request DTOs this is acceptable because their only
// unexported fields (ToolCallRequest.raw and Message.parsedContent) sit under
// fields that WithoutPayload drops before detaching.
func DetachStringsAndBytes[T any](v T) T {
	rv := reflect.ValueOf(&v).Elem()
	if !rv.IsValid() || (rv.Kind() == reflect.Interface && rv.IsNil()) {
		return v
	}
	detached := detachValue(rv, make(map[detachVisitKey]reflect.Value))
	return detached.Interface().(T)
}

func detachValue(v reflect.Value, seen map[detachVisitKey]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Invalid:
		return v
	case reflect.String:
		s := strings.Clone(v.String())
		if v.Type() == reflect.TypeFor[string]() {
			return reflect.ValueOf(s)
		}
		out := reflect.New(v.Type()).Elem()
		out.SetString(s)
		return out
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			out := reflect.New(v.Type()).Elem()
			out.SetBytes(bytes.Clone(v.Bytes()))
			return out
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := range v.Len() {
			out.Index(i).Set(detachValue(v.Index(i), seen))
		}
		return out
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			out.Index(i).Set(detachValue(v.Index(i), seen))
		}
		return out
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		key := detachVisitKey{ptr: v.Pointer(), typ: v.Type()}
		if prev, ok := seen[key]; ok {
			return prev
		}
		out := reflect.New(v.Type().Elem())
		seen[key] = out
		out.Elem().Set(detachValue(v.Elem(), seen))
		return out
	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		out.Set(v)
		for i := range v.NumField() {
			field := out.Field(i)
			if field.CanSet() {
				field.Set(detachValue(v.Field(i), seen))
			}
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		key := detachVisitKey{ptr: v.Pointer(), typ: v.Type()}
		if prev, ok := seen[key]; ok {
			return prev
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		seen[key] = out
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(detachValue(iter.Key(), seen), detachValue(iter.Value(), seen))
		}
		return out
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(detachValue(v.Elem(), seen))
		return out
	default:
		return v
	}
}
