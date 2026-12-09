package ai

import (
	"github.com/gin-gonic/gin"
)

// RegisterRoutes mounts AI endpoints under the given router group.
func RegisterRoutes(rg *gin.RouterGroup, h *Handler) {
	if rg == nil || h == nil {
		return
	}
	g := rg.Group("/ai")
	{
		g.POST("/runs", h.CreateRun)
		g.GET("/runs/:org_id", h.ListRuns)
		g.GET("/runs/:org_id/:id", h.GetRun)
		g.GET("/recommendations/:org_id/:id", h.GetRecommendation)
		g.POST("/recommendations/:org_id/:id/review", h.ReviewRecommendation)
	}
}
