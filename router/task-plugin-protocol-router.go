package router

import (
	"fmt"
	"slices"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func SetTaskPluginProtocolRouter(router *gin.Engine) {
	for _, protocol := range pluginruntime.HostProtocols() {
		for _, operation := range protocol.Operations {
			for _, method := range operation.Methods {
				handlers, err := taskPluginProtocolHandlers(protocol.Name, operation.Name)
				if err != nil {
					panic(err)
				}
				router.Handle(method, operation.Path, handlers...)
			}
		}
	}
}

// taskPluginProtocolHandlers returns the handler chain of one host protocol
// operation. The chain is the operation's admission handlers (route tag,
// authentication and the overload check, in the order that operation has
// always run them) followed by its relay handlers. A caller that authenticates
// differently passes its own admission handlers, which replace the
// token-authenticated ones; the relay handlers stay the same.
func taskPluginProtocolHandlers(protocol, operation string, admission ...gin.HandlerFunc) ([]gin.HandlerFunc, error) {
	var tokenAdmission, relayHandlers []gin.HandlerFunc
	switch protocol + "." + operation {
	case "openai_responses.create":
		tokenAdmission = []gin.HandlerFunc{middleware.RouteTag("relay"), middleware.SystemPerformanceCheck(), middleware.TokenAuth()}
		relayHandlers = []gin.HandlerFunc{
			middleware.ModelRequestRateLimit(), middleware.RouteTaskPluginEndpoint(), middleware.PrepareTaskPluginEndpoint(), middleware.Distribute(),
			func(c *gin.Context) {
				controller.RelayTaskPluginEndpoint(c, func(c *gin.Context) { controller.Relay(c, types.RelayFormatOpenAIResponses) })
			},
		}
	case "openai_image.generate", "openai_image.edit":
		tokenAdmission = []gin.HandlerFunc{middleware.RouteTag("relay"), middleware.SystemPerformanceCheck(), middleware.TokenAuth()}
		relayHandlers = []gin.HandlerFunc{
			middleware.ModelRequestRateLimit(), middleware.RouteTaskPluginEndpoint(), middleware.PrepareTaskPluginEndpoint(), middleware.Distribute(),
			func(c *gin.Context) {
				controller.RelayTaskPluginEndpoint(c, func(c *gin.Context) { controller.Relay(c, types.RelayFormatOpenAIImage) })
			},
		}
	case "openai_video.create":
		tokenAdmission = []gin.HandlerFunc{middleware.RouteTag("relay"), middleware.TokenAuth(), middleware.SystemPerformanceCheck()}
		relayHandlers = []gin.HandlerFunc{
			middleware.RouteTaskPluginEndpoint(), middleware.TaskPluginEndpointOnly(middleware.ModelRequestRateLimit()), middleware.PrepareTaskPluginEndpoint(), middleware.Distribute(),
			func(c *gin.Context) { controller.RelayTaskPluginEndpoint(c, controller.RelayTask) },
		}
	case "openai_responses.retrieve":
		tokenAdmission = []gin.HandlerFunc{middleware.RouteTag("relay"), middleware.TokenAuth()}
		relayHandlers = []gin.HandlerFunc{controller.RetrieveTaskPluginResponse}
	case "openai_video.retrieve":
		tokenAdmission = []gin.HandlerFunc{middleware.RouteTag("relay"), middleware.TokenAuth()}
		relayHandlers = []gin.HandlerFunc{defaultPluginDispatcher.handOffNativeTaskQuery, middleware.Distribute(), controller.RelayTaskFetch}
	case "openai_video.content":
		tokenAdmission = []gin.HandlerFunc{middleware.RouteTag("relay"), middleware.TokenAuth()}
		relayHandlers = []gin.HandlerFunc{controller.VideoProxy}
	default:
		return nil, fmt.Errorf("host protocol registry operation %s.%s has no handler", protocol, operation)
	}
	if len(admission) == 0 {
		admission = tokenAdmission
	}
	return slices.Concat(admission, relayHandlers), nil
}
