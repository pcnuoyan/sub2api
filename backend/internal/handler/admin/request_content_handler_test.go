package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestRequestContentHandlerStats 验证既有统计接口的权限、缓存策略和新增积压字段。
func TestRequestContentHandlerStats(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := service.NewRequestContentService(nil)
	defer svc.Stop()
	h := NewRequestContentHandler(svc)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/request-records/stats", nil)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	c.Set(string(middleware.ContextKeyUserRole), "admin")
	h.Stats(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	var result struct {
		Data map[string]uint64 `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	for _, key := range []string{"dropped", "write_failed", "aggregation_failed", "pending_roots", "pending_records",
		"pending_summaries", "oldest_pending_seconds", "backlog_sampled_at", "backlog_stale",
		"backlog_alert", "backlog_growing", "backlog_stalled"} {
		require.Contains(t, result.Data, key)
	}
	require.EqualValues(t, 1, result.Data["backlog_stale"])
	require.Zero(t, result.Data["backlog_alert"])
}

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
