package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type menuRouteSettings struct {
	service.SettingRepository
	value string
}

func (s *menuRouteSettings) GetValue(_ context.Context, key string) (string, error) {
	if key != "admin_menu_permissions" || s.value == "" {
		return "", service.ErrSettingNotFound
	}
	return s.value, nil
}

type menuRoutePresets struct {
	service.AccountModelTestRepository
}

func (menuRoutePresets) ListPresets(context.Context) ([]service.AccountModelTestPreset, error) {
	return nil, nil
}

func TestAdminMenuPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &menuRouteSettings{value: `{"request_records":[10],"account_model_test":[20]}`}
	settings := service.NewSettingService(repo, nil)
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{
		RequestContent:   admin.NewRequestContentHandler(&service.RequestContentService{}),
		AccountModelTest: admin.NewAccountModelTestHandler(service.NewAccountModelTestService(menuRoutePresets{}, nil, nil)),
	}}
	router := gin.New()
	var userID int64
	role, method := "admin", "jwt"
	group := router.Group("/api/v1/admin", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID})
		c.Set(string(middleware.ContextKeyUserRole), role)
		c.Set("auth_method", method)
	})
	registerAccountModelTestRoutes(group, handlers, settings)
	registerRequestContentRoutes(group, handlers, settings)

	check := func(verb, path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(verb, path, nil))
		require.Equal(t, want, w.Code, "%s %s, user=%d role=%s method=%s", verb, path, userID, role, method)
		if want == http.StatusForbidden {
			require.Contains(t, w.Body.String(), `"reason":"ADMIN_MENU_FORBIDDEN"`)
			code := "request_records"
			if strings.Contains(path, "/account-model-test-") {
				code = "account_model_test"
			}
			require.Contains(t, w.Body.String(), `"menu_code":"`+code+`"`)
		}
	}

	// 每个实际注册的读写接口都必须拒绝只获另一菜单权限的管理员。
	routes := router.Routes()
	require.Len(t, routes, 17+7)
	for _, route := range routes {
		userID = 20
		if strings.Contains(route.Path, "/account-model-test-") {
			userID = 10
		}
		check(route.Method, strings.ReplaceAll(route.Path, ":id", "1"), http.StatusForbidden)
	}

	const stats = "/api/v1/admin/request-records/stats"
	const presets = "/api/v1/admin/account-model-test-presets"
	userID = 10
	check(http.MethodGet, stats, http.StatusOK)
	// 非法页码在通过整轮权限检查后由处理器拒绝，不触发实际数据读取。
	check(http.MethodGet, "/api/v1/admin/request-turns?page=invalid", http.StatusBadRequest)
	userID = 20
	check(http.MethodGet, presets, http.StatusOK)

	for _, actor := range []struct{ role, method string }{
		{"admin", "admin_api_key"}, {"admin", ""}, {"user", "jwt"},
	} {
		role, method = actor.role, actor.method
		userID = 10
		check(http.MethodGet, stats, http.StatusForbidden)
		userID = 20
		check(http.MethodGet, presets, http.StatusForbidden)
	}

	// 在同一服务实例上撤销授权、损坏或删除配置，均不能沿用旧权限。
	role, method = "admin", "jwt"
	for _, value := range []string{`{"request_records":[],"account_model_test":[]}`, `{"request_records":[10]`, ""} {
		repo.value = value
		userID = 10
		check(http.MethodGet, stats, http.StatusForbidden)
		userID = 20
		check(http.MethodGet, presets, http.StatusForbidden)
	}
}
