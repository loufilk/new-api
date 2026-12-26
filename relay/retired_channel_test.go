package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetiredClineCannotUseOpenAIAdaptor(t *testing.T) {
	for _, url := range []string{"", "https://synthetic.invalid"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
		ch := &model.Channel{Id: 64, Type: 64, Name: "previous", Status: common.ChannelStatusEnabled, Key: "synthetic", BaseURL: &url}
		require.NotNil(t, middleware.SetupContextForSelectedChannel(c, ch, "test"))
		apiType, ok := common.ChannelType2APIType(ch.Type)
		assert.False(t, ok)
		assert.Nil(t, GetAdaptor(apiType))
	}
}
