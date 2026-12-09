package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"time"
)

func (h *RequestContentHandler) TurnList(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	f := service.RequestContentListFilter{Page: 1, PageSize: 20, Snapshot: c.Query("snapshot"), Model: c.Query("model"), State: c.Query("state"), Retention: c.Query("retention"), Search: c.Query("search")}
	for key, p := range map[string]*int{"page": &f.Page, "page_size": &f.PageSize} {
		if raw := c.Query(key); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil {
				response.BadRequest(c, "分页参数无效")
				return
			}
			*p = n
		}
	}
	if raw := c.Query("user_id"); raw != "" {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || id < 1 {
			response.BadRequest(c, "用户编号无效")
			return
		}
		f.UserID = &id
	}
	for key, p := range map[string]**time.Time{"started_after": &f.StartedAfter, "started_before": &f.StartedBefore} {
		if raw := c.Query(key); raw != "" {
			v, e := time.Parse(time.RFC3339Nano, raw)
			if e != nil {
				response.BadRequest(c, "时间必须包含时区")
				return
			}
			*p = &v
		}
	}
	out, err := h.service.ListTurns(c.Request.Context(), f)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnDetail(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	out, err := h.service.TurnDetail(c.Request.Context(), id)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnContents(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	var recordID int64
	var expectedVersion *int64
	if raw := c.Query("record_id"); raw != "" {
		v, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || v < 1 {
			response.BadRequest(c, "来源编号无效")
			return
		}
		recordID = v
	}
	if raw := c.Query("content_version"); raw != "" {
		v, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || v < 0 {
			response.BadRequest(c, "内容版本无效")
			return
		}
		turn, e := h.service.GetTurn(c.Request.Context(), id)
		if e != nil {
			respondRequestContentError(c, e)
			return
		}
		if turn.AggregateVersion != v {
			respondRequestContentError(c, service.ErrRequestTurnContentChanged)
			return
		}
		expectedVersion = &v
	}
	out, err := h.service.TurnContents(c.Request.Context(), id, c.Query("direction"), recordID, c.Query("cursor"))
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	if expectedVersion != nil {
		turn, e := h.service.GetTurn(c.Request.Context(), id)
		if e != nil {
			respondRequestContentError(c, e)
			return
		}
		if turn.AggregateVersion != *expectedVersion {
			respondRequestContentError(c, service.ErrRequestTurnContentChanged)
			return
		}
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnOutputCandidates(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	out, err := h.service.TurnOutputCandidates(c.Request.Context(), id, c.Query("cursor"))
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnCalls(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	page, size := 1, 20
	for key, p := range map[string]*int{"page": &page, "page_size": &size} {
		if raw := c.Query(key); raw != "" {
			v, e := strconv.Atoi(raw)
			if e != nil {
				response.BadRequest(c, "分页参数无效")
				return
			}
			*p = v
		}
	}
	out, err := h.service.TurnCalls(c.Request.Context(), id, page, size)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnFilters(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	out, err := h.service.TurnFilters(c.Request.Context())
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnRetention(c *gin.Context) {
	admin, ok := requestContentAdmin(c)
	if !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var in service.RequestContentRetentionUpdate
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "保留期限格式无效")
		return
	}
	out, err := h.service.UpdateTurnRetention(c.Request.Context(), id, admin, in)
	if err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, out)
}
func (h *RequestContentHandler) TurnDelete(c *gin.Context) {
	if _, ok := requestContentAdmin(c); !ok {
		return
	}
	id, ok := requestContentID(c)
	if !ok {
		return
	}
	if err := h.service.DeleteTurn(c.Request.Context(), id); err != nil {
		respondRequestContentError(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
