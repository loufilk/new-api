package controller

import (
	"errors"
	"net/url"
	"path"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
)

var errVolcEngineModelDiscoveryUnavailable = errors.New("This channel type does not support fetching models")

// validateVolcEngineModelDiscovery guards discovery only. Coding Plan still
// keeps its saved inference URL, keys and historical discovery configuration.
// The plan's /api/coding/v3 inference base has no verified model-list route;
// it must not fall through to the ordinary /api/v3/models or guessed /v1/models.
// Keep the UI's model-discovery-capability.ts cases in sync with this guard.
func validateVolcEngineModelDiscovery(channel *model.Channel) error {
	if channel.Type != constant.ChannelTypeVolcEngine {
		return nil
	}
	baseURL := strings.TrimSpace(channel.GetBaseURL())
	if baseURL == "" {
		return nil
	}
	if baseURL == "doubao-coding-plan" {
		return errVolcEngineModelDiscoveryUnavailable
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" ||
		(!strings.EqualFold(parsed.Scheme, "https") && !strings.EqualFold(parsed.Scheme, "http")) {
		return errVolcEngineModelDiscoveryUnavailable
	}
	// URL.Path is decoded by net/url. Clean dot segments just as the browser
	// URL parser does before checking for the inference-only Coding Plan path.
	modelPath := strings.ToLower(path.Clean(parsed.Path))
	if strings.Contains(modelPath, "/api/coding/") || strings.HasSuffix(modelPath, "/api/coding") {
		return errVolcEngineModelDiscoveryUnavailable
	}
	return nil
}
