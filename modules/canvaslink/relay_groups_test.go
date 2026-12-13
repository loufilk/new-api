package canvaslink

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const canvasGroup = "canvas-video"
const canvasModel = "gpt-4o"

type canvasGroupFixture struct {
	*linkFixture
	smart string
}

func newCanvasGroupFixture(t *testing.T) *canvasGroupFixture {
	t.Helper()
	f := newLinkFixture(t, enabledEnv())
	require.NoError(t, i18n.Init())
	require.NoError(t, f.db.AutoMigrate(&model.UserCallInterception{}))

	options := []model.Option{
		{Key: "GroupRatio", Value: `{"default":1,"canvas-video":2}`},
		{Key: "UserUsableGroups", Value: `{"default":"Default","canvas-video":"Video"}`},
		{Key: "GroupCatalogMetadata", Value: `{"canvas-video":{"exclusive":true}}`},
	}
	previousRatios, previousUsable := ratio_setting.GroupRatio2JSONString(), setting.UserUsableGroups2JSONString()
	require.NoError(t, f.db.Create(&options).Error)
	t.Cleanup(func() {
		require.NoError(t, f.db.Where("key IN ?", []string{"GroupCatalogMetadata", "UserUsableGroups", "GroupRatio"}).Delete(&model.Option{}).Error)
		require.NoError(t, model.LoadOptionsFromDatabase())
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousUsable))
	})
	require.NoError(t, model.LoadOptionsFromDatabase())
	require.True(t, model.IsExclusiveGroup(canvasGroup))
	smart := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI)).Data.Token.Key
	require.NotEmpty(t, smart)
	admin := model.User{Username: "canvas-admin", AffCode: "canvas-admin", Role: common.RoleRootUser, Group: "default", Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, f.db.Create(&admin).Error)
	session, err := service.CreateLoginSession(admin.Id, "password", "127.0.0.1", "canvas-admin")
	require.NoError(t, err)
	f.access = session.AccessToken

	view := decodeConfigView(t, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"allowed_groups":["default"],"canvas_groups":["canvas-video"]}`))
	require.Equal(t, []string{canvasGroup}, view.CanvasGroups)
	return &canvasGroupFixture{f, smart}
}

func (f *canvasGroupFixture) addChannel(t *testing.T) *model.Channel {
	t.Helper()
	channel := model.Channel{Group: canvasGroup, Models: canvasModel, Name: "video", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "test"}
	require.NoError(t, f.db.Create(&channel).Error)
	require.NoError(t, f.db.Create(&model.Ability{Group: canvasGroup, Model: canvasModel, ChannelId: channel.Id, Enabled: true}).Error)
	require.NoError(t, f.db.AutoMigrate(&model.TokenRoutingMetric{}, &model.UserGroupPricing{}))

	return &channel
}

// memberProof is the header value Canvas Studio sends for key under secret.
func memberProof(secret, key string) string {
	return base64.RawURLEncoding.EncodeToString(canvasGroupProof(sha256.Sum256([]byte(secret)), strings.TrimPrefix(key, "sk-")))
}

// nonCanonicalProof flips the unused low bits of the last base64url character,
// which a lenient decoder maps back to the same bytes.
func nonCanonicalProof(proof string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, proof[len(proof)-1])
	return proof[:len(proof)-1] + string(alphabet[last^1])
}

func canvasRequestWithHeaders(engine *gin.Engine, path, key string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

// canvasRequest sends key with the proof Canvas Studio derives from secret, or no proof when secret is empty.
func canvasRequest(engine *gin.Engine, path, key, secret string) *httptest.ResponseRecorder {
	headers := map[string]string{}
	if secret != "" {
		headers[constant.CanvasLinkProofHeader] = memberProof(secret, key)
	}
	return canvasRequestWithHeaders(engine, path, key, headers)
}

func assertCanvasHeadersStripped(t *testing.T, c *gin.Context) {
	t.Helper()
	assert.Empty(t, c.Request.Header.Values(constant.CanvasLinkProofHeader))
	assert.Empty(t, c.Request.Header.Values(secretHeader))
}

func TestAdminCanvasGroupChanges(t *testing.T) {
	f := newCanvasGroupFixture(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	put := func(body string) *httptest.ResponseRecorder {
		return f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", body)
	}
	assert.False(t, decodeConfigView(t, put(`{"enabled":false}`)).Enabled)
	view := decodeConfigView(t, put(`{"remove_previous_secret":true}`))
	assert.Equal(t, 1, view.SecretSlots)
	assert.Equal(t, []string{canvasGroup}, view.CanvasGroups)
	var row model.AuditLog
	require.NoError(t, f.db.Where("action = ?", "canvas_link.secret.retire_previous").Last(&row).Error)
	require.NotNil(t, row.Other.Op)
	for key, want := range map[string]string{"canvas_groups": `["canvas-video"]`, "allowed_groups": `["default"]`} {
		value, err := common.Marshal(row.Other.Op.Params[key])
		require.NoError(t, err)
		assert.JSONEq(t, want, string(value))
	}
	for _, tc := range []struct{ body, message string }{
		{`{"canvas_groups":["canvas-video","default"]}`, "Only exclusive groups"},
		{`{"canvas_groups":["canvas-video","unknown"]}`, "group ratio table"},
	} {
		rec := put(tc.body)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), tc.message)
	}
	assert.Empty(t, decodeConfigView(t, put(`{"canvas_groups":[]}`)).CanvasGroups)
}

// A node that has not applied the newest group settings yet must not accept a
// group those settings no longer allow.
func TestCanvasGroupSaveChecksCommittedGroupSettings(t *testing.T) {
	f := newCanvasGroupFixture(t)
	put := func(body string) *httptest.ResponseRecorder {
		return f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", body)
	}
	require.Empty(t, decodeConfigView(t, put(`{"canvas_groups":[]}`)).CanvasGroups)
	for _, tc := range []struct{ name, key, committed, message string }{
		{"exclusivity cleared", "GroupCatalogMetadata", `{"canvas-video":{"exclusive":false}}`, "Only exclusive groups"},
		{"ratio removed", "GroupRatio", `{"default":1}`, "group ratio table"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var previous model.Option
			require.NoError(t, f.db.Where("key = ?", tc.key).First(&previous).Error)
			t.Cleanup(func() { require.NoError(t, f.db.Save(&previous).Error) })
			require.NoError(t, f.db.Model(&model.Option{}).Where("key = ?", tc.key).Update("value", tc.committed).Error)
			require.True(t, model.IsExclusiveGroup(canvasGroup), "this node still runs on the earlier settings")
			require.True(t, ratio_setting.ContainsGroupRatio(canvasGroup), "this node still runs on the earlier settings")

			rec := put(`{"canvas_groups":["canvas-video"]}`)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.message)
		})
	}
	assert.Equal(t, []string{canvasGroup}, decodeConfigView(t, put(`{"canvas_groups":["canvas-video"]}`)).CanvasGroups)
}

// A renamed canvas-only group keeps admitting canvas requests under its new
// name, and the old name stops being listed.
func TestCanvasGroupFollowsGroupRename(t *testing.T) {
	// A rename advances the process-wide group settings version, which the
	// later fixtures of this package cannot reset, so it runs in a child.
	if os.Getenv("CANVAS_GROUP_RENAME_CHILD") == "" {
		if os.Getenv("TEST_POSTGRES_DSN") == "" && os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
			t.Skip("requires disposable PostgreSQL TEST_POSTGRES_DSN")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestCanvasGroupFollowsGroupRename$", "-test.v", "-test.timeout=2m")
		cmd.Env = append(os.Environ(), "CANVAS_GROUP_RENAME_CHILD=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		return
	}
	f := newCanvasGroupFixture(t)
	t.Setenv(common.IM21RolloutModeEnv, "active")
	require.NoError(t, f.db.AutoMigrate(&model.ModelTestGate{}, &model.ModelFingerprintSiteConfig{}, &model.UserSubscription{},
		&model.UserGroupEntitlement{}, &model.UserGroupPricing{}, &model.GroupRenameOperation{}))
	const renamed = "canvas-film"

	_, err := model.RenameGroups([]model.GroupRenameMapping{{From: canvasGroup, To: renamed}})
	require.NoError(t, err)

	view := decodeConfigView(t, f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", ""))
	assert.Equal(t, []string{renamed}, view.CanvasGroups)
	engine := gin.New()
	engine.GET("/route", middleware.TokenAuth(), func(c *gin.Context) {
		assert.Equal(t, []string{"default", renamed}, service.GetRequestAutoGroups(c, f.user.Group))
		c.Status(http.StatusNoContent)
	})
	rec := canvasRequest(engine, "/route", f.smart, testSecret)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestCanvasGroupAdmission(t *testing.T) {
	f := newCanvasGroupFixture(t)
	manual := model.Token{UserId: f.user.Id, Key: "manualcanvasfixture", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, f.db.Create(&manual).Error)
	for _, tc := range []struct {
		name, secret, key, allowed string
		enabled, admitted          bool
	}{
		{"primary", testSecret, f.smart, "default", true, true},
		{"previous", testNextSecret, f.smart, "default", true, true},
		{"missing", "", f.smart, "default", true, false},
		{"incorrect", "wrong", f.smart, "default", true, false},
		{"disabled", testSecret, f.smart, "default", false, false},
		{"manual", testSecret, manual.Key, "default", true, false},
		{"member denied", testSecret, f.smart, "other", true, false},
		{"ratio removed after save", testSecret, f.smart, "default", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := common.Marshal(map[string]any{"allowed_groups": []string{tc.allowed}, "enabled": tc.enabled})
			require.NoError(t, err)
			decodeConfigView(t, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", string(body)))
			if tc.name == "ratio removed after save" {
				ratios := ratio_setting.GroupRatio2JSONString()
				t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(ratios)) })
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
			}
			engine := gin.New()
			engine.GET("/route", middleware.TokenAuth(), func(c *gin.Context) {
				groups := service.GetRequestAutoGroups(c, f.user.Group)
				if tc.admitted {
					assert.Equal(t, []string{"default", canvasGroup}, groups)
				} else {
					assert.NotContains(t, groups, canvasGroup)
				}
				c.Status(http.StatusNoContent)
			})
			rec := canvasRequest(engine, "/route", tc.key, tc.secret)
			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
		})
	}
}

func TestCanvasGroupAdmissionAfterExclusivityCleared(t *testing.T) {
	f := newCanvasGroupFixture(t)
	require.NoError(t, f.db.Model(&model.Option{}).Where("key = ?", "GroupCatalogMetadata").Update("value", `{"canvas-video":{"exclusive":false}}`).Error)
	require.NoError(t, model.LoadOptionsFromDatabase())
	require.False(t, model.IsExclusiveGroup(canvasGroup))
	require.True(t, ratio_setting.ContainsGroupRatio(canvasGroup))

	engine := gin.New()
	engine.GET("/route", middleware.TokenAuth(), func(c *gin.Context) {
		groups, _ := common.GetContextKeyType[[]string](c, constant.ContextKeyCanvasGroups)
		assert.NotContains(t, groups, canvasGroup)
		c.Status(http.StatusNoContent)
	})
	rec := canvasRequest(engine, "/route", f.smart, testSecret)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestCanvasLinkHeadersStripped(t *testing.T) {
	f := newCanvasGroupFixture(t)
	engine := gin.New()
	stripped := func(c *gin.Context) {
		assertCanvasHeadersStripped(t, c)
		c.Status(http.StatusNoContent)
	}
	engine.GET("/route", middleware.TokenAuth(), stripped)
	engine.GET("/read", middleware.TokenAuthReadOnly(), stripped)
	headers := map[string]string{constant.CanvasLinkProofHeader: memberProof(testSecret, f.smart), secretHeader: testSecret}
	for _, path := range []string{"/route", "/read"} {
		rec := canvasRequestWithHeaders(engine, path, f.smart, headers)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	}
}

// The proof is bound to the key it was derived for, and the raw secret no
// longer admits relay requests.
func TestCanvasGroupProofBinding(t *testing.T) {
	f := newCanvasGroupFixture(t)
	other := model.Token{UserId: f.user.Id, Key: "othersmartcanvasfixture", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true, SmartRouting: true}
	require.NoError(t, f.db.Create(&other).Error)
	for _, tc := range []struct {
		name, key string
		headers   map[string]string
		admitted  bool
	}{
		{"own proof on another smart key", other.Key, map[string]string{constant.CanvasLinkProofHeader: memberProof(testSecret, other.Key)}, true},
		{"proof for a different key", other.Key, map[string]string{constant.CanvasLinkProofHeader: memberProof(testSecret, f.smart)}, false},
		{"raw secret header", f.smart, map[string]string{secretHeader: testSecret}, false},
		{"secret as proof", f.smart, map[string]string{constant.CanvasLinkProofHeader: testSecret}, false},
		{"proof with padding", f.smart, map[string]string{constant.CanvasLinkProofHeader: memberProof(testSecret, f.smart) + "="}, false},
		{"truncated proof", f.smart, map[string]string{constant.CanvasLinkProofHeader: memberProof(testSecret, f.smart)[:40]}, false},
		{"non-canonical last character", f.smart, map[string]string{constant.CanvasLinkProofHeader: nonCanonicalProof(memberProof(testSecret, f.smart))}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := gin.New()
			engine.GET("/route", middleware.TokenAuth(), func(c *gin.Context) {
				assertCanvasHeadersStripped(t, c)
				assert.Equal(t, tc.admitted, slices.Contains(service.GetRequestAutoGroups(c, f.user.Group), canvasGroup))
				c.Status(http.StatusNoContent)
			})
			rec := canvasRequestWithHeaders(engine, "/route", tc.key, tc.headers)
			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
		})
	}
}

func TestCanvasGroupModelListing(t *testing.T) {
	f := newCanvasGroupFixture(t)
	f.addChannel(t)
	previousPrices := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousPrices)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o":1}`))
	engine := gin.New()
	engine.GET("/v1/models", middleware.TokenAuth(), func(c *gin.Context) { controller.ListModels(c, constant.ChannelTypeOpenAI) })
	for _, secret := range []string{"", testSecret} {
		rec := canvasRequest(engine, "/v1/models", f.smart, secret)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var response struct {
			Success bool
			Data    []dto.OpenAIModels
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		require.True(t, response.Success)
		assert.Equal(t, secret != "", slices.ContainsFunc(response.Data, func(item dto.OpenAIModels) bool { return item.Id == canvasModel }))
	}
}

