// Run only the requested providers with NEW_API_LIVE_RELAY=1,
// NEW_API_LIVE_ORIGIN=https://<gateway>, and a dedicated test key file
// and model in NEW_API_LIVE_{DEEPSEEK,KIMI,CLAUDE,RESPONSES}_{KEY_FILE,MODEL}.
// Never use customer traffic, query-string credentials or a database DSN.
package relaylive

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type probe struct {
	origin, key, model string
	client             *http.Client
}

func TestLiveRelay(t *testing.T) {
	if os.Getenv("NEW_API_LIVE_RELAY") != "1" {
		t.Skip("live requests require an explicit test account")
	}
	origin, err := url.Parse(os.Getenv("NEW_API_LIVE_ORIGIN"))
	require.True(t, err == nil && origin.Scheme == "https" && origin.Hostname() != "" && origin.User == nil && origin.RawQuery == "" && origin.Fragment == "" && (origin.Path == "" || origin.Path == "/"), "an explicit HTTPS gateway origin is required")
	for _, provider := range []string{"DEEPSEEK", "KIMI", "CLAUDE", "RESPONSES"} {
		t.Run(provider, func(t *testing.T) {
			prefix := "NEW_API_LIVE_" + provider
			file := os.Getenv(prefix + "_KEY_FILE")
			model := os.Getenv(prefix + "_MODEL")
			require.NotEmpty(t, file, "dedicated key file required")
			require.NotEmpty(t, model, "an explicitly selected model is required")
			raw, err := os.ReadFile(file)
			require.NoError(t, err)
			key := strings.TrimSpace(string(raw))
			require.True(t, strings.HasPrefix(key, "sk-") && !strings.ContainsAny(key, " \n\r\t"), "invalid test key file")
			p := probe{origin: "https://" + origin.Host, key: key, model: model, client: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
			p.run(t, provider)
		})
	}
}

func (p probe) request(t *testing.T, path string, body any) *http.Response {
	t.Helper()
	method := http.MethodGet
	var input io.Reader
	if body != nil {
		encoded, err := common.Marshal(body)
		require.NoError(t, err)
		method, input = http.MethodPost, bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, p.origin+path, input)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if path == "/v1/messages" {
		req.Header.Set("x-api-key", p.key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+p.key)
	}
	resp, err := p.client.Do(req)
	require.True(t, err == nil, "transport failure for %s", path)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, 200, resp.StatusCode, "%s rejected by gateway or upstream", path)
	return resp
}

func readJSON(t *testing.T, r *http.Response) gjson.Result {
	t.Helper()
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	require.NoError(t, err)
	require.True(t, gjson.ValidBytes(data), "expected a complete JSON response")
	return gjson.ParseBytes(data)
}

func (p probe) run(t *testing.T, provider string) {
	t.Helper()
	switch provider {
	case "DEEPSEEK", "KIMI":
		messages := []any{map[string]any{"role": "user", "content": "Call read_sample once. Then repeat its value with no explanation."}}
		tool := map[string]any{"type": "function", "function": map[string]any{"name": "read_sample", "description": "Returns the example value", "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}}
		body := map[string]any{"model": p.model, "messages": messages, "tools": []any{tool}, "max_tokens": 512, "stream": false}
		first := readJSON(t, p.request(t, "/v1/chat/completions", body))
		assistant := first.Get("choices.0.message")
		require.Equal(t, "assistant", assistant.Get("role").String())
		require.Len(t, assistant.Get("tool_calls").Array(), 1)
		id := assistant.Get("tool_calls.0.id").String()
		require.NotEmpty(t, id)
		require.Equal(t, "read_sample", assistant.Get("tool_calls.0.function.name").String())
		// Carry the complete native assistant message, including reasoning_content.
		var history map[string]any
		require.NoError(t, common.UnmarshalJsonStr(assistant.Raw, &history))
		body["messages"] = append(messages, history, map[string]any{"role": "tool", "tool_call_id": id, "content": "ORBIT-28"})
		second := readJSON(t, p.request(t, "/v1/chat/completions", body))
		require.True(t, strings.Contains(second.Get("choices.0.message.content").String(), "ORBIT-28"), "model did not use the tool result")
		require.Positive(t, second.Get("usage.total_tokens").Int())
	case "CLAUDE":
		body := map[string]any{"model": p.model, "max_tokens": 128, "stream": true, "messages": []any{map[string]any{"role": "user", "content": "Answer only OK."}}}
		resp := p.request(t, "/v1/messages", body)
		require.True(t, strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream"))
		stream := bufio.NewScanner(resp.Body)
		var started, stopped bool
		var text strings.Builder
		for stream.Scan() {
			data, ok := strings.CutPrefix(stream.Text(), "data:")
			if !ok {
				continue
			}
			switch gjson.Get(data, "type").String() {
			case "message_start":
				require.False(t, started)
				started = true
			case "content_block_delta":
				require.True(t, started)
				text.WriteString(gjson.Get(data, "delta.text").String())
			case "message_stop":
				stopped = true
			case "error":
				t.Fatal("upstream returned a Claude stream error")
			}
		}
		require.NoError(t, stream.Err())
		require.True(t, started && stopped && strings.Contains(strings.ToUpper(text.String()), "OK"), "missing native stream or output")
	case "RESPONSES":
		body := map[string]any{"model": p.model, "input": "Search the web once for the Go programming language website. Give only its URL.", "tools": []any{map[string]any{"type": "web_search"}}, "tool_choice": map[string]any{"type": "web_search"}, "max_output_tokens": 512, "stream": false, "store": false}
		resp := p.request(t, "/v1/responses", body)
		requestID := resp.Header.Get(common.RequestIdKey)
		require.NotEmpty(t, requestID, "a local request ID is needed to verify billing")
		result := readJSON(t, resp)
		require.Equal(t, "completed", result.Get("status").String())
		count := result.Get("tool_usage.web_search.num_requests")
		searches := count.Int()
		if !count.Exists() {
			ids := map[string]bool{}
			for _, item := range result.Get("output").Array() {
				if item.Get("type").String() == "web_search_call" && item.Get("status").String() == "completed" && item.Get("action.type").String() == "search" {
					ids[item.Get("id").String()] = true
				}
			}
			searches = int64(len(ids))
		}
		require.Positive(t, searches, "no actual search to price")
		// Poll only the read-only, key-scoped projection; never repeat a POST.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		for {
			logs := readJSON(t, p.request(t, "/api/log/token", nil))
			require.True(t, logs.Get("success").Bool())
			for _, row := range logs.Get("data").Array() {
				if row.Get("request_id").String() != requestID || row.Get("type").Int() != 2 {
					continue
				}
				var observed int64
				for _, line := range gjson.Get(row.Get("other").String(), "tool_surcharges").Array() {
					switch line.Get("name").String() {
					case "web_search", "web_search_preview", "bing_web_search":
						require.Positive(t, line.Get("price").Float())
						observed += line.Get("count").Int()
					}
				}
				require.Equal(t, searches, observed)
				require.Positive(t, row.Get("quota").Int())
				t.Logf("verified %d completed searches against the gateway charge", observed)
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("no matching usage record before deadline")
			case <-time.After(2 * time.Second):
			}
		}
	default:
		t.Fatalf("unknown probe %s", provider)
	}
}
