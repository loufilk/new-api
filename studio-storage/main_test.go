// This module allows no third-party dependencies, so these tests use plain comparisons instead of the repository's testify rule.
package main

import (
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	validToken := strings.Repeat("t", 32)
	cases := []struct {
		name    string
		env     map[string]string
		want    config
		wantErr string
	}{
		{
			name: "defaults",
			env:  map[string]string{"STUDIO_STORAGE_TOKEN": validToken},
			want: config{token: validToken, dataDir: "/data", addr: ":8080", maxRecordBytes: 2 << 20, maxBlobBytes: 512 << 20, userQuotaBytes: 5 << 30},
		},
		{
			name: "overrides",
			env: map[string]string{
				"STUDIO_STORAGE_TOKEN":            validToken,
				"STUDIO_STORAGE_DATA_DIR":         "/srv/studio",
				"STUDIO_STORAGE_ADDR":             "127.0.0.1:9000",
				"STUDIO_STORAGE_MAX_RECORD_BYTES": "1024",
				"STUDIO_STORAGE_MAX_BLOB_BYTES":   "2048",
				"STUDIO_STORAGE_USER_QUOTA_BYTES": "4096",
			},
			want: config{token: validToken, dataDir: "/srv/studio", addr: "127.0.0.1:9000", maxRecordBytes: 1024, maxBlobBytes: 2048, userQuotaBytes: 4096},
		},
		{name: "missing token", env: map[string]string{}, wantErr: "STUDIO_STORAGE_TOKEN"},
		{name: "short token", env: map[string]string{"STUDIO_STORAGE_TOKEN": strings.Repeat("t", 31)}, wantErr: "STUDIO_STORAGE_TOKEN"},
		{
			name:    "limit not a number",
			env:     map[string]string{"STUDIO_STORAGE_TOKEN": validToken, "STUDIO_STORAGE_MAX_BLOB_BYTES": "512MiB"},
			wantErr: "STUDIO_STORAGE_MAX_BLOB_BYTES",
		},
		{
			name:    "limit not positive",
			env:     map[string]string{"STUDIO_STORAGE_TOKEN": validToken, "STUDIO_STORAGE_USER_QUOTA_BYTES": "0"},
			wantErr: "STUDIO_STORAGE_USER_QUOTA_BYTES",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(func(name string) string { return tc.env[name] })
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one naming %s", err, tc.wantErr)
				}
				if strings.Contains(err.Error(), strings.Repeat("t", 31)) {
					t.Fatalf("error %q repeats the token", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("config = %+v, want %+v", got, tc.want)
			}
		})
	}
}
