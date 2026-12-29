package chuanapi

import (
	agentmodule "github.com/QuantumNous/new-api/modules/chuanapi/agents"
	consolemodule "github.com/QuantumNous/new-api/modules/chuanapi/console"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/gin-gonic/gin"
)

func StartRuntimeWorkers(workers *lifecycle.Group) { agentmodule.StartRuntimeWorkers(workers) }

// ServeWebPage answers browser addresses with the page shell and the details
// search engines need.
func ServeWebPage(c *gin.Context, shell []byte) { consolemodule.ServeWebPage(c, shell) }
