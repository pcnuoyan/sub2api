package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestcontent"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type contentCaptureTestRepository struct {
	service.RequestContentRepository
	enabled  bool
	fail     bool
	begins   []service.RequestRecord
	finishes []service.RequestRecord
	inputs   [][]service.RequestContentPart
	outputs  [][]service.RequestContentPart
}

func (r *contentCaptureTestRepository) GetConfig(context.Context) (service.RequestContentConfig, error) {
	c := service.DefaultRequestContentConfig()
	c.Enabled = r.enabled
	return c, nil
}
func (r *contentCaptureTestRepository) Begin(_ context.Context, record *service.RequestRecord, parts []service.RequestContentPart) (int64, error) {
	if r.fail {
		return 0, errors.New("storage offline")
	}
	r.begins = append(r.begins, *record)
	r.inputs = append(r.inputs, parts)
	return int64(len(r.begins)), nil
}
func (r *contentCaptureTestRepository) Finish(_ context.Context, _ int64, record *service.RequestRecord, parts []service.RequestContentPart) error {
	r.finishes = append(r.finishes, *record)
	r.outputs = append(r.outputs, parts)
	return nil
}

func contentTestKey() *service.APIKey {
	return &service.APIKey{ID: 2, UserID: 1, Name: "key-name", User: &service.User{Username: "tester"}}
}
func contentTestContext(svc *service.RequestContentService) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	c.Set(requestContentServiceKey, svc)
	return c
}
func contentTestText(parts []service.RequestContentPart) string {
	var b strings.Builder
	for _, p := range parts {
		if p.TextContent != nil {
			b.WriteString(*p.TextContent)
		}
	}
	return b.String()
}

func TestRequestContentHTTPPreservesTrafficAndFiltersSecrets(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "sse"}[stream], func(t *testing.T) {
			repo := &contentCaptureTestRepository{enabled: true}
			svc := service.NewRequestContentService(repo)
			defer svc.Stop()
			r := gin.New()
			r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyAPIKey), contentTestKey()) }, RequestContentMiddleware(svc))
			body := `{"model":"client-model","input":[{"role":"user","content":"old-secret"},{"role":"assistant","content":"old"},{"role":"user","content":"new-input"}]}`
			response := `{"id":"r1","status":"completed","output":[{"type":"reasoning","summary":[{"text":"thinking-secret"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"final-answer"}]}]}`
			if stream {
				response = "data: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"thinking-secret\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"final-answer\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"output\":[]}}\n\n"
			}
			r.POST("/v1/responses", func(c *gin.Context) {
				raw, _ := io.ReadAll(c.Request.Body)
				if string(raw) != body {
					t.Error("request body changed")
				}
				if stream {
					c.Header("Content-Type", "text/event-stream")
				} else {
					c.Header("Content-Type", "application/json")
				}
				c.Set(opsAccountIDKey, int64(4))
				service.SetOpsUpstreamModel(c, "upstream-model")
				_, _ = c.Writer.WriteString(response)
				c.Writer.Flush()
			})
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			svc.Stop()
			if w.Code != 200 || w.Body.String() != response {
				t.Fatal("response changed")
			}
			if len(repo.begins) != 1 || len(repo.finishes) != 1 {
				t.Fatalf("records %d/%d", len(repo.begins), len(repo.finishes))
			}
			if contentTestText(repo.inputs[0]) != "new-input" || contentTestText(repo.outputs[0]) != "final-answer" {
				t.Fatal("history/thought leaked or final response lost")
			}
			got := repo.finishes[0]
			if got.RequestState != "completed" || got.CaptureState != "complete" || got.UpstreamModel == nil || *got.UpstreamModel != "upstream-model" {
				t.Fatalf("bad metadata %+v", got)
			}
			if stream && got.FirstTokenMS == nil {
				t.Fatal("missing visible first token time")
			}
		})
	}
}

func TestRequestContentFailOpenAndExcludedRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, path    string
		enabled, fail bool
	}{{"disabled", "/v1/responses", false, false}, {"storage-failure", "/v1/responses", true, true}, {"excluded", "/v1/embeddings", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &contentCaptureTestRepository{enabled: tc.enabled, fail: tc.fail}
			svc := service.NewRequestContentService(repo)
			defer svc.Stop()
			r := gin.New()
			r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyAPIKey), contentTestKey()) }, RequestContentMiddleware(svc))
			r.POST(tc.path, func(c *gin.Context) { c.Data(200, "application/json", []byte(`{"output":[]}`)) })
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"input":"question"}`)))
			svc.Stop()
			if w.Code != 200 || w.Body.String() != `{"output":[]}` {
				t.Fatal("capture affected forwarding")
			}
			if len(repo.begins) > 0 {
				t.Fatal("unexpected stored input")
			}
			if tc.fail && svc.Stats()["write_failed"] != 1 {
				t.Fatal("storage failure not observable")
			}
		})
	}
}

func TestRequestContentWSWaitsForClientAndDeduplicatesRetry(t *testing.T) {
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	c := contentTestContext(svc)
	w := newRequestContentWSCapture(c, contentTestKey(), []byte(`{"input":"first","model":"m"}`), time.Now())
	defer w.close()
	w.setAccount(&service.Account{ID: 4, Name: "first-account"})
	w.afterTurn(nil, errors.New("retryable upstream error"))
	if w.current == nil {
		t.Fatal("retry finalized logical request")
	}
	w.setAccount(&service.Account{ID: 5, Name: "retry-account"})
	// passthrough 先有统计终态，随后才确认客户端写入。
	w.afterTurn(&service.OpenAIForwardResult{Model: "m", UpstreamModel: "actual"}, nil)
	if w.current == nil {
		t.Fatal("upstream completion treated as delivered")
	}
	w.observe([]byte(`{"type":"response.output_text.delta","delta":"answer-one"}`))
	w.observe([]byte(`{"type":"response.completed","response":{"id":"r1","output":[]}}`))
	if w.current != nil {
		t.Fatal("delivered terminal did not finish")
	}
	w.begin(c, contentTestKey(), []byte(`{"input":"second","model":"m"}`), "m")
	// native 路径先写客户端，再有统计回调。
	w.observe([]byte(`{"type":"response.output_text.delta","delta":"answer-two"}`))
	w.observe([]byte(`{"type":"response.done","response":{"id":"r2","output":[]}}`))
	if w.current == nil {
		t.Fatal("finalized before metadata callback")
	}
	w.afterTurn(&service.OpenAIForwardResult{Model: "m"}, nil)
	w.close()
	svc.Stop()
	if len(repo.begins) != 2 || len(repo.finishes) != 2 {
		t.Fatalf("retry duplicated records %d/%d", len(repo.begins), len(repo.finishes))
	}
	if contentTestText(repo.inputs[0]) != "first" || contentTestText(repo.inputs[1]) != "second" || contentTestText(repo.outputs[0]) != "answer-one" || contentTestText(repo.outputs[1]) != "answer-two" {
		t.Fatal("turn content crossed")
	}
	if *repo.finishes[0].AccountID != 5 || *repo.finishes[0].AccountName != "retry-account" || repo.finishes[0].RequestState != "completed" {
		t.Fatal("incorrect retry metadata")
	}
}

func TestRequestContentWSUndeliveredTerminalIsPartial(t *testing.T) {
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	c := contentTestContext(svc)
	w := newRequestContentWSCapture(c, contentTestKey(), []byte(`{"input":"q"}`), time.Now())
	w.observe([]byte(`{"type":"response.output_text.delta","delta":"prefix"}`))
	w.afterTurn(&service.OpenAIForwardResult{Model: "m"}, nil)
	w.close()
	svc.Stop()
	if len(repo.finishes) != 1 || repo.finishes[0].RequestState != "interrupted" || repo.finishes[0].CaptureState != "partial" {
		t.Fatal("undelivered terminal reported complete")
	}
}

type contentShortWriter struct{ gin.ResponseWriter }

func (w contentShortWriter) Write(p []byte) (int, error) { return w.ResponseWriter.Write(p[:len(p)/2]) }

func TestRequestContentWriterObservesOnlyWrittenBytes(t *testing.T) {
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	c := contentTestContext(svc)
	s := beginContentCapture(svc, c, contentTestKey(), "responses", []byte(`{"input":"q"}`), "http", time.Now())
	w := &requestContentWriter{ResponseWriter: contentShortWriter{c.Writer}, session: s}
	payload := []byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"not-delivered"}]}]}`)
	n, _ := w.Write(payload)
	if n != len(payload)/2 {
		t.Fatal("unexpected short write")
	}
	s.observer.Finish(false)
	s.finishLocked(false, true)
	svc.Stop()
	if contentTestText(repo.outputs[0]) != "" || repo.finishes[0].CaptureState != "partial" {
		t.Fatal("unwritten bytes retained")
	}
}

// TestRequestContentGatewayErrorEvent 验证采集开启时仍由 Ops 去重，采集只接收实际写出的终态。
func TestRequestContentGatewayErrorEvent(t *testing.T) {
	const ping = "event: ping\ndata: {\"type\":\"ping\"}\n\n"
	const named = "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"busy\"}}\n\n"
	const fallback = "event: error\n" + `data: {"type":"error","error":{"type":"upstream_error","message":"Upstream request failed"}}` + "\n\n"
	for _, tc := range []struct {
		name, prefix        string
		failWrite, appended bool
	}{
		{"已发错误不再补写", named, false, false},
		{"心跳后补写错误", ping, false, true},
		{"客户端写入失败", ping, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, EndpointMessages, nil)
			c.Header("Content-Type", "text/event-stream")
			client := &contentCompletionTestWriter{ResponseWriter: c.Writer}
			ops := acquireOpsCaptureWriter(client)
			defer releaseOpsCaptureWriter(ops)
			observer := requestcontent.NewObserver("messages", 1024)
			content := &requestContentWriter{ResponseWriter: ops, session: &contentCaptureSession{observer: observer}}
			c.Writer = content
			_, err := c.Writer.WriteString(tc.prefix)
			require.NoError(t, err)
			client.fail = tc.failWrite

			require.Equal(t, tc.appended, (&GatewayHandler{}).ensureForwardErrorResponse(c, false))
			want := tc.prefix
			if tc.appended {
				want += fallback
			}
			require.Equal(t, want, rec.Body.String())
			require.Equal(t, 1, strings.Count(string(ops.capturedBytes()), "Upstream request failed"))
			require.Equal(t, tc.failWrite, content.writeFailed)
			require.Equal(t, !tc.failWrite, observer.Failed)
			require.Equal(t, !tc.failWrite, observer.Terminal)
		})
	}
}
