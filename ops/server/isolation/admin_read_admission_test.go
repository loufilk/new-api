package isolation

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// These source fixtures do not import the application or open a listener, DB,
// Redis connection, or worker. Existing router manifest tests separately bind
// the original handlers and verify their guest denial behavior.
func TestAdminReadAdmissionRequiresExactIsolatedRole(t *testing.T) {
	var manifest adminReadManifest
	require.NoError(t, json.Unmarshal([]byte(reviewedAdminReads), &manifest))
	require.NotEmpty(t, manifest.Routes)
	first := manifest.Routes[0]
	handler := adminReadHandlerScope + first.Handler
	for _, candidate := range [][2]string{
		{"", adminReadPilotScope}, {"combined", adminReadPilotScope}, {"slave", adminReadPilotScope},
		{"gateway", adminReadPilotScope}, {"worker", adminReadPilotScope}, {"admin", adminReadPilotScope},
		{" " + adminReadPilotRole, adminReadPilotScope}, {adminReadPilotRole, ""}, {adminReadPilotRole, "production"},
	} {
		gate, err := newAdminReadAdmission(candidate[0], candidate[1])
		require.ErrorIs(t, err, errAdminReadAdmission)
		require.False(t, gate.permits(first.Method, first.Path, handler))
	}
	var unopened adminReadAdmission
	require.False(t, unopened.permits(first.Method, first.Path, handler))
}

func TestAdminReadAdmissionBindsOriginalURIAndRegisteredHandler(t *testing.T) {
	gate, err := newAdminReadAdmission(adminReadPilotRole, adminReadPilotScope)
	require.NoError(t, err)
	var manifest adminReadManifest
	require.NoError(t, json.Unmarshal([]byte(reviewedAdminReads), &manifest))
	require.NotEmpty(t, manifest.Routes)
	for _, route := range manifest.Routes {
		t.Run(route.Path, func(t *testing.T) {
			handler := adminReadHandlerScope + route.Handler
			require.True(t, gate.permits(route.Method, route.Path, handler))
			require.True(t, gate.permits(route.Method, route.Path+"?search=one%20two&route=%2F", handler))
			for _, method := range []string{http.MethodHead, http.MethodOptions, http.MethodPost, "get"} {
				require.False(t, gate.permits(method, route.Path, handler), method)
			}
			for _, altered := range []string{
				"https://example.invalid" + route.Path, "/" + route.Path, "/." + route.Path,
				strings.ToUpper(route.Path), "/%61" + route.Path[2:], route.Path + "#fragment", route.Path + "-other",
			} {
				require.False(t, gate.permits(route.Method, altered, handler), altered)
			}
			require.False(t, gate.permits(route.Method, route.Path, ""), "no resolved handler")
			require.False(t, gate.permits(route.Method, route.Path, "fixture.plugin."+route.Handler), "same short name is not the same handler")
		})
	}
}

func TestInvalidAdminReadManifestPublishesNoPartialAdmission(t *testing.T) {
	var manifest adminReadManifest
	require.NoError(t, json.Unmarshal([]byte(reviewedAdminReads), &manifest))
	require.NotEmpty(t, manifest.Routes)
	first := manifest.Routes[0]
	duplicate := manifest
	duplicate.Routes = append(duplicate.Routes[:len(duplicate.Routes):len(duplicate.Routes)], first)
	duplicateJSON, err := json.Marshal(duplicate)
	require.NoError(t, err)
	for _, invalid := range []string{
		"", "null", reviewedAdminReads + "{}", string(duplicateJSON),
		strings.Replace(reviewedAdminReads, `"method": "GET"`, `"method": "POST"`, 1),
	} {
		gate, err := readAdminReadAdmission(invalid)
		require.ErrorIs(t, err, errAdminReadAdmission)
		require.False(t, gate.permits(first.Method, first.Path, adminReadHandlerScope+first.Handler))
	}
}
