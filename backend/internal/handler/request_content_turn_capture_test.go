package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// TestRequestContentCapturesIdentityBeforeHandlerMutation 验证下游改写不污染记录的客户端身份和输入。
func TestRequestContentCapturesIdentityBeforeHandlerMutation(t *testing.T) {
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyAPIKey), contentTestKey()) }, RequestContentMiddleware(svc))
	router.POST("/v1/responses", func(c *gin.Context) {
		c.Request.Header.Set("thread-id", "rewritten-thread")
		c.Data(http.StatusOK, "application/json", []byte(`{"id":"client-response","status":"completed","output":[{"type":"message","phase":"commentary","content":[{"type":"output_text","text":"do-not-store-progress"}]},{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"answer"}]}]}`))
	})
	body := `{"client_metadata":{"thread_id":"original-thread","turn_id":"original-turn"},"previous_response_id":"previous-client-response","input":[{"id":"msg-new","role":"user","content":"question"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	req.Header.Set("thread-id", "original-thread")
	router.ServeHTTP(httptest.NewRecorder(), req)
	svc.Stop()
	if len(repo.begins) != 1 || len(repo.finishes) != 1 {
		t.Fatal("capture was lost")
	}
	begin, finish := repo.begins[0], repo.finishes[0]
	if begin.OriginalThreadID == nil || *begin.OriginalThreadID != "original-thread" || begin.OriginalTurnID == nil || *begin.OriginalTurnID != "original-turn" || begin.CallRole != "root" || begin.SchemaVersion != 2 {
		t.Fatalf("wrong original identity: %+v", begin)
	}
	if finish.ClientResponseID == nil || *finish.ClientResponseID != "client-response" || finish.UpstreamResponseID != nil || finish.CompletionEvidence != "final_phase" || finish.DeliveryState != "written" {
		t.Fatalf("wrong final evidence: %+v", finish)
	}
	if contentTestText(repo.outputs[0]) != "answer" || repo.outputs[0][0].OutputPhase == nil || *repo.outputs[0][0].OutputPhase != "final_answer" {
		t.Fatal("final phase was lost or commentary stored")
	}
	if len(begin.Links) != 1 || begin.Links[0].RefRole != "consumed" || len(finish.Links) != 2 || finish.Links[1].RefValue != "client-response" {
		t.Fatalf("response chain was not retained: begin=%+v finish=%+v", begin.Links, finish.Links)
	}
}

// TestRequestContentWSKeepsConnectionScopeWithoutStaleTurn 验证连接范围和逐帧原始轮次在重试、续轮间分别维护。
func TestRequestContentWSKeepsConnectionScopeWithoutStaleTurn(t *testing.T) {
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	c := contentTestContext(svc)
	c.Request.Header.Set("x-codex-turn-metadata", `{"thread_id":"thread-original","turn_id":"turn-original"}`)
	w := newRequestContentWSCapture(c, contentTestKey(), []byte(`{"input":"question"}`), time.Now())
	w.afterTurn(&service.OpenAIForwardResult{}, nil)
	w.observe([]byte(`{"type":"response.completed","response":{"id":"response-1","output":[{"type":"function_call","call_id":"call-1","arguments":"tool-secret"}]}}`))
	w.begin(c, contentTestKey(), []byte(`{"previous_response_id":"response-1","input":[{"type":"function_call_output","call_id":"call-1","output":"result-secret"}]}`), "model")
	w.afterTurn(&service.OpenAIForwardResult{}, nil)
	w.observe([]byte(`{"type":"response.completed","response":{"id":"response-2","output":[{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"answer"}]}]}}`))
	w.close()
	svc.Stop()
	if len(repo.finishes) != 2 {
		t.Fatalf("wrong captures: %d", len(repo.finishes))
	}
	a, b := repo.finishes[0], repo.finishes[1]
	if a.WSConnectionID == nil || b.WSConnectionID == nil || *a.WSConnectionID != *b.WSConnectionID || *a.WSTurnSequence != 1 || *b.WSTurnSequence != 2 {
		t.Fatal("WS connection identity not stable")
	}
	if a.OriginalTurnID == nil || b.OriginalTurnID != nil || b.CallRole != "continuation" || b.PreviousResponseID == nil || *b.PreviousResponseID != "response-1" {
		t.Fatalf("stale turn or lost continuation: %+v", b)
	}
	if a.CompletionEvidence != "none" || b.CompletionEvidence != "final_phase" || contentTestText(repo.inputs[1]) != "" || contentTestText(repo.outputs[0]) != "" {
		t.Fatal("tool continuation fabricated input/final output")
	}
	for _, record := range repo.finishes {
		for _, link := range record.Links {
			if link.ScopeKind == nil || *link.ScopeKind != "thread" || link.ScopeValue == nil || *link.ScopeValue != "thread-original" {
				t.Fatal("tool/response reference lost explicit thread scope")
			}
		}
	}
}

// TestRequestContentIdentityConflictRemainsExplicit 验证冲突身份不被裁剪或静默择一。
func TestRequestContentIdentityConflictRemainsExplicit(t *testing.T) {
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	c := contentTestContext(svc)
	c.Request.Header.Set("thread-id", "header-thread")
	session := beginContentCapture(svc, c, contentTestKey(), "responses", []byte(`{"client_metadata":{"thread_id":"body-thread","turn_id":"turn-1"},"input":"question"}`), "http", time.Now())
	if session == nil {
		t.Fatal("capture unavailable")
	}
	session.finishLocked(false, true)
	svc.Stop()
	if len(repo.begins) != 1 || repo.begins[0].AssociationState != "conflict" || repo.begins[0].AssociationReason == nil || *repo.begins[0].AssociationReason != "identity_conflict" {
		t.Fatalf("identity conflict was lost: %+v", repo.begins)
	}
}
