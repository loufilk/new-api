package canvaslink

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

const (
	minSecretBytes        = 32
	maxSecretBytes        = 1024
	maxSecrets            = 2
	maxRedirectURIBytes   = 2048
	maxRedirectURIs       = 16
	maxTokenNameRunes     = 50
	defaultTokenName      = "Canvas Studio"
	defaultTextTokenName  = "万川画布·文本"
	maxTextModels         = 50
	maxTextModelBytes     = 128
	defaultCodeTTLSeconds = 60
	minCodeTTLSeconds     = 10
	maxCodeTTLSeconds     = 600
	// The Secret suffix makes the host's generic options endpoint omit this
	// entire record. Only the module's redacted management view is exposed.
	configOptionKey = "CanvasLinkConfigSecret"
)

// Config is an immutable, validated snapshot. Only digests of the server's
// shared secrets are kept, including during rotation.
type Config struct {
	Enabled        bool
	SiteURL        string
	AllowedGroups  []string
	CanvasGroups   []string
	TokenName      string
	CodeTTLSeconds int64
	// The text token is a second bound key limited to TextModels. Changing
	// the list affects keys created afterwards; issued keys keep their limits.
	TextTokenEnabled bool
	TextTokenName    string
	TextModels       []string
	secretDigests    [][sha256.Size]byte
	redirectURLs     map[string]*url.URL
}

// defaultTextModels is the initial text-model allowlist for the text token.
func defaultTextModels() []string {
	return []string{"claude-opus-5-5", "gpt-6.2-sol", "gemini-4-argon", "deepseek-v4-pro"}
}

type storedConfig struct {
	Version        int      `json:"version"`
	Enabled        bool     `json:"enabled"`
	SiteURL        string   `json:"site_url"`
	RedirectURIs   []string `json:"redirect_uris"`
	AllowedGroups  []string `json:"allowed_groups"`
	CanvasGroups   []string `json:"canvas_groups,omitempty"`
	TokenName      string   `json:"token_name"`
	CodeTTLSeconds int64    `json:"code_ttl_seconds"`
	SecretDigests  []string `json:"secret_digests"`
	// Optional so configurations saved before the text token keep version 1
	// and decode with its defaults; older binaries ignore the field.
	TextToken *storedTextToken `json:"text_token,omitempty"`
}

type storedTextToken struct {
	Enabled bool     `json:"enabled"`
	Name    string   `json:"name"`
	Models  []string `json:"models"`
}

// LoadConfig supports existing CANVAS_LINK_* deployments. Settings saved in
// the admin page take precedence through the host's replicated options cache.
func LoadConfig() (Config, error) {
	cfg := Config{
		Enabled:        strings.EqualFold(strings.TrimSpace(os.Getenv("CANVAS_LINK_ENABLED")), "true"),
		SiteURL:        strings.TrimRight(strings.TrimSpace(os.Getenv("CANVAS_LINK_SITE_URL")), "/"),
		TokenName:      strings.TrimSpace(os.Getenv("CANVAS_LINK_TOKEN_NAME")),
		CodeTTLSeconds: defaultCodeTTLSeconds,
		// The text token has no environment variables; the admin page owns it.
		TextTokenEnabled: true,
		TextModels:       defaultTextModels(),
	}
	for secret := range strings.SplitSeq(os.Getenv("CANVAS_LINK_SECRET"), ",") {
		if secret = strings.TrimSpace(secret); secret != "" {
			if err := validateSecret(secret); err != nil {
				return cfg, err
			}
			cfg.secretDigests = append(cfg.secretDigests, sha256.Sum256([]byte(secret)))
		}
	}
	if len(cfg.secretDigests) > maxSecrets {
		return cfg, fmt.Errorf("CANVAS_LINK_SECRET accepts at most %d comma-separated values", maxSecrets)
	}
	if raw := strings.TrimSpace(os.Getenv("CANVAS_LINK_CODE_TTL_SECONDS")); raw != "" {
		ttl, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return cfg, errors.New("CANVAS_LINK_CODE_TTL_SECONDS must be an integer")
		}
		cfg.CodeTTLSeconds = ttl
	}
	cfg.AllowedGroups = cleanList(strings.Split(os.Getenv("CANVAS_LINK_ALLOWED_GROUPS"), ","))
	redirects := cleanList(strings.Split(os.Getenv("CANVAS_LINK_REDIRECT_URIS"), ","))
	if err := cfg.normalize(redirects); err != nil {
		return cfg, err
	}
	if cfg.Enabled && len(cfg.missingFields()) > 0 {
		return cfg, errors.New("canvas link configuration is incomplete: " + strings.Join(cfg.missingFields(), ", "))
	}
	return cfg, nil
}

