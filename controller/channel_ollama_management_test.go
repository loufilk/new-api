package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ollamaManagementEndpoint struct {
	name    string
	method  string
	handler gin.HandlerFunc
}

var ollamaManagementEndpoints = []ollamaManagementEndpoint{
	{"pull", http.MethodPost, OllamaPullModel},
	{"stream", http.MethodPost, OllamaPullModelStream},
	{"delete", http.MethodDelete, OllamaDeleteModel},
	{"version", http.MethodGet, OllamaVersion},
}

type ollamaManagementRecorder struct {
	*httptest.ResponseRecorder
	flushSizes []int
}

func (r *ollamaManagementRecorder) Flush() {
	r.flushSizes = append(r.flushSizes, r.Body.Len())
	r.ResponseRecorder.Flush()
}

func callOllamaManagementEndpoint(endpoint ollamaManagementEndpoint, id string, raw string) *ollamaManagementRecorder {
	recorder := &ollamaManagementRecorder{ResponseRecorder: httptest.NewRecorder()}
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(endpoint.method, "/api/channel/ollama/"+endpoint.name, strings.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: id}}
	endpoint.handler(c)
	return recorder
}

func requireOllamaManagementError(t *testing.T, response *ollamaManagementRecorder, status int, message string) {
	t.Helper()
	require.Equal(t, status, response.Code)
	require.JSONEq(t, fmt.Sprintf(`{"success":false,"message":%q}`, message), response.Body.String())
	require.NotContains(t, response.Header().Get("Content-Type"), "text/event-stream")
	require.False(t, response.Flushed)
}

func TestOllamaManagementRequestRejection(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		message string
	}{
		{"invalid-json", `{"channel_id":`, "Invalid request parameters"},
		{"wrong-type", `{"channel_id":"1","model_name":"qa-model"}`, "Invalid request parameters"},
		{"no-channel-id", `{"model_name":"qa-model"}`, "Channel ID and model name are required"},
		{"no-model-name", `{"channel_id":1}`, "Channel ID and model name are required"},
	}
	for _, endpoint := range ollamaManagementEndpoints[:3] {
		for _, tc := range tests {
			t.Run(endpoint.name+"/"+tc.name, func(t *testing.T) {
				response := callOllamaManagementEndpoint(endpoint, "", tc.raw)
				requireOllamaManagementError(t, response, http.StatusBadRequest, tc.message)
			})
		}
	}
	t.Run("version/invalid-channel-id", func(t *testing.T) {
		response := callOllamaManagementEndpoint(ollamaManagementEndpoints[3], "not-a-number", "")
		requireOllamaManagementError(t, response, http.StatusBadRequest, "Invalid channel id")
	})
}

