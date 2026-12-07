package jsplugin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandalonePluginPolicyRejectsScheduledHooksBeforeActivationAndReload(t *testing.T) {
	scheduled := compileProviderPlugin(t, simpleRelay, `export function scheduled() { return {next: 60}; }`)
	plain := compileProviderPlugin(t, simpleRelay, "")
	registry := NewRegistry()
	require.NoError(t, registry.ReplaceOverrides([]*LoadedPlugin{plain}))
	require.NoError(t, registry.RejectUntrackedScheduledHooks())
	before := registry.Generation()
	require.ErrorIs(t, registry.ValidateRuntimePlugin(scheduled), errUntrackedScheduledHook)
	require.ErrorIs(t, registry.ReplaceOverrides([]*LoadedPlugin{scheduled}), errUntrackedScheduledHook)
	assert.Same(t, before, registry.Generation(), "a rejected scheduled hook must not replace serving plugins")
	require.NoError(t, registry.SetGenerationPreparer(nil))
	require.ErrorIs(t, registry.ReplaceOverrides([]*LoadedPlugin{scheduled}), errUntrackedScheduledHook, "router rebuilding must not remove the runtime policy")

	legacy := NewRegistry()
	require.NoError(t, legacy.ReplaceOverrides([]*LoadedPlugin{scheduled}))
	require.ErrorIs(t, legacy.RejectUntrackedScheduledHooks(), errUntrackedScheduledHook)
	require.Len(t, legacy.Generation().Plugins(), 1)
	assert.True(t, legacy.Generation().Plugins()[0].HasProviderHook("scheduled"), "combined behavior is unchanged")
}
