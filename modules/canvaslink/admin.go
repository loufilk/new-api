package canvaslink

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const configContextKey = "canvaslink.config"

// runtimeConfig only reads the replicated host option map. Parsing occurs
// once per changed value; no database or cross-service request is made here.
func (h *handler) runtimeConfig() (Config, string, error) {
	common.OptionMapRWMutex.RLock()
	raw, exists := common.OptionMap[configOptionKey]
	common.OptionMapRWMutex.RUnlock()
	if !exists {
		source := "default"
		if h.cfg.SiteURL != "" || h.cfg.Enabled || len(h.cfg.secretDigests) != 0 || h.envErr != nil {
			source = "environment"
		}
		return h.cfg, source, h.envErr
	}
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	if !h.cached || raw != h.cachedRaw {
		h.cachedRaw, h.cached = raw, true
		h.cachedConfig, h.cachedErr = decodeConfig(raw)
	}
	return h.cachedConfig, "database", h.cachedErr
}

func requestConfig(c *gin.Context) Config {
	value, _ := c.Get(configContextKey)
	cfg, _ := value.(Config)
	return cfg
}

type configView struct {
	CanvasGroups         []string `json:"canvas_groups,omitempty"`
	Enabled              bool     `json:"enabled"`
	SiteURL              string   `json:"site_url"`
	RedirectURIs         []string `json:"redirect_uris"`
	AllowedGroups        []string `json:"allowed_groups"`
	TokenName            string   `json:"token_name"`
	CodeTTLSeconds       int64    `json:"code_ttl_seconds"`
	SecretConfigured     bool     `json:"secret_configured"`
	SecretSlots          int      `json:"secret_slots"`
	ConfigurationSource  string   `json:"configuration_source"`
	Status               string   `json:"status"`
	MissingFields        []string `json:"missing_fields"`
	SuggestedRedirectURI string   `json:"suggested_redirect_uri"`
	AuthorizePath        string   `json:"authorize_path"`
	ExchangePath         string   `json:"exchange_path"`
	ValidationCode       string   `json:"validation_code,omitempty"`
	ValidationError      string   `json:"validation_error,omitempty"`
	TextTokenEnabled     bool     `json:"text_token_enabled"`
	TextTokenName        string   `json:"text_token_name"`
	TextModels           []string `json:"text_models"`
	// TextTokensPendingRevocation counts text tokens a save with the text
	// token off could not delete yet; -1 when they could not be listed.
	TextTokensPendingRevocation int `json:"text_tokens_pending_revocation,omitempty"`
}

func viewConfig(cfg Config, source string, configErr error) configView {
	missing := cfg.missingFields()
	status := "ready"
	if len(missing) > 0 || configErr != nil {
		status = "incomplete"
	}
	if !cfg.Enabled {
		status = "disabled"
	}
	view := configView{Enabled: cfg.Enabled, SiteURL: cfg.SiteURL, RedirectURIs: cfg.redirects(),
		AllowedGroups: append([]string{}, cfg.AllowedGroups...), TokenName: cfg.TokenName, CodeTTLSeconds: cfg.CodeTTLSeconds,
		SecretConfigured: len(cfg.secretDigests) > 0, SecretSlots: len(cfg.secretDigests),
		ConfigurationSource: source, Status: status, MissingFields: missing,
		SuggestedRedirectURI: cfg.suggestedRedirectURI(), AuthorizePath: "/canvas-link", ExchangePath: "/api/canvas-link/exchange",
		TextTokenEnabled: cfg.TextTokenEnabled, TextTokenName: cfg.TextTokenName, TextModels: append([]string{}, cfg.TextModels...)}
	if len(cfg.legacyCanvasGroups) != 0 {
		view.CanvasGroups = slices.Clone(cfg.legacyCanvasGroups)
		view.ValidationCode = "CANVAS_LINK_LEGACY_GROUPS"
		view.ValidationError = "Existing canvas-only groups require a compatible gateway"
		if cfg.Enabled {
			view.Status = "incomplete"
		}
	}
	if configErr != nil {
		view.MissingFields = append(view.MissingFields, "configuration")
		view.ValidationCode = "CANVAS_LINK_CONFIG_REVIEW_REQUIRED"
		view.ValidationError = "Invalid canvas link configuration"
	}
	return view
}

