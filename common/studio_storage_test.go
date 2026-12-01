package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInitStudioStorageEnv(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	savedURL, savedToken, savedMax := StudioStorageURL, StudioStorageToken, StudioStorageMaxRecordBytes
	t.Cleanup(func() {
		StudioStorageURL, StudioStorageToken, StudioStorageMaxRecordBytes = savedURL, savedToken, savedMax
	})

	cases := []struct {
		name      string
		url       string
		token     string
		wantURL   string
		wantToken string
	}{
		{name: "unset"},
		{name: "http", url: "http://10.0.0.5:8080", token: token, wantURL: "http://10.0.0.5:8080", wantToken: token},
		{name: "trailing slash is trimmed", url: "https://storage.internal/", token: token, wantURL: "https://storage.internal", wantToken: token},
		{name: "base path is kept", url: "https://proxy.internal/studio//", token: " " + token + " ", wantURL: "https://proxy.internal/studio", wantToken: token},
		{name: "url without token", url: "http://10.0.0.5:8080"},
		{name: "token without url", token: token},
		{name: "blank token", url: "http://10.0.0.5:8080", token: "   "},
		{name: "no scheme", url: "10.0.0.5:8080", token: token},
		{name: "file scheme", url: "file:///data", token: token},
		{name: "ftp scheme", url: "ftp://10.0.0.5", token: token},
		{name: "no host", url: "http://", token: token},
		{name: "credentials in url", url: "http://user:pass@10.0.0.5:8080", token: token},
		{name: "query in url", url: "http://10.0.0.5:8080/?a=1", token: token},
		{name: "unparsable", url: "http://[::1", token: token},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Start from an enabled state: a bad configuration must clear it.
			StudioStorageURL, StudioStorageToken = "http://previous", token
			t.Setenv("STUDIO_STORAGE_URL", tc.url)
			t.Setenv("STUDIO_STORAGE_TOKEN", tc.token)

			InitStudioStorageEnv()

			assert.Equal(t, tc.wantURL, StudioStorageURL)
			assert.Equal(t, tc.wantToken, StudioStorageToken)
		})
	}
}
