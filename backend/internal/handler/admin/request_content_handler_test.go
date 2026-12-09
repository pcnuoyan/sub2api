package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRequestContentHandlerRejectsNonFullAdministrators(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		role       string
		restricted bool
	}{{"", false}, {"user", false}, {"admin", true}} {
		h := NewRequestContentHandler(nil)
		for _, handle := range []gin.HandlerFunc{h.List, h.Detail, h.Contents, h.Filters, h.GetConfig, h.SetConfig, h.Stats, h.Retention, h.Delete, h.TurnList, h.TurnDetail, h.TurnContents, h.TurnOutputCandidates, h.TurnCalls, h.TurnFilters, h.TurnRetention, h.TurnDelete} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			if test.role != "" {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
				c.Set(string(middleware.ContextKeyUserRole), test.role)
			}
			if test.restricted {
				c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{CreatorID: 1}))
			}
			handle(c)
			require.Equal(t, 403, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		}
	}
}
func TestRequestContentHandlerRejectsMissingConfigFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{`{}`, `{"version":1,"enabled":false}`, `{"version":null,"enabled":false,"retention_days":30}`, `{"version":1,"enabled":null,"retention_days":30}`, `{"version":1,"enabled":true,"retention_days":"30"}`, `{"version":1,"enabled":true,"retention_days":30,"max_text_bytes":null}`, `{"version":1,"enabled":true,"retention_days":30,"max_text_bytes":0}`} {
		h := NewRequestContentHandler(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
		c.Set(string(middleware.ContextKeyUserRole), "admin")
		h.SetConfig(c)
		require.Equal(t, 400, w.Code)
	}
}
