package model

import (
	"reflect"
	"testing"
)

func TestGroupCatalogLabels(t *testing.T) {
	previous := groupCatalogRuntime.Swap(nil)
	t.Cleanup(func() { groupCatalogRuntime.Store(previous) })
	names := []string{"old-id", "empty", "unknown"}
	if got := GroupCatalogLabels(names); got == nil || len(got) != 0 {
		t.Fatalf("unloaded catalog: %v", got)
	}
	catalog := map[string]GroupCatalogEntry{
		"old-id": {Label: "Market name", Exclusive: true, Description: "private", Badges: []string{"traceable"}},
		"empty":  {Platform: "openai"},
		"other":  {Label: "Not listed"},
	}
	groupCatalogRuntime.Store(&catalog)
	want := map[string]GroupCatalogEntry{"old-id": {Label: "Market name"}}
	if got := GroupCatalogLabels(names); !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected label projection: %#v", got)
	}
}
