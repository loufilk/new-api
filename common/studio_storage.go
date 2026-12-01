package common

import (
	"net/url"
	"os"
	"strings"
)

// defaultStudioStorageMaxRecordBytes is the service's own default record cap.
const defaultStudioStorageMaxRecordBytes = 2 << 20

// Studio storage service the gateway forwards /api/studio/storage to. Both
// values are empty unless both are configured and the URL is usable; the
// studio then keeps its data in the browser.
var (
	// StudioStorageURL is the service base URL without a trailing slash.
	StudioStorageURL string
	// StudioStorageToken is the shared secret sent to the service. It must
	// never be logged or returned to a client.
	StudioStorageToken string
	// StudioStorageMaxRecordBytes caps a record upload at the gateway. Keep it
	// equal to the service's STUDIO_STORAGE_MAX_RECORD_BYTES.
	StudioStorageMaxRecordBytes = defaultStudioStorageMaxRecordBytes
)

// StudioStorageEnabled reports whether the gateway has a storage service to
// forward to.
func StudioStorageEnabled() bool {
	return StudioStorageURL != "" && StudioStorageToken != ""
}

// InitStudioStorageEnv reads STUDIO_STORAGE_URL and STUDIO_STORAGE_TOKEN.
func InitStudioStorageEnv() {
	StudioStorageURL, StudioStorageToken = "", ""
	StudioStorageMaxRecordBytes = GetEnvOrDefault("STUDIO_STORAGE_MAX_RECORD_BYTES", defaultStudioStorageMaxRecordBytes)
	if StudioStorageMaxRecordBytes <= 0 {
		SysError(LogText("%s must be positive, using default value: %d", "STUDIO_STORAGE_MAX_RECORD_BYTES", defaultStudioStorageMaxRecordBytes))
		StudioStorageMaxRecordBytes = defaultStudioStorageMaxRecordBytes
	}

	rawURL := strings.TrimRight(strings.TrimSpace(os.Getenv("STUDIO_STORAGE_URL")), "/")
	token := strings.TrimSpace(os.Getenv("STUDIO_STORAGE_TOKEN"))
	if rawURL == "" && token == "" {
		return
	}
	if rawURL == "" || token == "" {
		SysError(LogText("studio storage is disabled: STUDIO_STORAGE_URL and STUDIO_STORAGE_TOKEN must both be set"))
		return
	}
	// The value is not printed: a rejected URL may carry credentials.
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		SysError(LogText("studio storage is disabled: STUDIO_STORAGE_URL must be an http or https URL without credentials, query or fragment"))
		return
	}
	StudioStorageURL, StudioStorageToken = rawURL, token
}
