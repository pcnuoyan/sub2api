package handler

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestcontent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const requestContentServiceKey = "custom_request_content_service"

var requestContentSlots = make(chan struct{}, 32)

type contentCaptureSession struct {
	mu           sync.Mutex
	svc          *service.RequestContentService
	handle       *service.RequestContentHandle
	record       service.RequestRecord
	observer     *requestcontent.Observer
	inputIssue   string
	firstVisible *int64
	finished     bool
}

// RequestContentMiddleware 观察普通聊天协议的客户端可见数据，采集关闭时不读取请求体。
func RequestContentMiddleware(svc *service.RequestContentService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if svc == nil {
			c.Next()
			return
		}
		c.Set(requestContentServiceKey, svc)
		if c.Request.Method != http.MethodPost {
			c.Next()
			return
		}
		protocol := requestContentProtocol(c.Request.URL.Path)
		if protocol == "" || !svc.SnapshotConfig().Enabled {
			c.Next()
			return
		}
		key, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || key == nil {
			c.Next()
			return
		}
		// 复用既有预读缓冲和限流预算，不为日志额外复制整份请求。
		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			if !middleware.RejectRequestBodyReadError(c, "request_content", err) {
				middleware.AbortWithRequestBodyReadFailure(c, "request_content", err)
			}
			return
		}
		requestmodel.ResetRequestBody(c.Request, body)
		session := beginContentCapture(svc, c, key, protocol, body, "http", time.Now())
		if session == nil {
			c.Next()
			return
		}
		writer := &requestContentWriter{ResponseWriter: c.Writer, session: session}
		c.Writer = writer
		defer func() {
			sse := strings.Contains(writer.Header().Get("Content-Type"), "text/event-stream")
			session.mu.Lock()
			session.observer.Finish(sse)
			session.record.Stream = sse
			status := writer.Status()
			session.record.HTTPStatus = &status
			if id := c.GetInt64(opsAccountIDKey); id > 0 {
				session.record.AccountID = &id
			}
			session.record.UpstreamModel = contentString(c.GetString(service.OpsUpstreamModelKey), 200)
			_, streamError := service.GetOpsStreamError(c)
			failed := status >= 400 || streamError
			// 客户端读到终态后关闭连接会取消上下文；已经成功送达的终态优先于该取消信号。
			interrupted := writer.writeFailed || !session.observer.Completed && (c.Request.Context().Err() != nil || !failed && session.observer.Content.Issue == "")
			session.finishLocked(failed, interrupted)
			session.mu.Unlock()
		}()
		c.Next()
	}
}

