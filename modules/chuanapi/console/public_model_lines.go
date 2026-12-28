package console

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// Keep the public extension contract while the core and console share one projection.
type PublishedLine = model.PublishedLine

func PublishedLines(ctx context.Context) ([]PublishedLine, error) {
	return model.PublishedLines(ctx)
}

func GetPublicModelLines(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	catalog, err := model.ReadPublishedModelCatalog(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Public model lines are temporarily unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "public_lines": catalog.Lines, "models": catalog.Models})
}

// resolvePublicModelLine is only mounted under the authenticated self scope.
// Its output can prefill, but cannot authorize or create a token.
func resolvePublicModelLine(c *gin.Context, userGroups func(string) map[string]string) {
	c.Header("Cache-Control", "private, no-store")
	ctx := c.Request.Context()
	id, modelName := c.Query("id"), c.Query("model")
	lineNotFound := func() {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Public model line not available"})
	}
	if !strings.HasPrefix(id, "line-") || len(id) != 37 || modelName == "" || len(modelName) > 255 {
		lineNotFound()
		return
	}
	guard, err := model.BeginGroupConfigRead(ctx)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Public model lines are temporarily unavailable"})
		return
	}
	defer guard.Close()
	configured, err := model.ReadPublicModelLineRecords(ctx)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Public model lines are temporarily unavailable"})
		return
	}
	catalog, err := model.BuildPublishedModelCatalog(ctx, guard.Version, configured)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Public model lines are temporarily unavailable"})
		return
	}
	user, err := model.GetUserCache(c.GetInt("id"))
	if err != nil {
		lineNotFound()
		return
	}
	index := slices.IndexFunc(catalog.Lines, func(line PublishedLine) bool { return line.ID == id })
	if index < 0 {
		lineNotFound()
		return
	}
	group := catalog.Lines[index].Group
	_, permitted := userGroups(user.Group)[group]
	allowed := permitted && slices.ContainsFunc(catalog.Models, func(m model.PublicLineModelSupport) bool {
		return m.ModelName == modelName && slices.Contains(m.LineIDs, id)
	})
	if !allowed || guard.Finish() != nil {
		lineNotFound()
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"group": group, "model": modelName}})
}
