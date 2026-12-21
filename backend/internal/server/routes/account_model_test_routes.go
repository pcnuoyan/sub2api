package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func registerAccountModelTestRoutes(admin *gin.RouterGroup, h *handler.Handlers, settings *service.SettingService) {
	if h.Admin.AccountModelTest == nil {
		return
	}
	test := h.Admin.AccountModelTest
	group := admin.Group("", middleware.RequireAdminMenu(settings, service.AdminMenuAccountModelTest))
	group.GET("/account-model-test-presets", test.Presets)
	group.GET("/account-model-test-jobs", test.Jobs)
	group.POST("/account-model-test-jobs", test.Create)
	group.DELETE("/account-model-test-jobs/:id", test.Cancel)
	group.GET("/account-model-test-results", test.Results)
	group.POST("/account-model-test-results", test.Import)
	group.DELETE("/account-model-test-results", test.Clear)
}