func requestContentProtocol(path string) string {
	switch {
	case strings.HasSuffix(path, "/responses"):
		return "responses"
	case strings.HasSuffix(path, "/chat/completions"):
		return "chat_completions"
	case strings.HasSuffix(path, "/messages"):
		return "messages"
	case strings.Contains(path, "/models/") && (strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent")):
		return "gemini"
	default:
		return ""
	}
}

func contentString(value string, max int) *string {
	if value == "" {
		return nil
	}
	if len(value) > max {
		value = value[:max]
		for !utf8.ValidString(value) {
			value = value[:len(value)-1]
		}
	}
	return &value
}

func beginContentCapture(svc *service.RequestContentService, c *gin.Context, key *service.APIKey, protocol string, body []byte, transport string, started time.Time, captureOptions ...captureIdentityOptions) *contentCaptureSession {
	config := svc.SnapshotConfig()
	if !config.Enabled {
		return nil
	}
	select {
	case requestContentSlots <- struct{}{}:
	default:
		svc.CountDroppedCapture()
		return nil
	}
	input := requestcontent.Input(protocol, body, config.MaxTextBytes)
	input.Stream = input.Stream || transport == "websocket" || protocol == "gemini" && strings.HasSuffix(c.Request.URL.Path, ":streamGenerateContent")
	name := fmt.Sprintf("用户 %d", key.UserID)
	if key.User != nil && key.User.Username != "" {
		name = key.User.Username
	}
	record := service.RequestRecord{UserID: key.UserID, APIKeyID: key.ID, UserName: name, APIKeyName: key.Name, GroupID: key.GroupID, Protocol: protocol, Endpoint: NormalizeInboundEndpoint(c.Request.URL.Path), Transport: transport, Stream: input.Stream, StartedAt: started, RequestState: "in_progress", CaptureState: "pending", RequestedModel: contentString(input.Model, 200), RequestedReasoningEffort: contentString(input.Effort, 32)}
	options := captureIdentityOptions{firstFrame: true}
	if c.Request != nil {
		options.headers = contentIdentityHeaders(c.Request.Header)
	}
	if len(captureOptions) > 0 {
		options = captureOptions[0]
	}
	identity := requestcontent.ExtractIdentity(protocol, body, options.headers, options.firstFrame)
	referenceIssue := applyContentIdentity(&record, identity, input.InputState, options)
	// 辅助压缩、记忆和预热请求可能重放完整历史，不把其中的旧用户文字再次采集。
	switch identity.RequestKind {
	case "compaction", "memory", "prewarm":
		input.Content = requestcontent.NewContent(config.MaxTextBytes)
		input.InputState = "assistant_continuation"
		input.InputIssue = ""
	}
	record.Metadata = map[string]any{"input_state": input.InputState}
	if identity.QuestionReply && input.InputState == "tool_continuation" {
		record.Metadata["question_reply"] = true
	}
	if input.InputIssue != "" {
		record.Metadata["input_issue"] = input.InputIssue
	}
	if input.Content.Issue == "" {
		input.Content.Issue = referenceIssue
	}
	if key.Group != nil {
		record.GroupName = contentString(key.Group.Name, 255)
	}
	if protocol == "gemini" {
		model := strings.TrimPrefix(c.Param("modelAction"), "/")
		if i := strings.LastIndex(model, ":"); i >= 0 {
			model = model[:i]
		}
		record.RequestedModel = contentString(model, 200)
	}
	if c.Request != nil {
		requestID, _ := c.Request.Context().Value(ctxkey.RequestID).(string)
		clientID, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		record.RequestID = contentString(requestID, 128)
		record.ClientRequestID = contentString(clientID, 128)
	}
	handle := svc.BeginCapture(record, contentParts(input.Content.Parts(), "input"))
	if handle == nil {
		<-requestContentSlots
		return nil
	}
	observer := requestcontent.NewObserver(protocol, config.MaxTextBytes)
	observer.ExpectedCandidates = max(1, input.Candidates)
	return &contentCaptureSession{svc: svc, handle: handle, record: record, inputIssue: input.Content.Issue, observer: observer}
}

func contentParts(parts []requestcontent.Part, direction string) []service.RequestContentPart {
	out := make([]service.RequestContentPart, 0, len(parts))
	for index, p := range parts {
		part := service.RequestContentPart{Direction: direction, PartIndex: index, ContentType: p.Type, IsTruncated: p.Truncated}
		if direction == "output" {
			phase := p.Phase
			if phase == "" {
				phase = "unclassified"
			}
			part.OutputPhase = &phase
		}
		if p.Type == "text" {
			text, chars, size := p.Text, p.ObservedChars, p.ObservedBytes
			part.TextContent = &text
			part.ObservedChars = &chars
			part.ObservedBytes = &size
		}
		out = append(out, part)
	}
	return out
}

func (s *contentCaptureSession) visibleTime() {
	if s.firstVisible == nil && s.observer.Content.HasVisible() {
		elapsed := time.Since(s.record.StartedAt).Milliseconds()
		s.firstVisible = &elapsed
	}
}

func (s *contentCaptureSession) finishLocked(failed, interrupted bool) {
	if s.finished {
		return
	}
	s.finished = true
	defer func() { <-requestContentSlots }()
	now := time.Now()
	duration := now.Sub(s.record.StartedAt).Milliseconds()
	s.record.CompletedAt = &now
	s.record.DurationMS = &duration
	s.record.FirstTokenMS = s.firstVisible
	s.record.Metadata["output_state"] = s.observer.OutputState()
	// 观察器看到的是客户端响应，不能写进上游命名空间。
	s.record.ClientResponseID = contentString(requestcontent.OpaqueID(s.observer.ResponseID), 255)
	s.record.ProtocolStopReason = contentString(s.observer.ProtocolStopReason, 32)
	s.record.ObservedPhases = append([]string(nil), s.observer.ObservedPhases...)
	s.record.CompletionEvidence = s.observer.CompletionEvidence()
	s.record.DeliveryState = "unknown"
	if s.observer.Terminal && s.observer.Seen {
		s.record.DeliveryState = "written"
	}
	if interrupted {
		s.record.DeliveryState = "failed"
	}
	if failed || interrupted {
		s.record.CompletionEvidence = "none"
	}
	references, referenceIssue := s.observer.References()
	if !appendContentReferences(&s.record, references) || referenceIssue != "" {
		s.inputIssue = "link_limit"
	}
	s.record.RequestState = "unknown"
	if s.observer.Completed {
		s.record.RequestState = "completed"
	}
	if failed || s.observer.Failed {
		s.record.RequestState = "failed"
		s.record.ErrorCode = contentString("request_failed", 64)
	} else if interrupted {
		s.record.RequestState = "interrupted"
	}
	s.record.CaptureState = "complete"
	issue := s.inputIssue
	if s.observer.Content.Issue != "" {
		issue = s.observer.Content.Issue
	}
	if issue != "" {
		s.record.CaptureState = "partial"
		s.record.CaptureIssueCode = contentString(issue, 64)
	} else if s.record.RequestState == "interrupted" {
		s.record.CaptureState = "partial"
	}
	s.svc.FinishCapture(s.handle, s.record, contentParts(s.observer.OutputParts(), "output"))
}

type requestContentWriter struct {
	gin.ResponseWriter
	session     *contentCaptureSession
	writeFailed bool
}

// Write 先透传字节，只观察底层确认写出的部分；不改变 Flush/Hijack 等原有能力。
func (w *requestContentWriter) Write(p []byte) (int, error) {
	return w.writeTo(w.ResponseWriter, p)
}

// writeTo 让普通响应与 Ops 去重后的流式错误共用实际写出字节的采集规则。
func (w *requestContentWriter) writeTo(dst gin.ResponseWriter, p []byte) (int, error) {
	n, err := dst.Write(p)
	if err != nil || n < len(p) {
		w.writeFailed = true
	}
	if n > 0 {
		w.session.mu.Lock()
		w.session.observer.Feed(p[:n], strings.Contains(dst.Header().Get("Content-Type"), "text/event-stream"))
		w.session.visibleTime()
		w.session.mu.Unlock()
	}
	return n, err
}

// WriteString 与 Write 共用相同观察路径，避免 Gin 的字符串响应绕过采集。
func (w *requestContentWriter) WriteString(value string) (int, error) { return w.Write([]byte(value)) }

// Unwrap 允许标准库 ResponseController 继续访问原始连接能力。
func (w *requestContentWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
