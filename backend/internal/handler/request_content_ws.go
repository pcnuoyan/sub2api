package handler

import (
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// requestContentWSCapture 跨上游重试持有同一轮采集，只有新用户轮次才创建新记录。
type requestContentWSCapture struct {
	mu           sync.Mutex
	svc          *service.RequestContentService
	current      *contentCaptureSession
	accountID    int64
	accountName  string
	resultReady  bool
	lastFailed   bool
	connectionID string
	sequence     int64
	headers      http.Header
}

func newRequestContentWSCapture(c *gin.Context, key *service.APIKey, body []byte, started time.Time) *requestContentWSCapture {
	w := &requestContentWSCapture{connectionID: uuid.NewString(), sequence: 1}
	if c.Request != nil {
		w.headers = contentIdentityHeaders(c.Request.Header)
	}
	value, _ := c.Get(requestContentServiceKey)
	w.svc, _ = value.(*service.RequestContentService)
	if w.svc != nil {
		w.current = beginContentCapture(w.svc, c, key, "responses", body, "websocket", started, captureIdentityOptions{headers: w.headers, firstFrame: true, connectionID: w.connectionID, sequence: w.sequence})
		if w.current != nil {
			w.current.record.Stream = true
		}
	}
	return w
}

func (w *requestContentWSCapture) begin(c *gin.Context, key *service.APIKey, body []byte, model string) {
	if w.svc == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.finish()
	w.resultReady, w.lastFailed = false, false
	w.sequence++
	w.current = beginContentCapture(w.svc, c, key, "responses", body, "websocket", time.Now(), captureIdentityOptions{headers: w.headers, connectionID: w.connectionID, sequence: w.sequence})
	if w.current != nil {
		w.current.record.Stream = true
		w.current.record.RequestedModel = contentString(model, 200)
		w.applyAccount()
	}
}

func (w *requestContentWSCapture) applyAccount() {
	if w.current != nil && w.accountID > 0 {
		id := w.accountID
		w.current.record.AccountID = &id
		w.current.record.AccountName = contentString(w.accountName, 255)
	}
}

func (w *requestContentWSCapture) setAccount(account *service.Account) {
	if account == nil || w.svc == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.accountID, w.accountName = account.ID, account.Name
	w.applyAccount()
	// 换号和同号重试沿用输入；上一尝试错误不能覆盖最终成功状态。
	w.lastFailed, w.resultReady = false, false
}

func (w *requestContentWSCapture) observe(payload []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current == nil {
		return
	}
	w.current.observer.Event(payload)
	w.current.visibleTime()
	// passthrough 的用量回调先于写客户端，native 路径则相反；两边都齐备才结束。
	if w.resultReady && w.current.observer.Terminal {
		w.finish()
	}
}

func (w *requestContentWSCapture) afterTurn(result *service.OpenAIForwardResult, turnErr error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current == nil {
		return
	}
	w.lastFailed = turnErr != nil
	w.resultReady = true
	if result != nil {
		model := result.UpstreamModel
		if model == "" {
			model = result.Model
		}
		w.current.record.UpstreamModel = contentString(model, 200)
		w.current.record.ReasoningEffort = result.ReasoningEffort
		// 请求推理参数来自客户端原帧，不能被策略改写后的字段覆盖。
	}
	if w.current.observer.Terminal {
		w.finish()
	}
}

// finish 只在持锁时调用；没有客户端终态的断连不会被上游成功回调伪装成完整回复。
func (w *requestContentWSCapture) finish() {
	if w.current == nil {
		return
	}
	w.current.finishLocked(w.lastFailed && !w.current.observer.Completed, !w.current.observer.Completed && !w.current.observer.Failed && w.current.observer.Content.Issue == "")
	w.current = nil
}

func (w *requestContentWSCapture) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.finish()
}
