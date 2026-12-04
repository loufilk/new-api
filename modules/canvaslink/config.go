package canvaslink

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	minSecretBytes        = 32
	maxSecrets            = 2
	maxRedirectURIBytes   = 2048
	maxTokenNameRunes     = 50
	defaultTokenName      = "万川画布"
	defaultCodeTTLSeconds = 60
	minCodeTTLSeconds     = 10
	maxCodeTTLSeconds     = 600
)

// Config is the validated CANVAS_LINK_* environment contract. A disabled
// module keeps its routes registered and answers CANVAS_LINK_DISABLED.
type Config struct {
	Enabled        bool
	SiteURL        string
	AllowedGroups  []string
	TokenName      string
	CodeTTLSeconds int64
	// secretDigests holds the SHA-256 of each shared secret, compared in
	// constant time; the raw secrets are not kept.
	secretDigests [][sha256.Size]byte
	// redirectURLs maps each allowlisted callback, byte for byte, to its
	// parsed form.
	redirectURLs map[string]*url.URL
}

// LoadConfig reads CANVAS_LINK_* from the process environment. An enabled
// module with a weak secret or an incomplete redirect allowlist refuses to
// start instead of silently running with an unsafe link contract.
func LoadConfig() (Config, error) {
	enabled := strings.TrimSpace(os.Getenv("CANVAS_LINK_ENABLED"))
	cfg := Config{Enabled: strings.EqualFold(enabled, "true")}
	if !cfg.Enabled {
		return cfg, nil
	}

	for secret := range strings.SplitSeq(os.Getenv("CANVAS_LINK_SECRET"), ",") {
		secret = strings.TrimSpace(secret)
		if secret == "" {
			continue
		}
		if len(secret) < minSecretBytes {
			return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_SECRET values must be at least %d bytes", minSecretBytes)
		}
		cfg.secretDigests = append(cfg.secretDigests, sha256.Sum256([]byte(secret)))
	}
	if len(cfg.secretDigests) == 0 {
		return Config{}, errors.New("canvaslink: CANVAS_LINK_SECRET is required when CANVAS_LINK_ENABLED=true")
	}
	if len(cfg.secretDigests) > maxSecrets {
		return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_SECRET accepts at most %d comma-separated values", maxSecrets)
	}

	cfg.redirectURLs = map[string]*url.URL{}
	for redirectURI := range strings.SplitSeq(os.Getenv("CANVAS_LINK_REDIRECT_URIS"), ",") {
		redirectURI = strings.TrimSpace(redirectURI)
		if redirectURI == "" {
			continue
		}
		if len(redirectURI) > maxRedirectURIBytes {
			return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_REDIRECT_URIS entries must not exceed %d bytes", maxRedirectURIBytes)
		}
		parsed, err := parseAbsoluteHTTPURL(redirectURI)
		if err != nil {
			return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_REDIRECT_URIS entry %q: %w", redirectURI, err)
		}
		cfg.redirectURLs[redirectURI] = parsed
	}
	if len(cfg.redirectURLs) == 0 {
		return Config{}, errors.New("canvaslink: CANVAS_LINK_REDIRECT_URIS is required when CANVAS_LINK_ENABLED=true")
	}

	cfg.SiteURL = strings.TrimSpace(os.Getenv("CANVAS_LINK_SITE_URL"))
	if cfg.SiteURL == "" {
		return Config{}, errors.New("canvaslink: CANVAS_LINK_SITE_URL is required when CANVAS_LINK_ENABLED=true")
	}
	if _, err := parseAbsoluteHTTPURL(cfg.SiteURL); err != nil {
		return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_SITE_URL: %w", err)
	}

	for group := range strings.SplitSeq(os.Getenv("CANVAS_LINK_ALLOWED_GROUPS"), ",") {
		if group = strings.TrimSpace(group); group != "" {
			cfg.AllowedGroups = append(cfg.AllowedGroups, group)
		}
	}

	cfg.TokenName = strings.TrimSpace(os.Getenv("CANVAS_LINK_TOKEN_NAME"))
	if cfg.TokenName == "" {
		cfg.TokenName = defaultTokenName
	}
	if utf8.RuneCountInString(cfg.TokenName) > maxTokenNameRunes {
		return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_TOKEN_NAME must not exceed %d characters", maxTokenNameRunes)
	}

	cfg.CodeTTLSeconds = defaultCodeTTLSeconds
	if raw := strings.TrimSpace(os.Getenv("CANVAS_LINK_CODE_TTL_SECONDS")); raw != "" {
		ttl, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ttl < minCodeTTLSeconds || ttl > maxCodeTTLSeconds {
			return Config{}, fmt.Errorf("canvaslink: CANVAS_LINK_CODE_TTL_SECONDS must be an integer between %d and %d", minCodeTTLSeconds, maxCodeTTLSeconds)
		}
		cfg.CodeTTLSeconds = ttl
	}
	return cfg, nil
}

func parseAbsoluteHTTPURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("must use http or https")
	}
	if parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return nil, errors.New("must be an absolute URL without credentials or fragment")
	}
	return parsed, nil
}
