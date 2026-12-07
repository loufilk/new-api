package controller

import (
	"bytes"
	"context"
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
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVolcEngineModelDiscoveryEligibility(t *testing.T) {
	for _, test := range []struct {
		baseURL string
		allowed bool
	}{
		{"", true},
		{"https://ark.cn-beijing.volces.com", true},
		{"https://ark.ap-southeast.bytepluses.com", true},
		{"https://proxy.example/ark", true},
		{"doubao-coding-plan", false},
		{" doubao-coding-plan ", false},
		{"https://ark.cn-beijing.volces.com/api/coding/v3", false},
		{"https://proxy.example/api/%63oding/v3/", false},
		{"unrecognized-plan", false},
	} {
		t.Run(test.baseURL, func(t *testing.T) {
			channel := &model.Channel{Type: constant.ChannelTypeVolcEngine, BaseURL: &test.baseURL}
			err := validateVolcEngineModelDiscovery(channel)
			if test.allowed {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errVolcEngineModelDiscoveryUnavailable)
			}
		})
	}
	otherPlan := "glm-coding-plan"
	require.NoError(t, validateVolcEngineModelDiscovery(&model.Channel{Type: constant.ChannelTypeZhipu_v4, BaseURL: &otherPlan}))
}

func TestVolcEngineUnsupportedDiscoveryDoesNotSelectKeyRequestOrPersist(t *testing.T) {
	client, err := service.GetHttpClientWithProxySettings("", dto.ChannelSettings{})
	require.NoError(t, err)
	originalClient := *client
	t.Cleanup(func() { *client = originalClient })
	requests := 0
	client.Transport = modelDiscoveryRoundTripper(func(*http.Request) (*http.Response, error) {
		requests++
		t.Fatal("unsupported discovery must not contact an upstream")
		return nil, nil
	})
	baseURL := "doubao-coding-plan"
	channel := &model.Channel{Type: constant.ChannelTypeVolcEngine, BaseURL: &baseURL, Models: "saved-model"}
	// No enabled key: the capability error must be returned before key selection.
	channel.ChannelInfo = model.ChannelInfo{IsMultiKey: true}
	settings := dto.ChannelOtherSettings{
		UpstreamModelUpdateCheckEnabled:       true,
		UpstreamModelUpdateAutoSyncEnabled:    true,
		UpstreamModelUpdateLastCheckTime:      common.GetTimestamp(),
		UpstreamModelUpdateLastDetectedModels: []string{"historical-model"},
	}
	channel.SetOtherSettings(settings)
	originalSettings := channel.OtherSettings
	ids, err := fetchChannelUpstreamModelIDs(channel)
	require.ErrorIs(t, err, errVolcEngineModelDiscoveryUnavailable)
	require.Nil(t, ids)
	for _, force := range []bool{false, true} {
		changed, added, err := checkAndPersistChannelUpstreamModelUpdates(channel, &settings, force, true)
		require.ErrorIs(t, err, errVolcEngineModelDiscoveryUnavailable)
		require.False(t, changed)
		require.Zero(t, added)
	}
	require.Zero(t, requests)
	require.Equal(t, originalSettings, channel.OtherSettings)
	require.Equal(t, channel.GetOtherSettings(), settings)
	require.Equal(t, "saved-model", channel.Models)
	require.Equal(t, "doubao-coding-plan", channel.GetBaseURL())
}

func TestVolcEngineModelDiscoveryPostgresSavedPreviewAndScheduled(t *testing.T) {
	if os.Getenv("TEST_TASK_DB_DIALECT") != "postgres" {
		t.Skip("requires explicitly configured isolated PostgreSQL; no SQLite fallback")
	}
	db := setupModelListControllerTestDB(t)
	client, err := service.GetHttpClientWithProxySettings("", dto.ChannelSettings{})
	require.NoError(t, err)
	originalClient := *client
	originalInterval := common.RequestInterval
	t.Cleanup(func() { *client = originalClient; common.RequestInterval = originalInterval })
	common.RequestInterval = 0
	requests := 0
	client.Transport = modelDiscoveryRoundTripper(func(request *http.Request) (*http.Response, error) {
		requests++
		require.Equal(t, "ordinary.invalid", request.URL.Host)
		require.Equal(t, "/api/v3/models", request.URL.Path)
		require.Equal(t, "Bearer fixture-key", request.Header.Get("Authorization"))
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"saved-model"}]}`)), Request: request}, nil
	})
	planURL, ordinaryURL := "doubao-coding-plan", "https://ordinary.invalid"
	plan := &model.Channel{Type: constant.ChannelTypeVolcEngine, BaseURL: &planURL, Key: "fixture-key", Name: "fixture-plan", Status: common.ChannelStatusEnabled, Models: "saved-model"}
	ordinary := &model.Channel{Type: constant.ChannelTypeVolcEngine, BaseURL: &ordinaryURL, Key: "fixture-key", Name: "fixture-ordinary", Status: common.ChannelStatusEnabled, Models: "saved-model"}
	settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true}
	plan.SetOtherSettings(settings)
	ordinary.SetOtherSettings(settings)
	require.NoError(t, db.Create(plan).Error)
	require.NoError(t, db.Create(ordinary).Error)
	originalSettings := plan.OtherSettings

	for _, endpoint := range []string{"saved", "preview", "detect"} {
		t.Run(endpoint, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			switch endpoint {
			case "saved":
				ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(plan.Id)}}
				ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/fetch_models/"+strconv.Itoa(plan.Id), nil)
				FetchUpstreamModels(ctx)
			case "preview":
				ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", strings.NewReader(`{"type":45,"base_url":"doubao-coding-plan","key":"fixture-key"}`))
				ctx.Request.Header.Set("Content-Type", "application/json")
				FetchModels(ctx)
			case "detect":
				body, err := common.Marshal(map[string]int{"id": plan.Id})
				require.NoError(t, err)
				ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/upstream_updates/detect", bytes.NewReader(body))
				ctx.Request.Header.Set("Content-Type", "application/json")
				DetectChannelUpstreamModelUpdates(ctx)
			}
			var response struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.False(t, response.Success)
			require.Contains(t, response.Message, errVolcEngineModelDiscoveryUnavailable.Error())
			require.NotContains(t, recorder.Body.String(), "fixture-key")
			require.Zero(t, requests)
		})
	}

	summary := runChannelUpstreamModelUpdateTaskOnce(context.Background(), true, true, nil)
	require.Equal(t, 1, summary.SkippedUnsupportedChannels)
	require.Equal(t, 1, summary.CheckedChannels)
	require.Zero(t, summary.FailedChannels)
	require.Zero(t, summary.ChangedChannels)
	require.Equal(t, 1, requests, "only the ordinary channel is requested")
	var after model.Channel
	require.NoError(t, db.First(&after, plan.Id).Error)
	require.Equal(t, originalSettings, after.OtherSettings)
	require.Equal(t, planURL, after.GetBaseURL())
	require.Equal(t, plan.Key, after.Key)
	require.Equal(t, plan.Models, after.Models)
}
