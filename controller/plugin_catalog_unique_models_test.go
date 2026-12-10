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

func TestPluginCatalogUniqueModelNamesPromotion(t *testing.T) {
	for _, distinct := range []int{15, 16, 17, 18} {
		t.Run(strconv.Itoa(distinct), func(t *testing.T) {
			want := make([]string, distinct)
			for i := range want {
				want[i] = "model-" + strconv.Itoa(distinct-i)
			}
			cut := min(16, distinct)
			next := []string{want[1], want[0], want[cut-1]}
			next = append(next, want[cut:]...)
			next = append(next, want[1], want[distinct-1])
			plugins := []*jsplugin.LoadedPlugin{
				pluginCatalogModelFixture(want[:cut]...),
				pluginCatalogModelFixture(next...),
			}
			if got := pluginCatalogUniqueModelNames(plugins); !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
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
		{name: "at_limit", size: 16, distinct: 16},
		{name: "past_limit", size: 17, distinct: 17},
		{name: "large", size: 4096, distinct: 4096},
		{name: "large_repeated", size: 4096, distinct: 8},
		{name: "large_repeated_at_limit", size: 4096, distinct: 16},
	} {
		plugins := make([]*jsplugin.LoadedPlugin, 4)
		for i := range plugins {
			start, end := i*tc.size/len(plugins), (i+1)*tc.size/len(plugins)
			names := make([]string, end-start)
			for j := range names {
				names[j] = "model-" + strconv.Itoa((start+j)%tc.distinct)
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
				pluginCatalogBenchmarkModelNamesBySet(plugins)
			}
		})
		b.Run(tc.name+"/hybrid", func(b *testing.B) {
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

// Keep the unconditional set from before the small-catalog fast path.
func pluginCatalogBenchmarkModelNamesBySet(plugins []*jsplugin.LoadedPlugin) []string {
	var models []string
	seen := make(map[string]struct{})
	for _, plugin := range plugins {
		for _, name := range plugin.Meta.Models {
			if _, exists := seen[name]; !exists {
				seen[name] = struct{}{}
				models = append(models, name)
			}
		}
	}
	return models
}