func (h *handler) getConfig(c *gin.Context) {
	cfg, source, err := h.runtimeConfig()
	if c.Query("review_legacy_name") != "1" {
		respondSuccess(c, viewConfig(cfg, source, err))
		return
	}
	if err != nil && source == "database" {
		common.OptionMapRWMutex.RLock()
		raw := common.OptionMap[configOptionKey]
		common.OptionMapRWMutex.RUnlock()
		if enabled, ok := legacyCanvasNameConflict(raw); ok {
			// The primary read returns the raw value even for a decode error.
			// Require a byte match at read time; this is not a version fence.
			_, primary, readErr := h.configForWrite(c)
			if primary == nil && readErr != nil {
				respondError(c, errInternal)
				return
			}
			if primary == nil || *primary != raw {
				respondConfigSaveError(c, model.ErrOptionChanged)
				return
			}
			respondSuccess(c, gin.H{"validation_code": "CANVAS_LINK_V1_NAME_CONFLICT", "saved_enabled": enabled})
			return
		}
	}
	respondSuccess(c, gin.H{"validation_code": "CANVAS_LINK_V1_NAME_UNCONFIRMED"})
}

// Recognize only the complete historical eight-field document. Never use the
// probe as a runtime configuration, draft, or source for a write.
func legacyCanvasNameConflict(raw string) (bool, bool) {
	var doc storedConfig
	var members map[string]common.RawMessage
	if len(raw) > 64<<10 || common.UnmarshalJsonStr(raw, &doc) != nil ||
		doc.Version != 1 || doc.TokenName != defaultTextTokenName || doc.TextToken != nil || doc.CanvasGroups != nil ||
		doc.SiteURL == "" || doc.AllowedGroups == nil || len(doc.RedirectURIs) == 0 || len(doc.SecretDigests) == 0 ||
		doc.CodeTTLSeconds == 0 || common.UnmarshalJsonStr(raw, &members) != nil ||
		len(members) != 8 || members["enabled"] == nil {
		return false, false
	}
	// Reuse the original-document checks for nulls, aliases and duplicates.
	if _, err := preserveCanvasExtensions(raw, raw); err != nil {
		return false, false
	}
	doc.TokenName = defaultTokenName
	probe, err := common.Marshal(doc)
	if err != nil {
		return false, false
	}
	cfg, err := decodeConfig(string(probe))
	if err != nil || len(cfg.missingFields()) != 0 || cfg.SiteURL != doc.SiteURL ||
		!slices.Equal(cfg.AllowedGroups, doc.AllowedGroups) || !slices.Equal(cfg.redirects(), doc.RedirectURIs) {
		return false, false
	}
	return cfg.Enabled, true
}

type updateConfigRequest struct {
	CanvasGroups common.RawMessage `json:"canvas_groups"`

	Enabled              *bool     `json:"enabled"`
	SiteURL              *string   `json:"site_url"`
	RedirectURIs         *[]string `json:"redirect_uris"`
	AllowedGroups        *[]string `json:"allowed_groups"`
	TokenName            *string   `json:"token_name"`
	CodeTTLSeconds       *int64    `json:"code_ttl_seconds"`
	Secret               string    `json:"secret"`
	RemovePreviousSecret bool      `json:"remove_previous_secret"`
	TextTokenEnabled     *bool     `json:"text_token_enabled"`
	TextTokenName        *string   `json:"text_token_name"`
	TextModels           *[]string `json:"text_models"`
}

// configForWrite reads the latest primary option, avoiding stale replica
// configuration when an admin saves immediately after a different node did.
func (h *handler) configForWrite(c *gin.Context) (Config, *string, error) {
	var option model.Option
	err := model.DB.WithContext(c.Request.Context()).Where("key = ?", configOptionKey).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return h.cfg, nil, nil
	}
	if err != nil {
		return Config{}, nil, err
	}
	cfg, err := decodeConfig(option.Value)
	return cfg, &option.Value, err
}

