package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnErrorContract 验证整轮管理、并发修改和正文来源变化不会共用含糊错误码。
func TestRequestTurnErrorContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		err    error
		reason string
	}{{&service.RequestTurnManagedError{TurnID: 42}, "TURN_MANAGED"}, {service.ErrRequestContentConflict, "VERSION_CONFLICT"}, {service.ErrRequestTurnContentChanged, "CONTENT_SOURCE_CHANGED"}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		respondRequestContentError(c, tc.err)
		require.Equal(t, 409, w.Code)
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, tc.reason, body["reason"])
		if tc.reason == "TURN_MANAGED" {
			require.Equal(t, "42", body["metadata"].(map[string]any)["turn_id"])
		}
	}
}

type turnVersionRaceRepo struct {
	service.RequestContentRepository
	service.RequestTurnRepository
	reads int
}

func (r *turnVersionRaceRepo) GetConfig(context.Context) (service.RequestContentConfig, error) {
	return service.DefaultRequestContentConfig(), nil
}
func (r *turnVersionRaceRepo) AggregateTurns(context.Context, int) (int, error) { return 0, nil }
func (r *turnVersionRaceRepo) GetTurn(context.Context, int64) (*service.RequestTurn, error) {
	r.reads++
	return &service.RequestTurn{ID: 7, AggregateVersion: int64(r.reads)}, nil
}
func (r *turnVersionRaceRepo) TurnContents(context.Context, int64, string, int64, string) (*service.RequestTurnSourceContent, error) {
	return &service.RequestTurnSourceContent{RecordID: 9, Phase: "final_answer", Page: &service.RequestContentPage{Items: []service.RequestContentPart{}}}, nil
}

// TestRequestTurnContentsRejectsVersionChangeDuringRead 防止预校验后切换来源却把新正文追加到旧页面。
func TestRequestTurnContentsRejectsVersionChangeDuringRead(t *testing.T) {
	repo := &turnVersionRaceRepo{}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	h := NewRequestContentHandler(svc)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/7/contents?direction=output&record_id=9&content_version=1", nil)
	c.Params = gin.Params{{Key: "id", Value: "7"}}
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	c.Set(string(middleware.ContextKeyUserRole), "admin")
	h.TurnContents(c)
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "CONTENT_SOURCE_CHANGED")
	require.Equal(t, 2, repo.reads)
}
