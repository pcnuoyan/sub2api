package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type modelTestHandlerRepo struct {
	mu         sync.Mutex
	owners     []int64
	presets    []service.AccountModelTestPreset
	presetsErr error
}

func (r *modelTestHandlerRepo) RecoverInterrupted(context.Context) error { return nil }
func (r *modelTestHandlerRepo) CheckOwner(context.Context) error         { return nil }
func (r *modelTestHandlerRepo) Close() error                             { return nil }
func (r *modelTestHandlerRepo) ListPresets(context.Context) ([]service.AccountModelTestPreset, error) {
	return r.presets, r.presetsErr
}
func (r *modelTestHandlerRepo) PutPending(_ context.Context, id int64, _ service.AccountModelTestJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.owners = append(r.owners, id)
	return nil
}
func (r *modelTestHandlerRepo) SaveResults(_ context.Context, id int64, _ []service.AccountModelTestJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.owners = append(r.owners, id)
	return nil
}
func (r *modelTestHandlerRepo) ListResults(_ context.Context, id int64) (*service.AccountModelTestResults, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.owners = append(r.owners, id)
	return &service.AccountModelTestResults{Results: []service.AccountModelTestJob{}}, nil
}
func (r *modelTestHandlerRepo) Clear(context.Context, int64, time.Time) error { return nil }

type modelTestHandlerAccounts struct{}

func (modelTestHandlerAccounts) GetByID(context.Context, int64) (*service.Account, error) {
	return &service.Account{ID: 1, Name: "测试账户", Platform: service.PlatformOpenAI}, nil
}

type modelTestHandlerExecutor struct{}

func (modelTestHandlerExecutor) RunModelTestBackground(context.Context, int64, string, string, string) (*service.ScheduledTestResult, error) {
	return &service.ScheduledTestResult{Status: "success", ResponseText: "测试回答"}, nil
}

func TestAccountModelTestHandlerRejectsMissingRoleAndRestrictedKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name, role string
		userID     int64
		restricted bool
	}{{name: "missing"}, {name: "user", role: "user", userID: 1}, {name: "restricted", role: "admin", userID: 1, restricted: true}} {
		t.Run(test.name, func(t *testing.T) {
			h := NewAccountModelTestHandler(nil)
			for _, handle := range []gin.HandlerFunc{h.Presets, h.Create, h.Jobs, h.Cancel, h.Results, h.Import, h.Clear} {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"admin_id":1}`))
				if test.userID > 0 {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: test.userID})
					c.Set(string(middleware.ContextKeyUserRole), test.role)
				}
				if test.restricted {
					c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{CreatorID: 1}))
				}
				handle(c)
				require.Equal(t, http.StatusForbidden, w.Code)
			}
		})
	}
}

// TestAccountModelTestHandlerPresets 验证配置读取不创建任务，空表正常返回且数据库错误不会暴露。
func TestAccountModelTestHandlerPresets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	preset := service.AccountModelTestPreset{PresetKey: "candy", Name: "糖果题", PromptKey: "candy", ModelID: "text-model", ModelOptions: []string{"text-model"}, ReasoningOptions: []string{"", "high"}, Prompt: "新题目", ExpectedAnswer: "12", Enabled: true, IsDefault: true}
	for _, test := range []struct {
		name    string
		presets []service.AccountModelTestPreset
		err     error
		status  int
		count   int
	}{
		{name: "configured", presets: []service.AccountModelTestPreset{preset}, status: http.StatusOK, count: 1},
		{name: "empty", status: http.StatusOK},
		{name: "database error", err: errors.New("private SQL configuration details"), status: http.StatusServiceUnavailable},
		{name: "invalid configuration", presets: []service.AccountModelTestPreset{{PresetKey: "invalid"}}, status: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &modelTestHandlerRepo{presets: test.presets, presetsErr: test.err}
			svc := service.NewAccountModelTestService(repo, nil, nil)
			h := NewAccountModelTestHandler(svc)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/account-model-test-presets", nil)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 17})
			c.Set(string(middleware.ContextKeyUserRole), "admin")
			h.Presets(c)
			require.Equal(t, test.status, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			require.NotContains(t, w.Body.String(), "private SQL")
			require.Empty(t, repo.owners, "只读配置不能写入或读取管理员任务")
			if test.status == http.StatusOK {
				var body struct {
					Data struct {
						Presets []service.AccountModelTestPreset `json:"presets"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				require.NotNil(t, body.Data.Presets)
				require.Len(t, body.Data.Presets, test.count)
				if test.count > 0 {
					require.Equal(t, "新题目", body.Data.Presets[0].Prompt)
					require.Equal(t, "12", body.Data.Presets[0].ExpectedAnswer)
				}
			}
		})
	}
}

func TestAccountModelTestHandlerUsesAuthenticatedAdministrator(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &modelTestHandlerRepo{}
	svc := service.NewAccountModelTestService(repo, modelTestHandlerAccounts{}, modelTestHandlerExecutor{})
	defer svc.Stop()
	h := NewAccountModelTestHandler(svc)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"admin_id":999,"account_id":1,"model_id":"text-model","prompt":"题目","prompt_key":"custom","reasoning_effort":""}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 17})
	c.Set(string(middleware.ContextKeyUserRole), "admin")
	h.Create(c)
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Code int                         `json:"code"`
		Data service.AccountModelTestJob `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Zero(t, body.Code)
	require.NotEmpty(t, body.Data.ID)
	require.Equal(t, int64(1), body.Data.AccountID)
	svc.Stop()
	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.NotEmpty(t, repo.owners)
	for _, id := range repo.owners {
		require.Equal(t, int64(17), id)
	}
}

func TestAccountModelTestHandlerRejectsOversizedRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAccountModelTestHandler(nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"prompt":"`+strings.Repeat("x", 129<<10)+`"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	c.Set(string(middleware.ContextKeyUserRole), "admin")
	h.Create(c)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

// TestAccountModelTestHandlerAcceptsEscapedSnapshot 验证合法题面和参考答案不会因 JSON 转义膨胀被传输上限误拒绝。
func TestAccountModelTestHandlerAcceptsEscapedSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &modelTestHandlerRepo{}
	svc := service.NewAccountModelTestService(repo, modelTestHandlerAccounts{}, modelTestHandlerExecutor{})
	defer svc.Stop()
	h := NewAccountModelTestHandler(svc)
	requestBody := `{"account_id":1,"model_id":"text-model","prompt_key":"candy","preset_key":"candy","reasoning_effort":"","prompt":"` + strings.Repeat(`\u0061`, service.AccountModelTestMaxPrompt) + `","expected_answer":"` + strings.Repeat(`\u0039`, service.AccountModelTestMaxExpectedAnswer) + `"}`
	require.Greater(t, len(requestBody), 32<<10)
	require.Less(t, len(requestBody), 128<<10)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(requestBody))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	c.Set(string(middleware.ContextKeyUserRole), "admin")
	h.Create(c)
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Data service.AccountModelTestJob `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data.Prompt, service.AccountModelTestMaxPrompt)
	require.Len(t, body.Data.ExpectedAnswer, service.AccountModelTestMaxExpectedAnswer)
	require.Equal(t, "candy", body.Data.PresetKey)
}
