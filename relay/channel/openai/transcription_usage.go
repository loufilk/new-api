package openai

import (
	"encoding/json"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

const audioTranscriptionZeroKey = "relay_openai_transcription_zero_usage"

// ConfirmedZeroTranscriptionUsage is set only after successful transcript
// delivery and complete, internally consistent upstream zero usage.
func ConfirmedZeroTranscriptionUsage(c *gin.Context) bool {
	return c.GetBool(audioTranscriptionZeroKey)
}

type transcriptionReceipt struct {
	usage   *dto.Usage
	present bool
	valid   bool
}

type transcriptionTextField struct {
	TextTokens *int `json:"text_tokens"`
}

func readTranscriptionReceipt(raw json.RawMessage) (r transcriptionReceipt) {
	if len(raw) == 0 {
		return r
	}
	r.present = true
	var usage dto.Usage
	var report struct {
		Kind              string                  `json:"type"`
		Seconds           *float64                `json:"seconds"`
		Input             *int                    `json:"input_tokens"`
		Prompt            *int                    `json:"prompt_tokens"`
		Output            *int                    `json:"output_tokens"`
		Completion        *int                    `json:"completion_tokens"`
		Total             *int                    `json:"total_tokens"`
		InputSingular     *transcriptionTextField `json:"input_token_details"`
		InputPlural       *transcriptionTextField `json:"input_tokens_details"`
		PromptDetails     *transcriptionTextField `json:"prompt_tokens_details"`
		OutputDetails     *transcriptionTextField `json:"output_tokens_details"`
		CompletionDetails *transcriptionTextField `json:"completion_tokens_details"`
	}
	// The same details object is needed both as a billing DTO and for the
	// missing-vs-explicit-zero text distinction.
	var singular struct {
		Details *dto.InputTokenDetails `json:"input_token_details"`
	}
	if common.Unmarshal(raw, &usage) != nil || common.Unmarshal(raw, &report) != nil || common.Unmarshal(raw, &singular) != nil {
		return r
	}
	r.usage = &usage // Keep well-formed numeric evidence even when it is unpriced.
	if report.Kind == "duration" {
		if report.Seconds == nil || *report.Seconds < 0 || math.IsNaN(*report.Seconds) || math.IsInf(*report.Seconds, 0) ||
			report.Input != nil || report.Prompt != nil || report.Output != nil || report.Completion != nil || report.Total != nil {
			return r
		}
		n := audioDurationTokens(*report.Seconds)
		return transcriptionReceipt{usage: &dto.Usage{PromptTokens: n, TotalTokens: n}, present: true, valid: true}
	}
	if report.Kind != "" && report.Kind != "tokens" {
		return r
	}
	if report.Input != nil && report.Prompt != nil && *report.Input != *report.Prompt ||
		report.Output != nil && report.Completion != nil && *report.Output != *report.Completion {
		return r
	}
	input, output := report.Input, report.Output
	if input == nil {
		input = report.Prompt
	}
	if output == nil {
		output = report.Completion
	}
	if input != nil && *input < 0 || output != nil && *output < 0 || report.Total != nil && *report.Total < 0 {
		return r
	}
	if report.Total != nil {
		if input == nil && output != nil && *output <= *report.Total {
			n := *report.Total - *output
			input = &n
		} else if output == nil && input != nil && *input <= *report.Total {
			n := *report.Total - *input
			output = &n
		}
	}
	if input == nil || output == nil || *input > int(^uint(0)>>1)-*output ||
		report.Total != nil && *report.Total != *input+*output {
		return r
	}
	usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens = *input, *output, *input+*output
	inputFields := report.PromptDetails
	if singular.Details != nil {
		usage.InputTokensDetails = singular.Details
		inputFields = report.InputSingular
	} else if usage.InputTokensDetails != nil {
		inputFields = report.InputPlural
	}
	if usage.InputTokensDetails != nil {
		usage.PromptTokensDetails = usage.InputTokensDetails.Clone()
	}
	outFields := report.CompletionDetails
	if usage.OutputTokensDetails != nil {
		usage.CompletionTokenDetails = *usage.OutputTokensDetails
		outFields = report.OutputDetails
	}
	inDetails, outDetails := &usage.PromptTokensDetails, &usage.CompletionTokenDetails
	if inDetails.AudioTokens < 0 || inDetails.AudioTokens > *input || inDetails.TextTokens < 0 || inDetails.ImageTokens != 0 ||
		outDetails.AudioTokens != 0 || outDetails.ImageTokens != 0 || outDetails.ReasoningTokens != 0 || outDetails.TextTokens < 0 {
		return r // This narrow ASR rule does not guess at mixed-media output.
	}
	remaining := *input - inDetails.AudioTokens
	if inputFields != nil && inputFields.TextTokens != nil && *inputFields.TextTokens != remaining ||
		outFields != nil && outFields.TextTokens != nil && *outFields.TextTokens != *output {
		return r
	}
	// A valid STT receipt measures text-only output. When the audio input
	// split is known, the rest of its supported input modalities are text.
	inDetails.TextTokens = remaining
	outDetails.TextTokens = *output
	if usage.InputTokensDetails != nil {
		usage.InputTokensDetails = inDetails
	}
	if usage.OutputTokensDetails != nil {
		usage.OutputTokensDetails = outDetails
	}
	r.valid = true
	return r
}

func transcriptionFailureUsage(c *gin.Context, r transcriptionReceipt, output bool) *dto.Usage {
	if r.present && !r.valid {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		return r.usage
	}
	return helper.BufferedFailureUsage(c, r.usage, output)
}