func validateSecret(secret string) error {
	if len(secret) < minSecretBytes || len(secret) > maxSecretBytes || strings.ContainsAny(secret, "\r\n,") {
		return fmt.Errorf("shared secret must be at least %d and at most %d bytes without commas or line breaks", minSecretBytes, maxSecretBytes)
	}
	return nil
}

func cleanList(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func (cfg *Config) normalize(redirects []string) error {
	cfg.SiteURL = strings.TrimRight(strings.TrimSpace(cfg.SiteURL), "/")
	if cfg.SiteURL != "" {
		parsed, err := parseAbsoluteHTTPURL(cfg.SiteURL)
		if err != nil || parsed.RawQuery != "" || parsed.ForceQuery {
			return errors.New("site_url must be an HTTPS URL without credentials, query or fragment (HTTP is allowed only for loopback development)")
		}
	}
	cfg.TokenName = strings.TrimSpace(cfg.TokenName)
	if cfg.TokenName == "" {
		cfg.TokenName = defaultTokenName
	}
	if utf8.RuneCountInString(cfg.TokenName) > maxTokenNameRunes {
		return fmt.Errorf("token_name must not exceed %d characters", maxTokenNameRunes)
	}
	cfg.TextTokenName = strings.TrimSpace(cfg.TextTokenName)
	if cfg.TextTokenName == "" {
		cfg.TextTokenName = defaultTextTokenName
	}
	if utf8.RuneCountInString(cfg.TextTokenName) > maxTokenNameRunes {
		return fmt.Errorf("text_token_name must not exceed %d characters", maxTokenNameRunes)
	}
	if cfg.TextTokenName == cfg.TokenName {
		return errors.New("text_token_name must differ from token_name")
	}
	// Token model limits are stored comma-separated, so a name containing a
	// separator would silently split into different models.
	cfg.TextModels = cleanList(cfg.TextModels)
	if len(cfg.TextModels) > maxTextModels {
		return fmt.Errorf("text_models must not exceed %d entries", maxTextModels)
	}
	for _, name := range cfg.TextModels {
		if len(name) > maxTextModelBytes || strings.ContainsAny(name, ",\r\n") {
			return fmt.Errorf("text_models entries must not exceed %d bytes or contain commas or line breaks", maxTextModelBytes)
		}
	}
	if cfg.TextTokenEnabled && len(cfg.TextModels) == 0 {
		return errors.New("text_models must not be empty when the text token is enabled")
	}
	if cfg.CodeTTLSeconds == 0 {
		cfg.CodeTTLSeconds = defaultCodeTTLSeconds
	}
	if cfg.CodeTTLSeconds < minCodeTTLSeconds || cfg.CodeTTLSeconds > maxCodeTTLSeconds {
		return fmt.Errorf("code_ttl_seconds must be between %d and %d", minCodeTTLSeconds, maxCodeTTLSeconds)
	}
	cfg.AllowedGroups = cleanList(cfg.AllowedGroups)
	if len(cfg.AllowedGroups) > 100 {
		return errors.New("allowed_groups must not exceed 100 entries")
	}
	for _, group := range cfg.AllowedGroups {
		if len(group) > 128 {
			return errors.New("allowed_groups contains an oversized group name")
		}
	}
	for _, name := range cfg.CanvasGroups {
		group := strings.TrimSpace(name)
		if group == "" || group == "auto" || group == "all" || len(group) > 128 {
			return errors.New("Canvas group names must be 1 to 128 bytes and cannot be auto or all")
		}
	}
	cfg.CanvasGroups = cleanList(cfg.CanvasGroups)
	if len(cfg.CanvasGroups) > 20 {
		return errors.New("Canvas-only groups must not exceed 20 entries")
	}
	redirects = cleanList(redirects)
	if len(redirects) == 0 && cfg.SiteURL != "" {
		redirects = []string{cfg.suggestedRedirectURI()}
	}
	if len(redirects) > maxRedirectURIs {
		return fmt.Errorf("redirect_uris must not exceed %d entries", maxRedirectURIs)
	}
	cfg.redirectURLs = make(map[string]*url.URL, len(redirects))
	for _, raw := range redirects {
		parsed, err := parseAbsoluteHTTPURL(raw)
		if err != nil {
			return fmt.Errorf("invalid redirect_uris: %w", err)
		}
		if parsed.Query().Has("code") || parsed.Query().Has("state") {
			return errors.New("redirect_uris must not contain code or state query parameters")
		}
		cfg.redirectURLs[raw] = parsed
	}
	return nil
}

func parseAbsoluteHTTPURL(raw string) (*url.URL, error) {
	if len(raw) > maxRedirectURIBytes {
		return nil, fmt.Errorf("URL must not exceed %d bytes", maxRedirectURIBytes)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("URL must use https (http is allowed for loopback development)")
	}
	if parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" || strings.ContainsAny(raw, "\\\r\n\t") {
		return nil, errors.New("URL must be absolute without credentials or fragment")
	}
	if parsed.Scheme == "http" {
		ip := net.ParseIP(parsed.Hostname())
		if parsed.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, errors.New("public URLs must use HTTPS")
		}
	}
	return parsed, nil
}