func TestCanvasGroupChannelSelection(t *testing.T) {
	f := newCanvasGroupFixture(t)
	channel := f.addChannel(t)
	// Plugin handoffs and WebSocket messages authenticate in a fresh Gin context.
	for _, secret := range []string{"", testSecret} {
		engine, nested := gin.New(), gin.New()
		engine.GET("/route", middleware.TokenAuth(), func(c *gin.Context) { nested.ServeHTTP(c.Writer, c.Request) })
		nested.GET("/route", middleware.TokenAuth(), func(c *gin.Context) {
			assertCanvasHeadersStripped(t, c)
			ch, g, e := service.SelectChannelForRequest(c, canvasModel, &service.RetryParam{Ctx: c, TokenGroup: common.GetContextKeyString(c, constant.ContextKeyUsingGroup), ModelName: canvasModel})
			if secret != "" {
				require.Nil(t, e)
				require.NotNil(t, ch)
				assert.Equal(t, channel.Id, ch.Id)
				assert.Equal(t, canvasGroup, g)
			} else {
				require.NotNil(t, e)
				assert.True(t, e.NoAvailableChannel)
			}
			c.Status(http.StatusNoContent)
		})
		rec := canvasRequest(engine, "/route", f.smart, secret)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	}
}

func TestCanvasGroupBillingRatio(t *testing.T) {
	f := newCanvasGroupFixture(t)
	f.addChannel(t)
	previousSpecial := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousSpecial)) })
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"canvas-video":1.25}}`))
	engine := gin.New()
	engine.GET("/route", middleware.TokenAuth(), func(c *gin.Context) {
		_, _, e := service.SelectChannelForRequest(c, canvasModel, &service.RetryParam{Ctx: c, TokenGroup: common.GetContextKeyString(c, constant.ContextKeyUsingGroup), ModelName: canvasModel})
		require.Nil(t, e)
		info := &relaycommon.RelayInfo{UserId: f.user.Id, UserGroup: f.user.Group, UsingGroup: "auto"}
		rate, err := helper.HandleGroupRatio(c, info)
		require.NoError(t, err)
		assert.Equal(t, canvasGroup, info.UsingGroup)
		assert.Equal(t, 1.25, rate.GroupRatio)
		c.Status(http.StatusNoContent)
	})
	rec := canvasRequest(engine, "/route", f.smart, testSecret)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestCanvasGroupTaskFetch(t *testing.T) {
	f := newCanvasGroupFixture(t)
	channel := f.addChannel(t)
	require.NoError(t, f.db.AutoMigrate(&model.Task{}))
	task := &model.Task{TaskID: "task_canvas_video", UserId: f.user.Id, ChannelId: channel.Id, Group: canvasGroup, Platform: "jimeng", Status: model.TaskStatusSuccess, Progress: "100%"}
	task.SetData(map[string]any{"code": 10000, "data": map[string]any{"status": "done"}})
	require.NoError(t, f.db.Create(task).Error)
	engine := gin.New()
	router.SetTaskPluginProtocolRouter(engine)

	recorder := canvasRequest(engine, "/v1/videos/"+task.TaskID, f.smart, testSecret)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var response struct{ ID, Status string }
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, task.TaskID, response.ID)
	assert.Equal(t, "completed", response.Status)
}

func TestCanvasGroupRetiredSecretOnReauthentication(t *testing.T) {
	f := newCanvasGroupFixture(t)
	engine, nested := gin.New(), gin.New()
	engine.GET("/v1/responses", middleware.TokenAuth(), func(c *gin.Context) {
		require.Contains(t, service.GetRequestAutoGroups(c, f.user.Group), canvasGroup)
		view := decodeConfigView(t, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"remove_previous_secret":true}`))
		require.Equal(t, 1, view.SecretSlots)
		nested.ServeHTTP(c.Writer, c.Request)
	})
	nested.GET("/v1/responses", middleware.TokenAuth(), func(c *gin.Context) {
		assertCanvasHeadersStripped(t, c)
		assert.NotContains(t, service.GetRequestAutoGroups(c, f.user.Group), canvasGroup)
		c.Status(http.StatusNoContent)
	})

	rec := canvasRequest(engine, "/v1/responses", f.smart, testNextSecret)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

// Canvas Studio's auth/newapi.ts carries the same vector; a format change on
// either side fails both tests.
func TestCanvasGroupProofKnownAnswer(t *testing.T) {
	assert.Equal(t, "zX7-vlsRv1GUzeuB4GwxKgVp03kNQMJCZ1kku9Qziik", memberProof("known-answer-canvas-link-secret-0123456789", "sk-abc123XYZcanvasmember"))
}
