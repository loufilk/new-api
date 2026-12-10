package controller

import (
	"slices"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
)

func pluginCatalogModelFixture(models ...string) *jsplugin.LoadedPlugin {
	return &jsplugin.LoadedPlugin{Meta: jsplugin.Meta{Models: models}}
}

func TestPluginCatalogUniqueModelNames(t *testing.T) {
	for _, tc := range []struct {
		name    string
		plugins []*jsplugin.LoadedPlugin
		want    []string
	}{
		{name: "no plugins"},
		{name: "empty registry result", plugins: []*jsplugin.LoadedPlugin{}},
		{
			name: "plugins with no models",
			plugins: []*jsplugin.LoadedPlugin{
				pluginCatalogModelFixture(),
				pluginCatalogModelFixture([]string{}...),
			},
		},
		{
			name: "first occurrence within and across plugins",
			plugins: []*jsplugin.LoadedPlugin{
				pluginCatalogModelFixture("z", "a", "z"),
				pluginCatalogModelFixture(),
				pluginCatalogModelFixture("b", "a", "z", "c"),
			},
			want: []string{"z", "a", "b", "c"},
		},
		{
			name: "exact strings without normalization",
			plugins: []*jsplugin.LoadedPlugin{
				pluginCatalogModelFixture("model", "Model", "é", "e\u0301"),
				pluginCatalogModelFixture("Model", "", "é", ""),
			},
			want: []string{"model", "Model", "é", "e\u0301", ""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := pluginCatalogUniqueModelNames(tc.plugins)
			if (got == nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func BenchmarkPluginCatalogUniqueModelNames(b *testing.B) {
	for _, tc := range []struct {
		name     string
		size     int
		distinct int
	}{
		{name: "small", size: 8, distinct: 8},
		{name: "large", size: 4096, distinct: 4096},
		{name: "large_repeated", size: 4096, distinct: 8},
	} {
		plugins := make([]*jsplugin.LoadedPlugin, 4)
		for i := range plugins {
			names := make([]string, tc.size/len(plugins))
			for j := range names {
				names[j] = "model-" + strconv.Itoa((i*len(names)+j)%tc.distinct)
			}
			plugins[i] = pluginCatalogModelFixture(names...)
		}
		b.Run(tc.name+"/scan", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				pluginCatalogBenchmarkModelNamesByScan(plugins)
			}
		})
		b.Run(tc.name+"/set", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				pluginCatalogUniqueModelNames(plugins)
			}
		})
	}
}

// Keep the pre-change implementation for same-binary performance comparisons.
func pluginCatalogBenchmarkModelNamesByScan(plugins []*jsplugin.LoadedPlugin) []string {
	var models []string
	for _, plugin := range plugins {
		for _, name := range plugin.Meta.Models {
			if !slices.Contains(models, name) {
				models = append(models, name)
			}
		}
	}
	return models
}