func (h *handler) putConfig(c *gin.Context) {
	var req updateConfigRequest
	if !decodeCanvasEdit(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10), &req) {
		respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Invalid canvas link configuration"})
		return
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	cfg, expected, err := h.configForWrite(c)
	if err != nil {
		respondError(c, errInternal)
		return
	}
	// Old dashboards may echo the list. Never let an unsupported edit,
	// stale echo or implicit clear change access when rolling back to V1.
	echoed, err := decodeLegacyCanvasGroups(req.CanvasGroups)
	changedPolicy := req.CanvasGroups != nil && !slices.Equal(echoed, cfg.legacyCanvasGroups)
	reactivating := req.Enabled != nil && *req.Enabled && !cfg.Enabled
	changedMembers := req.AllowedGroups != nil && !slices.Equal(cleanList(*req.AllowedGroups), cfg.AllowedGroups)
	if err != nil || changedPolicy || len(cfg.legacyCanvasGroups) != 0 && (reactivating || changedMembers) {
		respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Invalid canvas link configuration"})
		return
	}
	previousSite, previousDefault := cfg.SiteURL, cfg.suggestedRedirectURI()
	redirects := cfg.redirects()
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.SiteURL != nil {
		cfg.SiteURL = *req.SiteURL
		// A deployment changing its site should not retain the old implicit
		// callback. Explicit additional callbacks remain an admin choice.
		if req.RedirectURIs == nil && previousSite != cfg.SiteURL && (len(redirects) == 0 || len(redirects) == 1 && redirects[0] == previousDefault) {
			redirects = nil
		}
	}
	if req.RedirectURIs != nil {
		redirects = *req.RedirectURIs
	}
	if req.AllowedGroups != nil {
		cfg.AllowedGroups = *req.AllowedGroups
	}
	if req.TokenName != nil {
		cfg.TokenName = *req.TokenName
	}
	if req.CodeTTLSeconds != nil {
		cfg.CodeTTLSeconds = *req.CodeTTLSeconds
	}
	if req.TextTokenEnabled != nil {
		cfg.TextTokenEnabled = *req.TextTokenEnabled
	}
	if req.TextTokenName != nil {
		cfg.TextTokenName = *req.TextTokenName
	}
	if req.TextModels != nil {
		cfg.TextModels = *req.TextModels
	}
	if secret := strings.TrimSpace(req.Secret); secret != "" {
		if err := validateSecret(secret); err != nil {
			respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", err.Error()})
			return
		}
		cfg.secretDigests = [][sha256.Size]byte{sha256.Sum256([]byte(secret))}
	}
	if req.RemovePreviousSecret && len(cfg.secretDigests) > 1 {
		cfg.secretDigests = append([][sha256.Size]byte{}, cfg.secretDigests[0])
	}
	if err := cfg.normalize(redirects); err != nil {
		respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", err.Error()})
		return
	}
	if cfg.Enabled && len(cfg.missingFields()) > 0 {
		respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Complete the site URL and shared secret before enabling canvas link"})
		return
	}
	if req.TextModels != nil {
		if rejected := nonTextModels(cfg.TextModels, model.GetPricing()); len(rejected) > 0 {
			respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG",
				"text_models must list text models only; not text models: " + strings.Join(rejected, ", ")})
			return
		}
	}
	if err := saveConfig(c, cfg, expected); err != nil {
		respondConfigSaveError(c, err)
		return
	}
	action := "canvas_link.config.update"
	if req.RemovePreviousSecret {
		action = "canvas_link.secret.retire_previous"
	}
	view := viewConfig(cfg, "database", nil)
	var revocation *textTokenRevocation
	if !cfg.TextTokenEnabled {
		// Turning the text token off revokes keys already issued, and every
		// later save with it off retries any key that could not be deleted.
		revocation = revokeTextTokens(model.DB.WithContext(c.Request.Context()))
		view.TextTokensPendingRevocation = revocation.failed
	}
	h.auditConfig(c, action, cfg, revocation)
	respondSuccess(c, view)
}

// nonTextModels returns the configured names that are not text models: image
// generation names, and models whose catalogue entry offers no chat endpoint,
// a media or embedding endpoint, or declares output without text. A name the
// catalogue does not know yet is accepted, so the list can be prepared before
// its channels exist.
func nonTextModels(names []string, catalogue []model.Pricing) []string {
	textEndpoints := []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse,
		constant.EndpointTypeAnthropic, constant.EndpointTypeGemini}
	mediaEndpoints := []constant.EndpointType{constant.EndpointTypeImageGeneration, constant.EndpointTypeOpenAIVideo,
		constant.EndpointTypeEmbeddings, constant.EndpointTypeJinaRerank}
	var rejected []string
	for _, name := range names {
		if common.IsImageGenerationModel(name) {
			rejected = append(rejected, name)
			continue
		}
		index := slices.IndexFunc(catalogue, func(row model.Pricing) bool { return row.ModelName == name })
		if index < 0 {
			continue
		}
		row := catalogue[index]
		endpoints := row.SupportedEndpointTypes
		if len(row.OutputModalities) > 0 && !slices.Contains(row.OutputModalities, "text") ||
			len(endpoints) > 0 && !slices.ContainsFunc(endpoints, func(e constant.EndpointType) bool { return slices.Contains(textEndpoints, e) }) ||
			slices.ContainsFunc(endpoints, func(e constant.EndpointType) bool { return slices.Contains(mediaEndpoints, e) }) {
			rejected = append(rejected, name)
		}
	}
	return rejected
}

