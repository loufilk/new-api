package controller

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestAgentSimpleCommandBounds(t *testing.T) {
	type input struct {
		Value int `json:"value"`
	}
	const valid = `{"value":17}`
	const success = `{"success":true,"message":"","data":{"value":17}}`
	const conflict = `{"success":false,"message":"simplified agent request conflicts with an earlier operation","message_key":"simplified agent request conflicts with an earlier operation"}`
	const invalid = `{"success":false,"message":"invalid simplified agent request","message_key":"invalid simplified agent request"}`
	padded := func(size int) string { return valid + strings.Repeat(" ", size-len(valid)) }
	for _, tc := range []struct {
		name       string
		body       string
		commandErr error
		wantCalls  int
		wantStatus int
		wantJSON   string
	}{
		{"below", padded((64 << 10) - 1), nil, 1, http.StatusOK, success},
		{"exact", padded(64 << 10), nil, 1, http.StatusOK, success},
		{"above", padded((64 << 10) + 1), nil, 0, http.StatusBadRequest, invalid},
		{"empty", "", nil, 0, http.StatusBadRequest, invalid},
		{"malformed", "{", nil, 0, http.StatusBadRequest, invalid},
		{"second_object", valid + " {}", nil, 0, http.StatusBadRequest, invalid},
		{"unknown", `{"value":17,"other":true}`, nil, 0, http.StatusBadRequest, invalid},
		{"trailing", valid + " !", nil, 0, http.StatusBadRequest, invalid},
		{"conflict", valid, model.ErrAgentSimpleConflict, 1, http.StatusConflict, conflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, response, _ := newAgentSimpleCommandContext(tc.body, true)
			calls := 0
			runAgentSimpleCommand(ctx, func(identity model.AuthSessionIdentity, request input) (*input, error) {
				calls++
				require.Equal(t, 17, identity.UserID)
				require.Equal(t, "agent-command-synthetic", identity.SessionID)
				require.Equal(t, int64(1), identity.UserAuthVersion)
				require.Equal(t, int64(2), identity.SessionVersion)
				require.Equal(t, 17, request.Value)
				return &request, tc.commandErr
			})
			require.Equal(t, tc.wantCalls, calls)
			require.Equal(t, tc.wantStatus, response.Code)
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			require.JSONEq(t, tc.wantJSON, response.Body.String())
		})
	}
}
