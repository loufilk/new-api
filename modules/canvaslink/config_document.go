package canvaslink

import (
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/tidwall/gjson"
)

// Never echo an option value, member name, decoder error or secret.
var errCanvasDocument = errors.New("invalid canvas link configuration")

// Inspect the original document, not a map (which already lost duplicate
// names). Call only after common.Unmarshal has validated the JSON syntax.
// Opaque objects keep case-sensitive keys; known fields must use their exact
// JSON names, not the case-insensitive aliases a struct decoder may accept.
func validCanvasDocument(v gjson.Result, schema reflect.Type, depth int) bool {
	if depth > 32 || schema != nil && !v.IsObject() {
		return false
	}
	if v.Type != gjson.JSON {
		return v.Type != gjson.String || !strings.ContainsRune(v.Str, utf8.RuneError)
	}
	seen := make(map[string]bool)
	ok := true
	v.ForEach(func(key, value gjson.Result) bool {
		if v.IsObject() {
			if seen[key.Str] || strings.ContainsRune(key.Str, utf8.RuneError) {
				ok = false
				return false
			}
			seen[key.Str] = true
		}
		var child reflect.Type
		if schema != nil {
			for i := range schema.NumField() {
				f := schema.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if !strings.EqualFold(name, key.Str) {
					continue
				}
				if name != key.Str {
					ok = false
					return false
				}
				// A nil list pointer (omitted or null) does not supply a list.
				// [] is an explicit edit; reject null entries before cleanList.
				if f.Type == reflect.TypeFor[*[]string]() && value.Type != gjson.Null && !canvasStringList(value) {
					ok = false
					return false
				}
				if f.Type == reflect.TypeFor[*storedTextToken]() {
					child = reflect.TypeFor[storedTextToken]()
				}
				break
			}
		}
		ok = validCanvasDocument(value, child, depth+1)
		return ok
	})
	return ok
}

// The typed decoder accepts null in place of strings. Do not let that
// normalize an ambiguous entry to an empty or unrestricted list.
func canvasStringList(list gjson.Result) bool {
	return list.IsArray() && !slices.ContainsFunc(list.Array(), func(v gjson.Result) bool {
		return v.Type != gjson.String
	})
}

// The caller keeps the original per-route MaxBytesReader limit.
func decodeCanvasEdit[T any](r io.Reader, req *T) bool {
	raw, err := io.ReadAll(r)
	return err == nil && utf8.Valid(raw) && common.Unmarshal(raw, req) == nil &&
		validCanvasDocument(gjson.ParseBytes(raw), reflect.TypeFor[T](), 0)
}

// Only the primary's original CAS value may supply extensions. Never put
// opaque fields in runtime Config, admin views, audits or the request DTO.
// The normal V1 encoder remains the authority for every known field.
func preserveCanvasExtensions(previous, next string) (string, error) {
	var old, fresh map[string]common.RawMessage
	if !utf8.ValidString(previous) || common.UnmarshalJsonStr(previous, &old) != nil ||
		!validCanvasDocument(gjson.Parse(previous), reflect.TypeFor[storedConfig](), 0) ||
		common.UnmarshalJsonStr(next, &fresh) != nil || fresh == nil {
		return "", errCanvasDocument
	}
	for _, name := range []string{"enabled", "site_url", "token_name", "code_ttl_seconds"} {
		if string(old[name]) == "null" {
			return "", errCanvasDocument
		}
	}
	for _, name := range []string{"redirect_uris", "allowed_groups", "secret_digests"} {
		raw, present := old[name]
		if present && !(name == "secret_digests" && string(raw) == "null") && !canvasStringList(gjson.ParseBytes(raw)) {
			return "", errCanvasDocument
		}
	}
	before, err := decodeLegacyCanvasGroups(old["canvas_groups"])
	after, nextErr := decodeLegacyCanvasGroups(fresh["canvas_groups"])
	if err != nil || nextErr != nil || (before == nil) != (after == nil) || !slices.Equal(before, after) {
		return "", errCanvasDocument
	}
	extendedText := false
	if raw, present := old["text_token"]; present {
		var text, replacement map[string]common.RawMessage
		if common.Unmarshal(raw, &text) != nil || text == nil ||
			common.Unmarshal(fresh["text_token"], &replacement) != nil || replacement == nil {
			return "", errCanvasDocument
		}
		// Historical V1 writes either no text_token or this complete shape.
		if !gjson.ParseBytes(text["enabled"]).IsBool() || gjson.ParseBytes(text["name"]).Type != gjson.String ||
			!canvasStringList(gjson.ParseBytes(text["models"])) {
			return "", errCanvasDocument
		}
		maps.Copy(text, replacement)
		if len(text) != len(replacement) {
			extendedText = true
			fresh["text_token"], err = common.Marshal(text)
			if err != nil {
				return "", errCanvasDocument
			}
		}
	}
	maps.Copy(old, fresh)
	// A union is larger than the new record only if the old one contributed
	// a member. Leave ordinary V1 writes byte-for-byte on the normal encoder.
	if !extendedText && len(old) == len(fresh) {
		return next, nil
	}
	encoded, err := common.Marshal(old)
	if err != nil {
		return "", errCanvasDocument
	}
	return string(encoded), nil
}
