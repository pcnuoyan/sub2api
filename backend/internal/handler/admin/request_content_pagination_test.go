package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestRequestContentHandlerRejectsInvalidNumberedPagination 验证非法页码、冲突模式在调用服务前拒绝。
func TestRequestContentHandlerRejectsInvalidNumberedPagination(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, query := range []string{"page=", "page=0", "page=-1", "page=1.5", "page=1000001", "page=999999999999999999999", "page=2&page=3", "page=1&cursor=abc", "snapshot=abc"} {
		t.Run(query, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/?"+query, nil)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
			c.Set(string(middleware.ContextKeyUserRole), "admin")
			NewRequestContentHandler(nil).List(c)
			require.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}
