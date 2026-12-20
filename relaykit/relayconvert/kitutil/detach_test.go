package kitutil

import (
	"encoding/json"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type detachTestItem struct {
	Name string
	Raw  json.RawMessage
}

type detachTestStruct struct {
	Map   map[string]string
	Items []detachTestItem
	Ptr   *string
	Any   any
	Raw   json.RawMessage
}

func TestDetachStringsAndBytes(t *testing.T) {
	ptrStr := "pointer-value"
	ifaceStr := "interface-value"
	orig := detachTestStruct{
		Map: map[string]string{"key-one": "val-one"},
		Items: []detachTestItem{
			{Name: "item-name", Raw: json.RawMessage(`{"a":1}`)},
		},
		Ptr: &ptrStr,
		Any: ifaceStr,
		Raw: json.RawMessage(`{"top":true}`),
	}

	got := DetachStringsAndBytes(orig)
	assert.Equal(t, orig, got)

	require.NotNil(t, got.Ptr)
	assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.StringData(*orig.Ptr))), uintptr(unsafe.Pointer(unsafe.StringData(*got.Ptr))))
	assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.SliceData(orig.Raw))), uintptr(unsafe.Pointer(unsafe.SliceData(got.Raw))))
	assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.StringData(orig.Items[0].Name))), uintptr(unsafe.Pointer(unsafe.StringData(got.Items[0].Name))))
	assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.SliceData(orig.Items[0].Raw))), uintptr(unsafe.Pointer(unsafe.SliceData(got.Items[0].Raw))))

	gotIface, ok := got.Any.(string)
	require.True(t, ok)
	assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.StringData(ifaceStr))), uintptr(unsafe.Pointer(unsafe.StringData(gotIface))))

	for k, v := range orig.Map {
		gotV, exists := got.Map[k]
		require.True(t, exists)
		assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.StringData(v))), uintptr(unsafe.Pointer(unsafe.StringData(gotV))))
	}
	for k := range got.Map {
		assert.NotEqual(t, uintptr(unsafe.Pointer(unsafe.StringData("key-one"))), uintptr(unsafe.Pointer(unsafe.StringData(k))))
	}
}