func TestOllamaManagementPostgresAndLocalUpstream(t *testing.T) {
	if os.Getenv("TEST_TASK_DB_DIALECT") != "postgres" {
		t.Skip("requires explicitly configured isolated PostgreSQL; no SQLite fallback")
	}
	db := setupModelListControllerTestDB(t)
	const fixtureKey = "synthetic-first-line"
	const fixtureModel = "qa-model"

	blockedChannel := model.Channel{
		Type: constant.ChannelTypeOpenAI, Name: "qa-not-ollama", Key: "synthetic-never-sent",
		Status: common.ChannelStatusEnabled, Models: fixtureModel,
	}
	require.NoError(t, db.Create(&blockedChannel).Error)
	for _, endpoint := range ollamaManagementEndpoints {
		t.Run(endpoint.name+"/missing-channel", func(t *testing.T) {
			// Negative, nonzero IDs pass the legacy body validation but cannot
			// match any row in this isolated fixture.
			response := callOllamaManagementEndpoint(endpoint, "-1", `{"channel_id":-1,"model_name":"qa-model"}`)
			requireOllamaManagementError(t, response, http.StatusNotFound, "Channel not found")
		})
		t.Run(endpoint.name+"/wrong-channel-type", func(t *testing.T) {
			body := fmt.Sprintf(`{"channel_id":%d,"model_name":%q}`, blockedChannel.Id, fixtureModel)
			response := callOllamaManagementEndpoint(endpoint, strconv.Itoa(blockedChannel.Id), body)
			requireOllamaManagementError(t, response, http.StatusBadRequest, "This operation is only supported for Ollama channels")
			require.NotContains(t, response.Body.String(), blockedChannel.Key)
		})
	}

	tests := []struct {
		name           string
		endpoint       int
		upstreamPath   string
		upstreamBody   string
		upstreamResult string
		upstreamStatus int
		wantStatus     int
		wantBody       string
		wantSSE        bool
	}{
		{
			name: "pull",
			upstreamPath: "/api/pull", upstreamBody: `{"name":"qa-model"}`,
			upstreamStatus: http.StatusOK, wantStatus: http.StatusOK,
			wantBody: `{"success":true,"message":"Model qa-model pulled successfully"}`,
		},
		{
			name: "pull/upstream-failure",
			upstreamPath: "/api/pull", upstreamBody: `{"name":"qa-model"}`,
			upstreamStatus: http.StatusServiceUnavailable, upstreamResult: "unavailable",
			wantStatus: http.StatusInternalServerError,
			wantBody: `{"success":false,"message":"Failed to pull model: failed to pull model, status 503: unavailable"}`,
		},
		{
			name: "stream", endpoint: 1,
			upstreamPath: "/api/pull", upstreamBody: `{"name":"qa-model","stream":true}`,
			upstreamStatus: http.StatusOK, upstreamResult: "{\"status\":\"downloading\",\"completed\":8}\n{\"status\":\"success\"}\n",
			wantStatus: http.StatusOK, wantSSE: true,
			wantBody: "data: {\"status\":\"downloading\",\"completed\":8}\n\ndata: {\"status\":\"success\"}\n\ndata: {\"message\":\"Model qa-model pulled successfully\"}\n\ndata: [DONE]\n\n",
		},
		{
			name: "stream/upstream-failure", endpoint: 1,
			upstreamPath: "/api/pull", upstreamBody: `{"name":"qa-model","stream":true}`,
			upstreamStatus: http.StatusOK, upstreamResult: "{\"status\":\"downloading\"}\n",
			wantStatus: http.StatusOK, wantSSE: true,
			wantBody: "data: {\"status\":\"downloading\"}\n\ndata: {\"error\":\"model pull did not complete: no success status received\"}\n\ndata: [DONE]\n\n",
		},
		{
			name: "delete", endpoint: 2,
			upstreamPath: "/api/delete", upstreamBody: `{"name":"qa-model"}`,
			upstreamStatus: http.StatusOK, wantStatus: http.StatusOK,
			wantBody: `{"success":true,"message":"Model qa-model deleted successfully"}`,
		},
		{
			name: "version", endpoint: 3,
			upstreamPath: "/api/version", upstreamResult: `{"version":"0.0-fixture"}`,
			upstreamStatus: http.StatusOK, wantStatus: http.StatusOK,
			wantBody: `{"success":true,"data":{"version":"0.0-fixture"}}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			type receivedRequest struct {
				method, path, authorization, contentType string
				body                                     []byte
				err                                      error
			}
			received := make(chan receivedRequest, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				select {
				case received <- receivedRequest{
					method: r.Method, path: r.URL.Path, authorization: r.Header.Get("Authorization"),
					contentType: r.Header.Get("Content-Type"), body: body, err: err,
				}:
				default:
					w.WriteHeader(http.StatusConflict)
					return
				}
				w.WriteHeader(tc.upstreamStatus)
				_, _ = io.WriteString(w, tc.upstreamResult)
			}))
			t.Cleanup(upstream.Close)
			channel := model.Channel{
				Type: constant.ChannelTypeOllama, Name: "qa-ollama-"+tc.name,
				Key: fixtureKey+"\nsynthetic-second-line", BaseURL: &upstream.URL,
				Status: common.ChannelStatusEnabled, Models: fixtureModel,
			}
			require.NoError(t, db.Create(&channel).Error)
			endpoint := ollamaManagementEndpoints[tc.endpoint]
			body := fmt.Sprintf(`{"channel_id":%d,"model_name":%q}`, channel.Id, fixtureModel)
			response := callOllamaManagementEndpoint(endpoint, strconv.Itoa(channel.Id), body)
			require.Equal(t, tc.wantStatus, response.Code)
			require.NotContains(t, response.Body.String(), fixtureKey)
			if tc.wantSSE {
				require.Equal(t, tc.wantBody, response.Body.String())
				require.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
				require.Equal(t, "no-cache", response.Header().Get("Cache-Control"))
				require.Equal(t, "keep-alive", response.Header().Get("Connection"))
				require.Equal(t, "*", response.Header().Get("Access-Control-Allow-Origin"))
				progressFrames := strings.Split(tc.wantBody, "\n\n")
				var flushSizes []int
				size := 0
				for _, frame := range progressFrames[:len(progressFrames)-3] {
					size += len(frame) + 2
					flushSizes = append(flushSizes, size)
				}
				flushSizes = append(flushSizes, len(tc.wantBody))
				require.Equal(t, flushSizes, response.flushSizes)
			} else {
				require.JSONEq(t, tc.wantBody, response.Body.String())
			}
			select {
			case seen := <-received:
				require.NoError(t, seen.err)
				require.Equal(t, endpoint.method, seen.method)
				require.Equal(t, tc.upstreamPath, seen.path)
				require.Equal(t, "Bearer "+fixtureKey, seen.authorization)
				if tc.upstreamBody == "" {
					require.Empty(t, seen.body)
					require.Empty(t, seen.contentType)
				} else {
					require.JSONEq(t, tc.upstreamBody, string(seen.body))
					require.Equal(t, "application/json", seen.contentType)
				}
			default:
				t.Fatal("fixture upstream was not reached")
			}
		})
	}
}
