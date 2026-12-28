package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func BenchmarkPublicStatusWithNotices(b *testing.B) {
	cfg := console_setting.GetConsoleSetting()
	original := *cfg
	b.Cleanup(func() { *cfg = original })
	notices := make([]map[string]any, 59)
	for i := range notices {
		notices[i] = map[string]any{"id": i + 1, "publishDate": fmt.Sprintf("2026-12-01T06:%02d:00Z", i), "type": "info", "content": strings.Repeat("Service status. ", 18), "group": "private"}
	}
	raw, err := common.Marshal(notices)
	require.NoError(b, err)
	cfg.AnnouncementsEnabled = true
	cfg.Announcements = string(raw)
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = req
		GetStatus(c)
		if w.Code != http.StatusOK {
			b.Fatalf("unexpected response: %d", w.Code)
		}
	}
}

func TestStatusKeepsAnnouncementChangesAndPrivacy(t *testing.T) {
	cfg := console_setting.GetConsoleSetting()
	original := *cfg
	t.Cleanup(func() { *cfg = original })
	for _, tc := range []struct {
		name          string
		enabled       bool
		raw, expected string
	}{
		{"first published", true, `[{"group":"private-group","content":"Before","id":1}]`, `[{"content":"Before","id":1}]`},
		{"same ID edited", true, `[{"group":"private-group","content":"After!","id":1}]`, `[{"content":"After!","id":1}]`},
		{"disabled", false, `[{"content":"hidden"}]`, ""},
		{"re-enabled", true, `[{"content":"After!","id":1,"metadata":{"id":"private-group"}}]`, `[{"content":"After!","id":1}]`},
		{"cleared", true, "", "[]"},
		{"invalid config cannot replay the previous notice", true, "invalid", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.AnnouncementsEnabled = tc.enabled
			cfg.Announcements = tc.raw
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
			GetStatus(c)
			require.Equal(t, 200, w.Code)
			assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			assert.NotContains(t, w.Body.String(), "private-group")
			var res struct {
				Data map[string]common.RawMessage `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &res))
			if !tc.enabled {
				assert.NotContains(t, res.Data, "announcements")
				return
			}
			assert.JSONEq(t, tc.expected, string(res.Data["announcements"]))
		})
	}
}

type statusLockWriter struct {
	*httptest.ResponseRecorder
	unlocked bool
}

func (w *statusLockWriter) Write(b []byte) (int, error) {
	w.unlocked = common.OptionMapRWMutex.TryLock()
	if w.unlocked {
		common.OptionMapRWMutex.Unlock()
	}
	return w.ResponseRecorder.Write(b)
}

func TestStatusReleasesSettingsBeforeClientWrite(t *testing.T) {
	w := &statusLockWriter{ResponseRecorder: httptest.NewRecorder()}
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	GetStatus(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, w.unlocked)
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))
}
