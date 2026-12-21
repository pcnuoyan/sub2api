package middleware

import (
	"net/http"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// RequireAdminMenu 在管理员认证后校验个人授权。管理密钥关联的管理员 ID 不代表本人登录。
func RequireAdminMenu(settings *service.SettingService, code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		subject, ok := GetAuthSubjectFromContext(c)
		role, _ := GetUserRoleFromContext(c)
		if !ok || role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT ||
			!slices.Contains(settings.AdminMenuPermissions(c.Request.Context(), subject.UserID), code) {
			response.ErrorWithDetails(c, http.StatusForbidden, "无权访问此管理菜单", "ADMIN_MENU_FORBIDDEN", map[string]string{"menu_code": code})
			c.Abort()
			return
		}
		c.Next()
	}
}
