package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type RequestContentHandler struct {
	service *service.RequestContentService
}

func NewRequestContentHandler(svc *service.RequestContentService) *RequestContentHandler {
	return &RequestContentHandler{svc}
}
func (h *RequestContentHandler) Service() *service.RequestContentService {
	if h == nil {
		return nil
	}
	return h.service
}

// requestContentAdmin 逐接口核对完整管理员身份，受限密钥不能读取内容或配置。
func requestContentAdmin(c *gin.Context) (int64, bool) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	role, roleOK := middleware.GetUserRoleFromContext(c)
	if !ok || subject.UserID <= 0 || !roleOK || role != "admin" || adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Error(c, http.StatusForbidden, "需要完整管理员身份才能访问内容记录")
		return 0, false
	}
	return subject.UserID, true
}
func requestContentID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "记录编号无效")
		return 0, false
	}
	return id, true
}
func respondRequestContentError(c *gin.Context, err error) {
	var managed *service.RequestTurnManagedError
	switch {
	case errors.As(err, &managed):
		response.ErrorWithDetails(c, http.StatusConflict, err.Error(), "TURN_MANAGED", map[string]string{"turn_id": strconv.FormatInt(managed.TurnID, 10)})
	case errors.Is(err, service.ErrRequestTurnContentChanged):
		response.ErrorWithDetails(c, http.StatusConflict, err.Error(), "CONTENT_SOURCE_CHANGED", nil)
	case errors.Is(err, service.ErrRequestContentNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrRequestContentConflict):
		response.ErrorWithDetails(c, http.StatusConflict, err.Error(), "VERSION_CONFLICT", nil)
	case errors.Is(err, service.ErrRequestContentInvalid):
		response.BadRequest(c, err.Error())
	default:
		response.Error(c, http.StatusServiceUnavailable, "内容记录暂时不可用，请稍后重试")
	}
}
func (h *RequestContentHandler) List(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	f := service.RequestContentListFilter{Cursor: c.Query("cursor"), Snapshot: c.Query("snapshot"), Model: c.Query("model"), State: c.Query("state"), Retention: c.Query("retention"), Search: c.Query("search"), Association: c.Query("association"), History: c.Query("history")}
	var err error
	if values, present := c.Request.URL.Query()["page"]; present {
		if len(values) != 1 {
			response.BadRequest(c, "页码只能提供一次")
			return
		}
		f.Page, err = strconv.Atoi(values[0])
		if err != nil || f.Page < 1 || f.Page > 1000000 || f.Cursor != "" {
			response.BadRequest(c, "页码无效，且不能同时使用游标")
			return
		}
	}
	if f.Snapshot != "" && f.Page == 0 {
		response.BadRequest(c, "分页快照必须与页码一起使用")
		return
	}
	if raw := c.Query("page_size"); raw != "" {
		f.PageSize, err = strconv.Atoi(raw)
		if err != nil {
			response.BadRequest(c, "每页条数无效")
			return
		}
	}
	if raw := c.Query("user_id"); raw != "" {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || id <= 0 {
			response.BadRequest(c, "用户编号无效")
			return
		}
		f.UserID = &id
	}
	for key, target := range map[string]**time.Time{"started_after": &f.StartedAfter, "started_before": &f.StartedBefore} {
		if raw := c.Query(key); raw != "" {
			t, e := time.Parse(time.RFC3339Nano, raw)
			if e != nil {
				response.BadRequest(c, "时间必须包含时区")
				return
			}
			*target = &t
		}
	}
	result, err := h.service.List(c.Request.Context(), f)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, result)
}
func (h *RequestContentHandler) Detail(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	out, err := h.service.Detail(c.Request.Context(), id)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) Contents(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	out, err := h.service.Contents(c.Request.Context(), id, c.Query("direction"), c.Query("cursor"))
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) Filters(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	out, err := h.service.Filters(c.Request.Context())
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) GetConfig(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	out, err := h.service.GetConfig(c.Request.Context())
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}

// Stats 返回当前进程的采集与归组计数、最近的积压快照和告警状态，不包含正文或凭据。
func (h *RequestContentHandler) Stats(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	response.Success(c, h.service.Stats())
}
func (h *RequestContentHandler) SetConfig(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		response.BadRequest(c, "记录设置格式无效")
		return
	}
	for _, key := range []string{"version", "enabled", "retention_days"} {
		if _, ok := raw[key]; !ok {
			response.BadRequest(c, "记录设置缺少必需字段")
			return
		}
	}
	if string(raw["version"]) == "null" || string(raw["enabled"]) == "null" {
		response.BadRequest(c, "记录设置格式无效")
		return
	}
	if value, ok := raw["max_text_bytes"]; ok && (string(value) == "null" || string(value) == "0") {
		response.BadRequest(c, "单方向采集容量必须介于 16384 与 16777216 字节")
		return
	}
	bytes, _ := json.Marshal(raw)
	var in service.RequestContentConfig
	if err := json.Unmarshal(bytes, &in); err != nil {
		response.BadRequest(c, "记录设置格式无效")
		return
	}
	if err := h.service.SetConfig(c.Request.Context(), in); err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, h.service.SnapshotConfig())
}
func (h *RequestContentHandler) Retention(c *gin.Context) {
	adminID, ok := requestContentAdmin(c)
	if !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var in service.RequestContentRetentionUpdate
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "保留期限格式无效")
		return
	}
	out, err := h.service.UpdateRetention(c.Request.Context(), id, adminID, in)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) Delete(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	if err := h.service.Delete(c.Request.Context(), id); err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
