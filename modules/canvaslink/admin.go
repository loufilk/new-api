package canvaslink

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
	EditRevision         string   `json:"edit_revision,omitempty"`
	ValidationCode       string   `json:"validation_code,omitempty"`
	Enabled              bool     `json:"enabled"`
	SiteURL              string   `json:"site_url"`
	RedirectURIs         []string `json:"redirect_uris"`
	CanvasGroups         []string `json:"canvas_groups"`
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
	ValidationError      string   `json:"validation_error,omitempty"`
	TextTokenEnabled     bool     `json:"text_token_enabled"`
	TextTokenName        string   `json:"text_token_name"`
	TextModels           []string `json:"text_models"`
	// TextTokensPendingRevocation counts text tokens a save with the text
	// token off could not delete yet; -1 when they could not be listed.
	TextTokensPendingRevocation int    `json:"text_tokens_pending_revocation,omitempty"`
	RevocationRevision          string `json:"revocation_revision,omitempty"`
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
		CanvasGroups:  append([]string{}, cfg.CanvasGroups...),
		AllowedGroups: append([]string{}, cfg.AllowedGroups...), TokenName: cfg.TokenName, CodeTTLSeconds: cfg.CodeTTLSeconds,
		SecretConfigured: len(cfg.secretDigests) > 0, SecretSlots: len(cfg.secretDigests),
		ConfigurationSource: source, Status: status, MissingFields: missing,
		SuggestedRedirectURI: cfg.suggestedRedirectURI(), AuthorizePath: "/canvas-link", ExchangePath: "/api/canvas-link/exchange",
		TextTokenEnabled: cfg.TextTokenEnabled, TextTokenName: cfg.TextTokenName, TextModels: append([]string{}, cfg.TextModels...)}
	if configErr != nil {
		view.MissingFields = append(view.MissingFields, "configuration")
		view.ValidationError = configErr.Error()
	}
	return view
}

func (h *handler) getConfig(c *gin.Context) {
	snapshot, err := h.editorSnapshot(c)
	if err != nil {
		respondError(c, errInternal)
		return
	}
	respondSuccess(c, snapshot.currentView(model.DB.WithContext(c.Request.Context())))
}

type updateConfigRequest struct {
	RetryRevocation      string    `json:"retry_revocation"`
	EditRevision         string    `json:"edit_revision"`
	Enabled              *bool     `json:"enabled"`
	SiteURL              *string   `json:"site_url"`
	RedirectURIs         *[]string `json:"redirect_uris"`
	CanvasGroups         *[]string `json:"canvas_groups"`
	AllowedGroups        *[]string `json:"allowed_groups"`
	TokenName            *string   `json:"token_name"`
	CodeTTLSeconds       *int64    `json:"code_ttl_seconds"`
	Secret               string    `json:"secret"`
	RemovePreviousSecret bool      `json:"remove_previous_secret"`
	TextTokenEnabled     *bool     `json:"text_token_enabled"`
	TextTokenName        *string   `json:"text_token_name"`
	TextModels           *[]string `json:"text_models"`
}

// Root editors read the primary, never the replicated option cache. The tag
// binds one Root to one exact document (including a missing row and its
// effective environment). It carries neither that document nor a secret hash.
type editorSnapshot struct {
	cfg      Config
	expected *string
	source   string
	revision string
	invalid  string
}

func editorRevision(id int, source, raw string) string {
	return common.GenerateHMACWithKey([]byte("canvas-editor-v1:"+common.CryptoSecret),
		strconv.Itoa(id)+"\x00"+source+"\x00"+raw)
}

func (s editorSnapshot) view() configView {
	if s.invalid != "" {
		view := viewConfig(Config{}, s.source, errors.New("Invalid canvas link configuration"))
		view.Status, view.ValidationCode = "incomplete", s.invalid
		return view
	}
	view := viewConfig(s.cfg, s.source, nil)
	view.EditRevision = s.revision
	return view
}

