package relaylive

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/tidwall/gjson"
)

// Exercise the validation harness locally without credentials or paid calls.
// This is not evidence of remote provider behavior.
func TestRelayProbeContracts(t *testing.T) {
	for _, provider := range []string{"DEEPSEEK", "KIMI", "CLAUDE", "RESPONSES"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				if r.URL.Path == "/v1/messages" {
					assert.Equal(t, "fixture", r.Header.Get("x-api-key"))
				} else {
					assert.Equal(t, "Bearer fixture", r.Header.Get("Authorization"))
				}
				assert.Empty(t, r.URL.RawQuery)
				switch r.URL.Path {
				case "/v1/chat/completions":
					if gjson.GetBytes(raw, "messages.#").Int() == 1 {
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":null,"reasoning_content":"test","tool_calls":[{"id":"abc","type":"function","function":{"name":"read_sample","arguments":"{}"}}]}}]}`)
					} else {
						assert.Equal(t, "test", gjson.GetBytes(raw, "messages.1.reasoning_content").String())
						assert.Equal(t, "abc", gjson.GetBytes(raw, "messages.2.tool_call_id").String())
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ORBIT-28"}}],"usage":{"total_tokens":5}}`)
					}
				case "/v1/messages":
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, `data: {"type":"message_start"}

data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"OK"}}

data: {"type":"message_stop"}

`)
				case "/v1/responses":
					w.Header().Set(common.RequestIdKey, "synthetic-request")
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"web_search_call","action":{"type":"search"},"id":"a","status":"completed"},{"type":"web_search_call","action":{"type":"open_page"},"id":"b","status":"completed"}]}`)
				case "/api/log/token":
					fmt.Fprint(w, `{"success":true,"data":[{"type":2,"request_id":"unrelated","quota":13},{"type":2,"request_id":"synthetic-request","quota":25,"other":"{\"tool_surcharges\":[{\"name\":\"web_search\",\"price\":10,\"count\":1}]}"}]}`)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			p := probe{origin: server.URL, key: "fixture", model: "synthetic-model", client: server.Client()}
			p.run(t, provider)
		})
	}
}