func (cfg Config) suggestedRedirectURI() string {
	if cfg.SiteURL == "" {
		return ""
	}
	return cfg.SiteURL + "/api/auth/callback"
}

func (cfg Config) redirects() []string {
	result := make([]string, 0, len(cfg.redirectURLs))
	for uri := range cfg.redirectURLs {
		result = append(result, uri)
	}
	sort.Strings(result)
	return result
}

func (cfg Config) missingFields() []string {
	fields := make([]string, 0, 3)
	if cfg.SiteURL == "" {
		fields = append(fields, "site_url")
	}
	if len(cfg.redirectURLs) == 0 {
		fields = append(fields, "redirect_uris")
	}
	if len(cfg.secretDigests) == 0 {
		fields = append(fields, "secret")
	}
	return fields
}

func encodeConfig(cfg Config) (string, error) {
	stored := storedConfig{Version: 1, Enabled: cfg.Enabled, SiteURL: cfg.SiteURL,
		RedirectURIs: cfg.redirects(), AllowedGroups: cfg.AllowedGroups, CanvasGroups: cfg.CanvasGroups,
		TokenName: cfg.TokenName, CodeTTLSeconds: cfg.CodeTTLSeconds,
		TextToken: &storedTextToken{Enabled: cfg.TextTokenEnabled, Name: cfg.TextTokenName, Models: cfg.TextModels}}
	for _, digest := range cfg.secretDigests {
		stored.SecretDigests = append(stored.SecretDigests, hex.EncodeToString(digest[:]))
	}
	encoded, err := common.Marshal(stored)
	return string(encoded), err
}

func decodeConfig(raw string) (Config, error) {
	var stored storedConfig
	if err := common.UnmarshalJsonStr(raw, &stored); err != nil || stored.Version != 1 || len(stored.SecretDigests) > maxSecrets {
		return Config{}, errors.New("invalid stored canvas link configuration")
	}
	cfg := Config{Enabled: stored.Enabled, SiteURL: stored.SiteURL, AllowedGroups: stored.AllowedGroups, CanvasGroups: stored.CanvasGroups,
		TokenName: stored.TokenName, CodeTTLSeconds: stored.CodeTTLSeconds,
		TextTokenEnabled: true, TextModels: defaultTextModels()}
	if stored.TextToken != nil {
		cfg.TextTokenEnabled, cfg.TextTokenName, cfg.TextModels = stored.TextToken.Enabled, stored.TextToken.Name, stored.TextToken.Models
	}
	for _, value := range stored.SecretDigests {
		digest, err := hex.DecodeString(value)
		if err != nil || len(digest) != sha256.Size {
			return Config{}, errors.New("invalid stored canvas link secret digest")
		}
		cfg.secretDigests = append(cfg.secretDigests, [sha256.Size]byte(digest))
	}
	if err := cfg.normalize(stored.RedirectURIs); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// renameStoredGroups follows a group rename in the stored member groups and
// canvas-only groups. A record that does not decode is left as it is: it
// already admits nobody. A new name the record cannot hold fails the rename,
// because storing it would make the whole record undecodable.
func renameStoredGroups(raw string, renamed map[string]string) (string, error) {
	cfg, err := decodeConfig(raw)
	if err != nil {
		return raw, nil
	}
	changed := false
	for _, groups := range [][]string{cfg.AllowedGroups, cfg.CanvasGroups} {
		for i, group := range groups {
			if target, ok := renamed[group]; ok {
				groups[i], changed = target, true
			}
		}
	}
	if !changed {
		return raw, nil
	}
	if err := cfg.normalize(cfg.redirects()); err != nil {
		return "", fmt.Errorf("canvas link configuration cannot hold the new group name: %w", err)
	}
	return encodeConfig(cfg)
}