func (h *handler) editorSnapshot(c *gin.Context) (editorSnapshot, error) {
	var option model.Option
	res := model.DB.WithContext(c.Request.Context()).Where(&model.Option{Key: configOptionKey}).Limit(1).Find(&option)
	if res.Error != nil || c.GetInt("id") <= 0 || common.CryptoSecret == "" {
		return editorSnapshot{}, errInternal
	}
	s := editorSnapshot{source: "database", expected: &option.Value}
	var err error
	if res.RowsAffected == 0 {
		s.cfg, s.source, s.expected = h.cfg, "default", nil
		if h.cfg.SiteURL != "" || h.cfg.Enabled || len(h.cfg.secretDigests) != 0 || h.envErr != nil {
			s.source = "environment"
		}
		// A well-formed but incomplete environment can still be configured.
		if h.envErr != nil && !errors.Is(h.envErr, errIncomplete) {
			err = h.envErr
		} else if option.Value, err = encodeConfig(h.cfg); err != nil {
			return editorSnapshot{}, errInternal
		}
	} else {
		s.cfg, err = decodeConfig(option.Value)
	}
	if err != nil {
		s.invalid = "INVALID_CONFIGURATION"
		if errors.Is(err, errLegacyNameConflict) {
			s.invalid = "LEGACY_TOKEN_NAME_CONFLICT"
		}
		return s, nil
	}
	s.revision = editorRevision(c.GetInt("id"), s.source, option.Value)
	return s, nil
}

// Matching this exact snapshot first extends the existing transactional SQL
// CAS to cover the time the draft spent open in the browser.
func (h *handler) configForWrite(c *gin.Context, revision string) (Config, *string, error) {
	s, err := h.editorSnapshot(c)
	if err != nil {
		return Config{}, nil, err
	}
	if s.revision == "" || !hmac.Equal([]byte(s.revision), []byte(revision)) {
		return Config{}, nil, model.ErrOptionChanged
	}
	return s.cfg, s.expected, nil
}

func rejectUnversionedWrite(c *gin.Context) {
	respondConfigSaveError(c, model.ErrOptionChanged)
}

