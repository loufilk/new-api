package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// These unit fixtures contain synthetic settings only. Do not run in parallel:
// the registered option manager and scoped-target pointer are process globals.
func preservePluginSnapshotFixture(t *testing.T) {
	t.Helper()
	preserveIngressPinTestPolicy(t)
	var old []byte
	var marshalErr error
	config.Snapshot(config.GlobalConfig, operation_setting.GetQuotaSetting(), func(q *operation_setting.QuotaSetting) operation_setting.QuotaSetting {
		old, marshalErr = common.Marshal(request_plugin_setting.GetInstances())
		return operation_setting.QuotaSetting{OutputReserveMode: q.OutputReserveMode}
	})
	require.NoError(t, marshalErr)
	t.Cleanup(func() { setPluginSnapshotFixture(t, string(old)) })
	setPluginSnapshotFixture(t, `[]`)
	setIngressPinTestMode(t, "off")
	require.NoError(t, ConfigureTextOutputReservationTargets("7:chat,7:responses,7:claude"))
}

func setPluginSnapshotFixture(t *testing.T, raw string) {
	t.Helper()
	found, err := config.GlobalConfig.Update("request_plugin_setting", map[string]string{"instances": raw})
	require.NoError(t, err)
	require.True(t, found)
}

func TestTextOutputReservationPluginSnapshotRejectsAnyEnabledInstance(t *testing.T) {
	for _, protocol := range []struct {
		path   string
		format types.RelayFormat
	}{
		{"/v1/chat/completions", types.RelayFormatOpenAI},
		{"/v1/responses", types.RelayFormatOpenAIResponses},
		{"/v1/messages", types.RelayFormatClaude},
	} {
		for _, tc := range []struct{ name, instances string }{
			{"global unresolved", `[{"id":"fixture","plugin":"not-loaded","enabled":true,"global":true}]`},
			{"other group and model", `[{"enabled":true,"groups":["elsewhere"],"models":["other-model"]}]`},
			{"channel-only placement", `[{"enabled":true,"global":false}]`},
			{"plugin scope", `[{"enabled":true,"plugin_scope":{"models":["other-model"],"channel_types":[999]}}]`},
			{"enabled after disabled", `[{"enabled":false},{"enabled":true}]`},
		} {
			t.Run(protocol.path+"/"+tc.name, func(t *testing.T) {
				preservePluginSnapshotFixture(t)
				setPluginSnapshotFixture(t, tc.instances)
				serveIngressPinFixture(t, http.MethodPost, protocol.path, 7, 11, func(c *gin.Context) {
					_, _, err := PinTextOutputReservationIngress(c, protocol.format)
					require.ErrorIs(t, err, errTextOutputReservationIngressPlugins)
					require.Equal(t, "scoped text output reservation cannot admit enabled request plugins", err.Error())
					allowed, err := PinnedTextOutputReservationRequestPluginGate(c, protocol.format, 7, 11)
					require.False(t, allowed)
					require.ErrorIs(t, err, errTextOutputReservationIngressPlugins)
				})
			})
		}
	}
}

