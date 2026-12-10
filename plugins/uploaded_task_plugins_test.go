package plugins

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task plugins under ops/task-plugins are installed by upload rather than
// embedded. Each one must compile, keep the key its directory names, stay
// clear of the built-in keys, and pass its golden fixture.
func TestUploadedTaskPluginsCompileAndPassFixtures(t *testing.T) {
	sources, err := filepath.Glob(filepath.Join("..", "ops", "task-plugins", "*", "plugin.js"))
	require.NoError(t, err)
	require.NotEmpty(t, sources)
	for _, sourcePath := range sources {
		dir := filepath.Dir(sourcePath)
		key := filepath.Base(dir)
		t.Run(key, func(t *testing.T) {
			source, err := os.ReadFile(sourcePath)
			require.NoError(t, err)
			plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: key, Version: "test"})
			require.NoError(t, err)
			assert.Equal(t, key, plugin.Meta.Key)
			assert.False(t, slices.Contains(expectedKeys, key), "uploaded plugin key %q collides with a built-in plugin", key)

			fixture, err := os.ReadFile(filepath.Join(dir, "fixture.json"))
			require.NoError(t, err)
			report, err := jsplugin.ReplayFixture(context.Background(), string(source), fixture)
			require.NoError(t, err)
			assert.Positive(t, report.Total)
			assert.Equal(t, report.Total, report.Passed)
		})
	}
}
