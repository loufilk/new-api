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
	defaultCodeTTLSeconds = 60
	minCodeTTLSeconds     = 10
	maxCodeTTLSeconds     = 600
	// The Secret suffix makes the host's generic options endpoint omit this
	// entire record. Only the module's redacted management view is exposed.
	configOptionKey = "CanvasLinkConfigSecret"
)

// Config is an immutable, validated snapshot. Only digests of the server's
// shared secrets are kept, and model requests never consult this module.
type Config struct {
	Enabled        bool
	SiteURL        string
	AllowedGroups  []string
	TokenName      string
	CodeTTLSeconds int64
	secretDigests  [][sha256.Size]byte
	redirectURLs   map[string]*url.URL
}

type storedConfig struct {
	Version        int      `json:"version"`
	Enabled        bool     `json:"enabled"`
	SiteURL        string   `json:"site_url"`
	RedirectURIs   []string `json:"redirect_uris"`
	AllowedGroups  []string `json:"allowed_groups"`
	TokenName      string   `json:"token_name"`
	CodeTTLSeconds int64    `json:"code_ttl_seconds"`
	SecretDigests  []string `json:"secret_digests"`
}

// LoadConfig supports existing CANVAS_LINK_* deployments. Settings saved in
// the admin page take precedence through the host's replicated options cache.
func LoadConfig() (Config, error) {
	cfg := Config{
		Enabled:        strings.EqualFold(strings.TrimSpace(os.Getenv("CANVAS_LINK_ENABLED")), "true"),
		SiteURL:        strings.TrimRight(strings.TrimSpace(os.Getenv("CANVAS_LINK_SITE_URL")), "/"),
		TokenName:      strings.TrimSpace(os.Getenv("CANVAS_LINK_TOKEN_NAME")),
		CodeTTLSeconds: defaultCodeTTLSeconds,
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
		RedirectURIs: cfg.redirects(), AllowedGroups: cfg.AllowedGroups,
		TokenName: cfg.TokenName, CodeTTLSeconds: cfg.CodeTTLSeconds}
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
	cfg := Config{Enabled: stored.Enabled, SiteURL: stored.SiteURL, AllowedGroups: stored.AllowedGroups,
		TokenName: stored.TokenName, CodeTTLSeconds: stored.CodeTTLSeconds}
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
