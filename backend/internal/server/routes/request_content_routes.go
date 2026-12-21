package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func registerRequestContentRoutes(admin *gin.RouterGroup, h *handler.Handlers, settings *service.SettingService) {
	if h.Admin.RequestContent == nil {
		return
	}
	svc := h.Admin.RequestContent
	content := admin.Group("", middleware.RequireAdminMenu(settings, service.AdminMenuRequestRecords))
	records := content.Group("/request-records")
	records.GET("", svc.List)
	records.GET("/config", svc.GetConfig)
	records.GET("/stats", svc.Stats)
	records.PUT("/config", svc.SetConfig)
	records.GET("/filters", svc.Filters)
	records.GET("/:id", svc.Detail)
	records.GET("/:id/contents", svc.Contents)
	records.PATCH("/:id/retention", svc.Retention)
	records.DELETE("/:id", svc.Delete)
	turns := content.Group("/request-turns")
	turns.GET("", svc.TurnList)
	turns.GET("/filters", svc.TurnFilters)
	turns.GET("/:id", svc.TurnDetail)
	turns.GET("/:id/contents", svc.TurnContents)
	turns.GET("/:id/output-candidates", svc.TurnOutputCandidates)
	turns.GET("/:id/calls", svc.TurnCalls)
	turns.PATCH("/:id/retention", svc.TurnRetention)
	turns.DELETE("/:id", svc.TurnDelete)
}