// textTokenRevocation counts the bound text tokens a save deleted and those
// that could not be deleted yet.
type textTokenRevocation struct {
	revoked int
	failed  int
}

// revokeTextTokens deletes every token bound in canvas_link_text_bindings. A
// deleted token no longer authenticates, and the next exchange after the text
// token is turned on again creates a new one. A token still settling a
// request is refused by the host and counted as failed.
func revokeTextTokens(db *gorm.DB) *textTokenRevocation {
	result := &textTokenRevocation{}
	var tokens []model.Token
	bound := db.Model(&TextBinding{}).Select("token_id")
	if err := db.Select("id", "user_id").Where("id IN (?)", bound).Order("id").Find(&tokens).Error; err != nil {
		common.SysError(common.LogText("canvas link text token revocation lookup failed: %v", err))
		result.failed = -1
		return result
	}
	for i := range tokens {
		if err := tokens[i].Delete(); err != nil {
			common.SysError(common.LogText("canvas link text token %d revocation failed: %v", tokens[i].Id, err))
			result.failed++
			continue
		}
		result.revoked++
	}
	return result
}

func saveConfig(c *gin.Context, cfg Config, expected *string) error {
	raw, err := encodeConfig(cfg)
	if err != nil {
		return err
	}
	if expected != nil {
		raw, err = preserveCanvasExtensions(*expected, raw)
		if err != nil {
			return err
		}
	}
	// This publishes the local option and bumps the host sync revision; Redis
	// notification and periodic polling both converge other nodes.
	return model.CompareAndSwapPrivateOption(c.Request.Context(), configOptionKey, expected, raw)
}

func (h *handler) rotateSecret(c *gin.Context) {
	var req struct {
		KeepPrevious *bool `json:"keep_previous"`
	}
	if c.Request.ContentLength != 0 {
		if !decodeCanvasEdit(http.MaxBytesReader(c.Writer, c.Request.Body, 1024), &req) {
			respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Invalid secret rotation request"})
			return
		}
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	cfg, expected, err := h.configForWrite(c)
	if err != nil {
		respondError(c, errInternal)
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		respondError(c, errInternal)
		return
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	digests := [][sha256.Size]byte{sha256.Sum256([]byte(secret))}
	if (req.KeepPrevious == nil || *req.KeepPrevious) && len(cfg.secretDigests) > 0 {
		digests = append(digests, cfg.secretDigests[0])
	}
	cfg.secretDigests = digests
	if err := cfg.normalize(cfg.redirects()); err != nil {
		respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", err.Error()})
		return
	}
	if err := saveConfig(c, cfg, expected); err != nil {
		respondConfigSaveError(c, err)
		return
	}
	h.auditConfig(c, "canvas_link.secret.rotate", cfg, nil)
	// The secret is never stored in options or audit logs. This response is
	// the only opportunity to copy it into the Canvas deployment environment.
	respondSuccess(c, gin.H{"secret": secret, "config": viewConfig(cfg, "database", nil)})
}

func (h *handler) auditConfig(c *gin.Context, action string, cfg Config, revocation *textTokenRevocation) {
	params := model.AuditFields{
		"enabled": cfg.Enabled, "site_url": cfg.SiteURL, "secret_slots": len(cfg.secretDigests),
		"text_token_enabled": cfg.TextTokenEnabled, "text_models_count": len(cfg.TextModels),
	}
	if revocation != nil {
		params["text_tokens_revoked"], params["text_tokens_revoke_failed"] = revocation.revoked, revocation.failed
	}
	common.SetContextKey(c, constant.ContextKeyAuditLogged, true)
	model.RecordAuditLog(c, model.AuditLog{
		UserId: c.GetInt("id"), Username: c.GetString("username"), ActorRole: c.GetInt("role"),
		Category: model.AuditCategorySecurity, Action: action, Status: http.StatusOK, Success: true,
		Content: "Canvas link configuration updated",
		Other:   model.AuditOther{Op: &model.AuditOperation{Action: action, Params: params}},
	})
}

func respondConfigSaveError(c *gin.Context, err error) {
	if errors.Is(err, errCanvasDocument) {
		respondError(c, &apiError{http.StatusConflict, "CANVAS_LINK_CONFIG_REVIEW_REQUIRED", "Invalid canvas link configuration"})
		return
	}
	if errors.Is(err, model.ErrOptionChanged) {
		respondError(c, &apiError{http.StatusConflict, "CANVAS_LINK_CONFIG_CHANGED", "Canvas link configuration changed. Reload the page and try again."})
		return
	}
	respondError(c, errInternal)
}
