package router

import (
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHostProtocolRegistryDrivesProtocolRoutesOnce(t *testing.T) {
	engine := gin.New()
	SetTaskPluginProtocolRouter(engine)

	expected := []string{
		"POST /v1/responses",
		"GET /v1/responses/:response_id",
		"POST /v1/videos",
		"GET /v1/videos/:task_id",
		"GET /v1/videos/:task_id/content",
		"HEAD /v1/videos/:task_id/content",
		"POST /v1/images/generations",
		"POST /v1/images/edits",
	}
	actual := make([]string, 0, len(engine.Routes()))
	for _, route := range engine.Routes() {
		actual = append(actual, fmt.Sprintf("%s %s", route.Method, route.Path))
	}
	sort.Strings(expected)
	sort.Strings(actual)
	assert.Equal(t, expected, actual)
}

func TestBodyCarryingHostProtocolsUseAdmissionGuardsBeforeBodyWork(t *testing.T) {
	for _, testCase := range []struct{ protocol, operation string }{
		{protocol: "openai_responses", operation: "create"},
		{protocol: "openai_image", operation: "generate"},
		{protocol: "openai_image", operation: "edit"},
		{protocol: "openai_video", operation: "create"},
	} {
		protocol, operation := testCase.protocol, testCase.operation
		handlers, err := taskPluginProtocolHandlers(protocol, operation)
		require.NoError(t, err, "%s.%s", protocol, operation)
		names := make([]string, 0, len(handlers))
		for _, handler := range handlers {
			name := runtime.FuncForPC(reflect.ValueOf(handler).Pointer()).Name()
			names = append(names, name)
		}
		userIndex, arrearsIndex := -1, -1
		for index, name := range names {
			if strings.Contains(name, "middleware.UserInFlightLimit") {
				userIndex = index
			}
			if strings.Contains(name, "middleware.ArrearsFloodGuard") {
				arrearsIndex = index
			}
		}
		require.GreaterOrEqual(t, userIndex, 0, "%s.%s handlers: %v", protocol, operation, names)
		require.Equal(t, userIndex+1, arrearsIndex, "%s.%s handlers: %v", protocol, operation, names)
	}
}
