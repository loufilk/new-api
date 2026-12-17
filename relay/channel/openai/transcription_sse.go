package openai

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	audioTranscriptionStreamKey    = "relay_openai_transcription_stream"
	maxBufferedTranscriptionStream = 16 << 20
)

type transcriptionStreamReceipt struct {
	done, hasOutput bool
	receipt         transcriptionReceipt
	rejection       *types.OpenAIError
}

// Interpret the documented completed-file transcription SSE schema. The
// original adaptor buffered these responses; validation doesn't rewrite the
// frames, strip language/speaker fields, or claim an incremental client stream.
func parseBufferedTranscriptionStream(body []byte, diarized bool) (fact transcriptionStreamReceipt, err error) {
	bad := errors.New("invalid transcription event stream")
	if !utf8.Valid(body) {
		return fact, bad
	}
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), maxBufferedTranscriptionStream+1)
	var data bytes.Buffer
	var eventName string
	sentinel := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) != 0 {
			if line[0] == ':' { // SSE keepalive comments
				continue
			}
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "data":
				if data.Len() != 0 {
					data.WriteByte('\n')
				}
				data.Write(value)
			case "event":
				eventName = string(value)
			case "id", "retry":
			default:
				return fact, bad
			}
			continue
		}
		if data.Len() == 0 {
			eventName = ""
			continue
		}
		payload := data.Bytes()
		if bytes.Equal(payload, []byte("[DONE]")) {
			if sentinel || !fact.done {
				return fact, bad
			}
			sentinel = true
		} else {
			if fact.done || fact.rejection != nil {
				return fact, bad
			}
			var event struct {
				Type    string          `json:"type"`
				Delta   *string         `json:"delta"`
				Text    *string         `json:"text"`
				ID      string          `json:"id"`
				Speaker string          `json:"speaker"`
				Start   *float64        `json:"start"`
				End     *float64        `json:"end"`
				Error   any             `json:"error"`
				Usage   json.RawMessage `json:"usage"`
			}
			if common.Unmarshal(payload, &event) != nil ||
				eventName != "" && eventName != "message" && eventName != event.Type {
				return fact, bad
			}
			if rejection := dto.GetOpenAIError(event.Error); rejection != nil || event.Type == "error" {
				if rejection == nil {
					rejection = &types.OpenAIError{Type: "error", Message: "transcription rejected"}
				}
				fact.rejection, fact.receipt = rejection, readTranscriptionReceipt(event.Usage)
			} else {
				switch event.Type {
				case "transcript.text.delta":
					if event.Delta == nil {
						return fact, bad
					}
					fact.hasOutput = fact.hasOutput || *event.Delta != ""
				case "transcript.text.segment":
					if !diarized || event.Text == nil || event.ID == "" || event.Speaker == "" ||
						event.Start == nil || event.End == nil || *event.Start < 0 || *event.End < *event.Start {
						return fact, bad
					}
					fact.hasOutput = fact.hasOutput || *event.Text != ""
				case "transcript.text.done":
					if event.Text == nil {
						return fact, bad
					}
					fact.done, fact.receipt = true, readTranscriptionReceipt(event.Usage)
				default:
					return fact, bad
				}
			}
		}
		data.Reset()
		eventName = ""
	}
	if scanner.Err() != nil || data.Len() != 0 || !fact.done && fact.rejection == nil {
		return fact, bad
	}
	return fact, nil
}

func bufferedTranscriptionStream(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, format string) (*types.NewAPIError, *dto.Usage) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBufferedTranscriptionStream+1))
	if err != nil || len(body) > maxBufferedTranscriptionStream {
		return audioUnconfirmed(c, errors.New("unreadable or oversized transcription stream")), nil
	}
	fact, err := parseBufferedTranscriptionStream(body, format == "diarized_json")
	if err != nil {
		// The event receipt remains separately available for audit, not
		// evidence that the rejected response was delivered or settled.
		return audioUnconfirmed(c, err), fact.receipt.usage
	}
	if fact.rejection != nil {
		return types.WithProviderOpenAIError(*fact.rejection, http.StatusBadGateway, types.ErrOptionWithSkipRetry()),
			transcriptionFailureUsage(c, fact.receipt, fact.hasOutput)
	}
	return finishTranscription(c, info, resp, body, fact.receipt, 0)
}