func TestTextOutputReservationPluginSnapshotIsRequestBoundNotLive(t *testing.T) {
	for _, tc := range []struct {
		name, initial, next string
		initialEnabled      bool
	}{
		{"empty then enabled", `[]`, `[{"enabled":true}]`, false},
		{"disabled then enabled", `[{"enabled":false}]`, `[{"enabled":true}]`, false},
		{"enabled then disabled", `[{"enabled":true}]`, `[{"enabled":false}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preservePluginSnapshotFixture(t)
			setPluginSnapshotFixture(t, tc.initial)
			check := func(c *gin.Context, enabled bool) {
				mode, selected, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
				if enabled {
					require.ErrorIs(t, err, errTextOutputReservationIngressPlugins)
				} else {
					require.NoError(t, err)
					require.Equal(t, "enforce", mode)
					require.True(t, selected)
				}
				allowed, err := PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
				require.Equal(t, !enabled, allowed)
				if enabled {
					require.ErrorIs(t, err, errTextOutputReservationIngressPlugins)
				} else {
					require.NoError(t, err)
				}
			}
			serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
				check(c, tc.initialEnabled)
				setPluginSnapshotFixture(t, tc.next)
				// Mode, targets and plugin state all remain the original snapshot.
				setIngressPinTestMode(t, "observe")
				require.NoError(t, ConfigureTextOutputReservationTargets("8:chat"))
				parent := c.Request.Context()
				derived, cancel := context.WithCancel(parent)
				defer cancel()
				c.Request = c.Request.WithContext(derived)
				check(c, tc.initialEnabled)
				c.Request = c.Request.WithContext(parent)
				check(c, tc.initialEnabled)
			})
			setIngressPinTestMode(t, "off")
			require.NoError(t, ConfigureTextOutputReservationTargets("7:chat"))
			serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
				check(c, !tc.initialEnabled)
			})
		})
	}
}

func TestTextOutputReservationPluginSnapshotDoesNotSelectLegacyRequests(t *testing.T) {
	for _, tc := range []struct{ name, targets, mode string }{
		{"other owner", "8:chat", "off"},
		{"other protocol", "7:responses", "off"},
		{"no targets", "", "off"},
		{"global observe", "7:chat", "observe"},
		{"global enforce", "7:chat", "enforce"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preservePluginSnapshotFixture(t)
			require.NoError(t, ConfigureTextOutputReservationTargets(tc.targets))
			setIngressPinTestMode(t, tc.mode)
			setPluginSnapshotFixture(t, `[{"enabled":true,"global":true}]`)
			serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
				mode, selected, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
				require.NoError(t, err)
				require.Equal(t, tc.mode, mode)
				require.False(t, selected)
				negativePlan, err := PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
				require.NoError(t, err)
				require.False(t, negativePlan, "the ordinary plugin path must still execute")
			})
		})
	}
}

func TestTextOutputReservationPluginSnapshotRejectsMissingIdentityOrCorruption(t *testing.T) {
	preservePluginSnapshotFixture(t)
	serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
		allowed, err := PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
		require.False(t, allowed)
		require.ErrorIs(t, err, errTextOutputReservationIngressMissing)
		_, _, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.NoError(t, err)
		for _, identity := range [][2]int{{8, 11}, {7, 12}, {0, 11}, {7, 0}} {
			allowed, err = PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, identity[0], identity[1])
			require.False(t, allowed)
			require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		}
		allowed, err = PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatClaude, 7, 11)
		require.False(t, allowed)
		require.ErrorIs(t, err, errTextOutputReservationIngressIdentity)
		original := c.MustGet(textOutputReservationIngressKey).(textOutputReservationIngressDecision)
		unknown := original
		unknown.requestPluginsKnown = false
		for _, broken := range []any{nil, "none", &original, unknown} {
			c.Set(textOutputReservationIngressKey, broken)
			allowed, err = PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
			require.False(t, allowed)
			require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		}
		c.Set(textOutputReservationIngressKey, original)
		parent := c.Request.Context()
		for _, broken := range []context.Context{
			context.Background(),
			context.WithValue(parent, textOutputReservationIngressContextKey{}, "not-a-lineage"),
			context.WithValue(parent, textOutputReservationIngressContextKey{}, new(textOutputReservationIngressLineage)),
		} {
			c.Request = c.Request.WithContext(broken)
			allowed, err = PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
			require.False(t, allowed)
			require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		}
		c.Request = c.Request.WithContext(parent)
		allowed, err = PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
		require.True(t, allowed)
		require.NoError(t, err)
	})
}

func TestTextOutputReservationPluginSnapshotCannotMoveAcrossSameIdentityRequests(t *testing.T) {
	preservePluginSnapshotFixture(t)
	var first textOutputReservationIngressDecision
	serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
		_, _, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.NoError(t, err)
		first = c.MustGet(textOutputReservationIngressKey).(textOutputReservationIngressDecision)
	})
	serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
		_, _, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.NoError(t, err)
		c.Set(textOutputReservationIngressKey, first)
		allowed, err := PinnedTextOutputReservationRequestPluginGate(c, types.RelayFormatOpenAI, 7, 11)
		require.False(t, allowed)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
	})
}