func (h *handler) putConfig(c *gin.Context) {
	var req updateConfigRequest
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10), &req); err != nil {
		respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Invalid canvas link configuration"})
		return
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	cfg, expected, err := h.configForWrite(c, req.EditRevision)
	if err != nil {
		respondConfigSaveError(c, err)
		return
	}
	db := model.DB.WithContext(c.Request.Context())
	if req.RetryRevocation != "" {
		// Standalone Root action only. Do not save other edits, issue keys,
		// or alter the policy. The tag is issued only for a disabled snapshot
		// with pending or unknown work, and is not an authorization token.
		retry := updateConfigRequest{EditRevision: req.EditRevision, RetryRevocation: req.RetryRevocation}
		if req != retry || expected == nil || cfg.TextTokenEnabled ||
			!hmac.Equal([]byte(revocationRevision(req.EditRevision)), []byte(req.RetryRevocation)) {
			respondConfigSaveError(c, model.ErrOptionChanged)
			return
		}
		snapshot := editorSnapshot{cfg: cfg, expected: expected, source: "database", revision: req.EditRevision}
		revocation := snapshot.revokeTextTokens(db)
		h.auditConfig(c, "canvas_link.text_token.retry_revocation", cfg, revocation)
		respondSuccess(c, snapshot.currentView(db))
		return
	}
	wasTextEnabled := cfg.TextTokenEnabled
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
	previousGroups := cfg.CanvasGroups
	if req.CanvasGroups != nil {
		cfg.CanvasGroups = *req.CanvasGroups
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
	for _, group := range cfg.CanvasGroups {
		if slices.Contains(previousGroups, group) {
			continue
		}
		if !ratio_setting.ContainsGroupRatio(group) {
			respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Each canvas-only group must exist in the group ratio table"})
			return
		}
		if !model.IsExclusiveGroup(group) {
			respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Only exclusive groups can be added to canvas-only groups"})
			return
		}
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
	saved, err := saveConfig(c, cfg, expected)
	if err != nil {
		respondConfigSaveError(c, err)
		return
	}
	action := "canvas_link.config.update"
	if req.RemovePreviousSecret {
		action = "canvas_link.secret.retire_previous"
	}
	var revocation *textTokenRevocation
	if wasTextEnabled && !cfg.TextTokenEnabled {
		revocation = saved.revokeTextTokens(db)
	}
	h.auditConfig(c, action, cfg, revocation)
	view := saved.currentView(db)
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

func boundTextTokens(db *gorm.DB) *gorm.DB {
	bound := db.Model(&TextBinding{}).Select("token_id, user_id")
	return db.Model(&model.Token{}).Where("(id, user_id) IN (?)", bound)
}

func revocationRevision(editRevision string) string {
	return common.GenerateHMACWithKey([]byte("canvas-retry-revocation-v1:"+common.CryptoSecret), editRevision)
}

// A previous save may have stopped partway through revocation. Never report
// an unreadable list as empty. The ordinary (enabled) GET does no such scan.
func (s editorSnapshot) currentView(db *gorm.DB) configView {
	view := s.view()
	if s.invalid == "" && !s.cfg.TextTokenEnabled && s.expected != nil {
		var count int64
		var current model.Option
		if err := boundTextTokens(db).Count(&count).Error; err != nil {
			view.TextTokensPendingRevocation = -1
		} else {
			view.TextTokensPendingRevocation = int(count)
		}
		// A concurrent switch must never turn another generation's count
		// into a retryable set for this draft.
		if err := db.Where(&model.Option{Key: configOptionKey}).Take(&current).Error; err != nil || current.Value != *s.expected {
			view.TextTokensPendingRevocation = -1
		} else if view.TextTokensPendingRevocation != 0 {
			view.RevocationRevision = revocationRevision(s.revision)
		}
	}
	return view
}

// The initial listing is NOT authority to delete. Re-read the disabled
// generation and the precise owner/binding inside each deletion transaction.
// CAS and InsertBound use the same namespace lock, even on other nodes.
func (s editorSnapshot) revokeTextTokens(db *gorm.DB) *textTokenRevocation {
	result := &textTokenRevocation{}
	var tokens []model.Token
	if s.expected == nil || s.cfg.TextTokenEnabled || s.invalid != "" ||
		boundTextTokens(db).Select("id", "user_id").Order("id").Find(&tokens).Error != nil {
		result.failed = -1
		return result
	}
	for i := range tokens {
		token := &tokens[i]
		err := token.DeleteBoundIf(db.Statement.Context, func(tx *gorm.DB) error {
			var option model.Option
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
				Where(&model.Option{Key: configOptionKey}).Take(&option).Error; err != nil {
				return err
			}
			if option.Value != *s.expected {
				return model.ErrOptionChanged
			}
			return tx.Clauses(clause.Locking{Strength: "SHARE"}).
				Where("user_id = ? AND token_id = ?", token.UserId, token.Id).Take(&TextBinding{}).Error
		})
		if errors.Is(err, model.ErrOptionChanged) || db.Statement.Context.Err() != nil {
			result.failed = -1
			return result
		}
		if err != nil {
			common.SysError(common.LogText("canvas link text token %d revocation deferred", token.Id))
			result.failed++
			continue
		}
		result.revoked++
	}
	return result
}

func saveConfig(c *gin.Context, cfg Config, expected *string) (editorSnapshot, error) {
	raw, err := encodeConfigForEditor(cfg, rand.Text())
	if err != nil {
		return editorSnapshot{}, err
	}
	if err := model.CompareAndSwapPrivateOption(c.Request.Context(), configOptionKey, expected, raw); err != nil {
		return editorSnapshot{}, err
	}
	// Never reload here: another writer may already have advanced the row.
	return editorSnapshot{cfg: cfg, source: "database", expected: &raw, revision: editorRevision(c.GetInt("id"), "database", raw)}, nil
}

func (h *handler) rotateSecret(c *gin.Context) {
	var req struct {
		EditRevision string `json:"edit_revision"`
		KeepPrevious *bool  `json:"keep_previous"`
	}
	if c.Request.ContentLength != 0 {
		if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 1024), &req); err != nil {
			respondError(c, &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CONFIG", "Invalid secret rotation request"})
			return
		}
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	cfg, expected, err := h.configForWrite(c, req.EditRevision)
	if err != nil {
		respondConfigSaveError(c, err)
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
	saved, err := saveConfig(c, cfg, expected)
	if err != nil {
		respondConfigSaveError(c, err)
		return
	}
	h.auditConfig(c, "canvas_link.secret.rotate", cfg, nil)
	// The secret is never stored in options or audit logs. This response is
	// the only opportunity to copy it into the Canvas deployment environment.
	respondSuccess(c, gin.H{"secret": secret, "config": saved.currentView(model.DB.WithContext(c.Request.Context()))})
}

func (h *handler) auditConfig(c *gin.Context, action string, cfg Config, revocation *textTokenRevocation) {
	params := model.AuditFields{
		"enabled": cfg.Enabled, "site_url": cfg.SiteURL, "secret_slots": len(cfg.secretDigests),
		"text_token_enabled": cfg.TextTokenEnabled, "text_models_count": len(cfg.TextModels),
		"canvas_groups": cfg.CanvasGroups, "allowed_groups": cfg.AllowedGroups,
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
	if errors.Is(err, model.ErrOptionChanged) {
		respondError(c, &apiError{http.StatusConflict, "CANVAS_LINK_CONFIG_CHANGED", "Canvas link configuration changed. Reload the page and try again."})
		return
	}
	respondError(c, errInternal)
}
