package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type contentCompletionTestWriter struct {
	gin.ResponseWriter
	fail bool
}

func (w *contentCompletionTestWriter) Write(p []byte) (int, error) {
	if w.fail {
		return 0, errors.New("synthetic client write failure")
	}
	return w.ResponseWriter.Write(p)
}

// TestRequestContentCompletedSurvivesContextCancellation 验证已送达终态不被随后取消的连接覆盖，真实写失败仍标中断。
func TestRequestContentCompletedSurvivesContextCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, want        string
		terminal, failEnd bool
	}{
		{"completed_then_cancel", "completed", true, false},
		{"partial_then_cancel", "interrupted", false, false},
		{"write_failure_after_terminal", "interrupted", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &contentCaptureTestRepository{enabled: true}
			svc := service.NewRequestContentService(repo)
			defer svc.Stop()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var writer *contentCompletionTestWriter
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), contentTestKey())
				writer = &contentCompletionTestWriter{ResponseWriter: c.Writer}
				c.Writer = writer
			}, RequestContentMiddleware(svc))
			router.POST("/v1/responses", func(c *gin.Context) {
				c.Header("Content-Type", "text/event-stream")
				_, _ = c.Writer.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"answer\"}\n\n"))
				if tc.terminal {
					_, _ = c.Writer.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"))
				}
				if tc.failEnd {
					writer.fail = true
					_, _ = c.Writer.Write([]byte(": trailing keepalive\n\n"))
				}
				cancel()
			})
			request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":"question"}`)).WithContext(ctx)
			router.ServeHTTP(httptest.NewRecorder(), request)
			svc.Stop()
			if len(repo.finishes) != 1 || repo.finishes[0].RequestState != tc.want {
				t.Fatalf("request completion state = %+v; want %s", repo.finishes, tc.want)
			}
		})
	}
}

// TestRequestContentHTTPPersistsMeaningfulInputAndOutputStates 验证提取状态穿过开始和完成采集，空工具轮次不伪造正文。
func TestRequestContentHTTPPersistsMeaningfulInputAndOutputStates(t *testing.T) {
	for _, tc := range []struct {
		name, body, inputState, inputText string
	}{
		{"supported_content", `{"input":[{"role":"user","content":{"text":"current"}},{"role":"developer","content":"secret"}]}`, "captured", "current"},
		{"tool_continuation", `{"input":[{"role":"user","content":"history-secret"},{"type":"function_call_output","output":"tool-secret"}]}`, "tool_continuation", ""},
		{"unsupported_content", `{"input":[{"role":"user","content":{"type":"opaque","value":"secret"}}]}`, "unsupported", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &contentCaptureTestRepository{enabled: true}
			svc := service.NewRequestContentService(repo)
			defer svc.Stop()
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyAPIKey), contentTestKey()) }, RequestContentMiddleware(svc))
			router.POST("/v1/responses", func(c *gin.Context) {
				c.Data(http.StatusOK, "application/json", []byte(`{"status":"completed","output":[{"type":"function_call","arguments":"tool-secret"}]}`))
			})
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tc.body)))
			svc.Stop()
			if len(repo.begins) != 1 || len(repo.finishes) != 1 {
				t.Fatalf("begin/finish records=%d/%d", len(repo.begins), len(repo.finishes))
			}
			if repo.begins[0].Metadata["input_state"] != tc.inputState || repo.finishes[0].Metadata["input_state"] != tc.inputState || repo.finishes[0].Metadata["output_state"] != "tool_only" {
				t.Fatalf("unexpected metadata begin=%v finish=%v", repo.begins[0].Metadata, repo.finishes[0].Metadata)
			}
			if contentTestText(repo.inputs[0]) != tc.inputText || len(repo.outputs[0]) != 0 {
				t.Fatal("input was lost or tool payload was stored")
			}
			wantCapture := "complete"
			if tc.inputState == "unsupported" {
				wantCapture = "partial"
				if repo.finishes[0].CaptureIssueCode == nil || *repo.finishes[0].CaptureIssueCode != "unsupported_input" {
					t.Fatal("unsupported input did not retain capture issue")
				}
			}
			if repo.finishes[0].CaptureState != wantCapture {
				t.Fatalf("capture state=%s, want %s", repo.finishes[0].CaptureState, wantCapture)
			}
		})
	}
}
