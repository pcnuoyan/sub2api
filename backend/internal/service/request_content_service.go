package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	DefaultRequestContentMaxTextBytes = 1 << 20
	requestContentQueueBytes          = 32 << 20
)

// DefaultRequestContentConfig 默认不采集，管理员开启后新记录保留30天。
func DefaultRequestContentConfig() RequestContentConfig {
	days := 30
	return RequestContentConfig{Version: 1, RetentionDays: &days, MaxTextBytes: DefaultRequestContentMaxTextBytes}
}
func ValidateRequestContentConfig(c RequestContentConfig) error {
	if c.Version != 1 || c.RetentionDays != nil && (*c.RetentionDays < 1 || *c.RetentionDays > 36500) || c.MaxTextBytes < 16<<10 || c.MaxTextBytes > 16<<20 {
		return ErrRequestContentInvalid
	}
	return nil
}

// RequestContentHandle 仅供同一轮请求使用；内部ID仅由队列线程访问。
type RequestContentHandle struct {
	id             int64
	limit          int
	started        time.Time
	finished       atomic.Bool
	inputTruncated bool
	inputSanitized bool
}
type requestContentEvent struct {
	handle *RequestContentHandle
	record RequestRecord
	parts  []RequestContentPart
	finish bool
	bytes  int64
}

// RequestContentService 用有界异步队列隔离正文存储与业务转发。
type RequestContentService struct {
	repo               RequestContentRepository
	config             atomic.Pointer[RequestContentConfig]
	events             chan requestContentEvent
	stop               chan struct{}
	done               chan struct{}
	aggregateDone      chan struct{}
	aggregateWake      chan struct{}
	monitorDone        chan struct{}
	backlog            atomic.Pointer[turnBacklogSample]
	aggregationFailed  atomic.Uint64
	summariesCompleted atomic.Uint64
	disabled           bool
	mu                 sync.Mutex
	stopped            bool
	pendingBytes       int64
	dropped            atomic.Uint64
	failed             atomic.Uint64
	ctx                context.Context
	cancel             context.CancelFunc
}

func NewRequestContentService(repo RequestContentRepository) *RequestContentService {
	s := &RequestContentService{
		repo: repo, events: make(chan requestContentEvent, 128), stop: make(chan struct{}),
		done: make(chan struct{}), aggregateDone: make(chan struct{}), aggregateWake: make(chan struct{}, 1),
		monitorDone: make(chan struct{}), disabled: os.Getenv("REQUEST_CONTENT_MODULE_DISABLED") == "1",
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	c := DefaultRequestContentConfig()
	s.config.Store(&c)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if repo != nil && !s.disabled {
		if v, err := repo.GetConfig(ctx); err == nil {
			s.config.Store(&v)
		}
	}
	go s.run()
	go s.runTurnAggregator()
	go s.monitorTurnBacklog()
	return s
}

// SnapshotConfig 返回独立配置副本；关闭只影响新轮次。
func (s *RequestContentService) SnapshotConfig() RequestContentConfig {
	if s == nil {
		return DefaultRequestContentConfig()
	}
	c := *s.config.Load()
	if s.disabled {
		c.Enabled = false
	}
	if c.RetentionDays != nil {
		days := *c.RetentionDays
		c.RetentionDays = &days
	}
	return c
}
func (s *RequestContentService) CountDroppedCapture() {
	if s != nil {
		s.dropped.Add(1)
	}
}
func (s *RequestContentService) enqueue(e requestContentEvent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.pendingBytes+e.bytes > requestContentQueueBytes {
		s.dropped.Add(1)
		return false
	}
	select {
	case s.events <- e:
		s.pendingBytes += e.bytes
		return true
	default:
		s.dropped.Add(1)
		return false
	}
}

func cloneContentRecord(r RequestRecord) RequestRecord {
	r.Metadata = normalizeContentMetadata(r.Metadata)
	r.InputPreview = ""
	normalizeTurnCapture(&r)
	raw, _ := json.Marshal(r)
	var out RequestRecord
	_ = json.Unmarshal(raw, &out)
	out.UserName = boundedContentString(out.UserName, 255)
	out.APIKeyName = boundedContentString(out.APIKeyName, 255)
	for _, item := range []struct {
		value **string
		limit int
	}{
		{&out.RequestID, 128}, {&out.ClientRequestID, 128}, {&out.UpstreamResponseID, 255},
		{&out.AccountName, 255}, {&out.GroupName, 255}, {&out.SessionID, 255}, {&out.SessionSource, 32},
		{&out.RequestedModel, 200}, {&out.UpstreamModel, 200}, {&out.RequestedReasoningEffort, 32}, {&out.ReasoningEffort, 32},
		{&out.ErrorCode, 64}, {&out.CaptureIssueCode, 64},
	} {
		if *item.value != nil {
			text := boundedContentString(**item.value, item.limit)
			*item.value = &text
		}
	}
	out.Protocol = boundedContentString(out.Protocol, 32)
	out.Endpoint = boundedContentString(strings.Split(out.Endpoint, "?")[0], 255)
	return out
}

// normalizeContentMetadata 仅保留采集状态枚举，禁止把任意正文、工具参数或凭据写入扩展元数据。
func normalizeContentMetadata(metadata map[string]any) map[string]any {
	out := make(map[string]any)
	if issue, ok := metadata["input_issue"].(string); ok {
		switch issue {
		case "invalid_json", "invalid_input_shape", "invalid_input_item", "unknown_item_type", "invalid_message_content", "unsupported_content_part", "input_reference_unavailable":
			out["input_issue"] = issue
		}
	}
	if state, ok := metadata["input_state"].(string); ok {
		switch state {
		case "captured", "tool_continuation", "assistant_continuation", "empty", "unsupported", "parse_error":
			out["input_state"] = state
			if state == "tool_continuation" && metadata["question_reply"] == true {
				out["question_reply"] = true
			}
		}
	}
	if state, ok := metadata["output_state"].(string); ok {
		switch state {
		case "captured", "tool_only", "no_visible_output", "incomplete", "parse_error":
			out["output_state"] = state
		}
	}
	return out
}

func boundedContentString(value string, limit int) string {
	value = strings.ReplaceAll(strings.ToValidUTF8(value, ""), "\x00", "")
	runes := []rune(value)
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}

func contentPartsSanitized(parts []RequestContentPart) bool {
	for _, p := range parts {
		if p.Sanitized {
			return true
		}
	}
	return false
}
func normalizeContentParts(parts []RequestContentPart, direction string, limit int) ([]RequestContentPart, int64, bool) {
	out := make([]RequestContentPart, 0, min(len(parts), 512))
	used := 0
	truncated := false
	for _, p := range parts {
		if len(out) >= 512 {
			truncated = true
			break
		}
		p.Direction = direction
		p.PartIndex = len(out)
		p.ID = 0
		p.RecordID = 0
		p.Metadata = map[string]any{}
		if direction != "output" {
			p.OutputPhase = nil
		} else if p.OutputPhase != nil && *p.OutputPhase != "final_answer" && *p.OutputPhase != "unclassified" {
			continue
		}
		if p.ObservedChars != nil {
			n := *p.ObservedChars
			p.ObservedChars = &n
		}
		if p.ObservedBytes != nil {
			n := *p.ObservedBytes
			p.ObservedBytes = &n
		}
		switch p.ContentType {
		case "text":
			truncated = truncated || p.IsTruncated
			if p.TextContent == nil {
				continue
			}
			text := strings.ReplaceAll(strings.ToValidUTF8(*p.TextContent, ""), "\x00", "")
			p.Sanitized = text != *p.TextContent
			if len(text) > limit-used {
				n := max(0, limit-used)
				for n > 0 && !utf8.ValidString(text[:n]) {
					n--
				}
				text = text[:n]
				p.IsTruncated = true
				truncated = true
			}
			p.TextContent = &text
			used += len(text)
			storedChars := int64(utf8.RuneCountInString(text))
			storedBytes := int64(len(text))
			if p.ObservedChars != nil && *p.ObservedChars < storedChars {
				p.ObservedChars = nil
			}
			if p.ObservedBytes != nil && *p.ObservedBytes < storedBytes {
				p.ObservedBytes = nil
			}
		case "image", "audio", "video", "file":
			p.TextContent = nil
			p.ObservedChars = nil
			p.ObservedBytes = nil
			p.IsTruncated = false
		default:
			continue
		}
		out = append(out, p)
	}
	return out, int64(used), truncated
}

// BeginCapture 非阻塞登记本轮，队列满或关闭时返回nil且不影响转发。
func (s *RequestContentService) BeginCapture(record RequestRecord, input []RequestContentPart) *RequestContentHandle {
	if s == nil || s.repo == nil {
		return nil
	}
	c := s.SnapshotConfig()
	if !c.Enabled {
		return nil
	}
	record = cloneContentRecord(record)
	if record.UserID <= 0 || record.APIKeyID <= 0 {
		s.CountDroppedCapture()
		return nil
	}
	if record.CaptureID == "" {
		record.CaptureID = uuid.NewString()
	}
	if _, err := uuid.Parse(record.CaptureID); err != nil {
		s.CountDroppedCapture()
		return nil
	}
	if record.StartedAt.IsZero() {
		record.StartedAt = time.Now().UTC()
	}
	record.DefaultRetentionDays = c.RetentionDays
	record.ExpiresAt = nil
	if c.RetentionDays != nil {
		expiry := record.StartedAt.Add(time.Duration(*c.RetentionDays) * 24 * time.Hour)
		record.ExpiresAt = &expiry
	}
	record.RetentionSource = "default"
	record.RequestState = "in_progress"
	record.CaptureState = "pending"
	record.SchemaVersion = 2
	parts, size, inputTruncated := normalizeContentParts(input, "input", c.MaxTextBytes)
	handle := &RequestContentHandle{limit: c.MaxTextBytes, started: record.StartedAt, inputTruncated: inputTruncated, inputSanitized: contentPartsSanitized(parts)}
	if !s.enqueue(requestContentEvent{handle: handle, record: record, parts: parts, bytes: size}) {
		return nil
	}
	return handle
}

// FinishCapture 仅追加一次终态；队列线程不会重新建立已删除的父记录。
func (s *RequestContentService) FinishCapture(h *RequestContentHandle, record RequestRecord, output []RequestContentPart) bool {
	if s == nil || h == nil || !h.finished.CompareAndSwap(false, true) {
		return false
	}
	record = cloneContentRecord(record)
	parts, size, truncated := normalizeContentParts(output, "output", h.limit)
	if record.RequestState == "" || record.RequestState == "in_progress" {
		record.RequestState = "unknown"
	}
	if record.CaptureState == "" || record.CaptureState == "pending" {
		record.CaptureState = "partial"
	}
	if truncated || h.inputTruncated {
		record.CaptureState = "partial"
		issue := "content_limit"
		record.CaptureIssueCode = &issue
	} else if h.inputSanitized || contentPartsSanitized(parts) {
		record.CaptureState = "partial"
		issue := "content_sanitized"
		record.CaptureIssueCode = &issue
	}
	if record.CompletedAt != nil && record.CompletedAt.Before(h.started) {
		record.CompletedAt = nil
		record.RequestState = "unknown"
	}
	return s.enqueue(requestContentEvent{handle: h, record: record, parts: parts, finish: true, bytes: size})
}

func (s *RequestContentService) process(e requestContentEvent) {
	defer func() { s.mu.Lock(); s.pendingBytes -= e.bytes; s.mu.Unlock() }()
	if s.ctx.Err() != nil {
		s.CountDroppedCapture()
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	var err error
	if !e.finish {
		var id int64
		id, err = s.repo.Begin(ctx, &e.record, e.parts)
		if err == nil {
			e.handle.id = id
		}
	} else if e.handle.id > 0 {
		err = s.repo.Finish(ctx, e.handle.id, &e.record, e.parts)
	}
	if err == nil && e.handle.id > 0 {
		s.wakeTurnAggregator()
	}
	if err != nil && !errors.Is(err, ErrRequestContentNotFound) {
		s.failed.Add(1)
		log.Printf("[request_content] 持久化失败，计数=%d；未记录正文或数据库错误详情", s.failed.Load())
	}
}
func (s *RequestContentService) run() {
	defer close(s.done)
	if s.disabled {
		<-s.stop
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case e := <-s.events:
			s.process(e)
		case <-ticker.C:
			if s.repo != nil {
				ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
				if c, err := s.repo.GetConfig(ctx); err == nil {
					s.config.Store(&c)
				}
				cancel()
				s.cleanupExpired()
			}
		case <-s.stop:
			for {
				select {
				case e := <-s.events:
					s.process(e)
				default:
					return
				}
			}
		}
	}
}

// cleanupExpired 在有限时间内分批清理，避免固定批量小于持续到期速率。
func (s *RequestContentService) cleanupExpired() {
	if s.disabled {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		deleted, err := s.repo.Cleanup(ctx, 500)
		if err != nil {
			if ctx.Err() == nil {
				s.failed.Add(1)
			}
			return
		}
		if deleted < 500 {
			return
		}
	}
}

func (s *RequestContentService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		close(s.stop)
	}
	s.mu.Unlock()
	select {
	case <-s.done:
		s.cancel()
	case <-time.After(10 * time.Second):
		s.cancel()
		log.Printf("[request_content] 关闭等待超时，未完成队列将保持明确的待完成状态")
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	}
	select {
	case <-s.aggregateDone:
	case <-time.After(time.Second):
	}
	if s.monitorDone != nil {
		select {
		case <-s.monitorDone:
		case <-time.After(time.Second):
		}
	}
}

func (s *RequestContentService) GetConfig(ctx context.Context) (RequestContentConfig, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := s.repo.GetConfig(ctx)
	if err == nil {
		s.config.Store(&c)
	}
	return c, err
}
func (s *RequestContentService) SetConfig(ctx context.Context, c RequestContentConfig) error {
	if s.disabled {
		return ErrRequestContentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if c.MaxTextBytes == 0 {
		c.MaxTextBytes = s.SnapshotConfig().MaxTextBytes
	}
	if err := ValidateRequestContentConfig(c); err != nil {
		return err
	}
	if c.RetentionDays != nil {
		days := *c.RetentionDays
		c.RetentionDays = &days
	}
	if err := s.repo.SetConfig(ctx, c); err != nil {
		return err
	}
	s.config.Store(&c)
	return nil
}
func (s *RequestContentService) List(ctx context.Context, f RequestContentListFilter) (*RequestContentList, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if f.PageSize == 0 {
		f.PageSize = 20
	}
	if f.PageSize != 10 && f.PageSize != 20 && f.PageSize != 50 && f.PageSize != 100 {
		return nil, ErrRequestContentInvalid
	}
	if f.Page < 0 || f.Page > 1000000 || f.Page > 0 && f.Cursor != "" || f.Page == 0 && f.Snapshot != "" {
		return nil, ErrRequestContentInvalid
	}
	if len(f.Search) > 256 || len(f.Model) > 200 || f.UserID != nil && *f.UserID <= 0 {
		return nil, ErrRequestContentInvalid
	}
	if f.State != "" && f.State != "in_progress" && f.State != "completed" && f.State != "failed" && f.State != "interrupted" && f.State != "unknown" {
		return nil, ErrRequestContentInvalid
	}
	if f.Retention != "" && f.Retention != "default" && f.Retention != "override" && f.Retention != "permanent" {
		return nil, ErrRequestContentInvalid
	}
	switch f.Association {
	case "", "unlinked", "linked", "pending", "conflict", "historical":
	default:
		return nil, ErrRequestContentInvalid
	}
	switch f.History {
	case "", "all", "new", "historical":
	default:
		return nil, ErrRequestContentInvalid
	}
	if f.StartedAfter != nil && f.StartedBefore != nil && f.StartedAfter.After(*f.StartedBefore) {
		return nil, ErrRequestContentInvalid
	}
	return s.repo.List(ctx, f)
}
func (s *RequestContentService) Detail(ctx context.Context, id int64) (*RequestContentDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	input, err := s.Contents(ctx, id, "input", "")
	if err != nil {
		return nil, err
	}
	output, err := s.Contents(ctx, id, "output", "")
	if err != nil {
		return nil, err
	}
	return &RequestContentDetail{r, input, output}, nil
}
func (s *RequestContentService) Contents(ctx context.Context, id int64, direction, cursor string) (*RequestContentPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if direction != "input" && direction != "output" {
		return nil, ErrRequestContentInvalid
	}
	return s.repo.Contents(ctx, id, direction, cursor)
}
func (s *RequestContentService) Filters(ctx context.Context) (*RequestContentFilters, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.repo.Filters(ctx)
}
func (s *RequestContentService) UpdateRetention(ctx context.Context, id, adminID int64, in RequestContentRetentionUpdate) (*RequestRecord, error) {
	if s.disabled {
		return nil, ErrRequestContentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if in.Version == nil || *in.Version < 0 {
		return nil, ErrRequestContentInvalid
	}
	return s.repo.UpdateRetention(ctx, id, adminID, in)
}
func (s *RequestContentService) Delete(ctx context.Context, id int64) error {
	if s.disabled {
		return ErrRequestContentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.repo.Delete(ctx, id)
}

// ResolveRequestContentRetention 使用创建时快照恢复默认，禁止把过期期限偷偷延长。
func ResolveRequestContentRetention(r *RequestRecord, in RequestContentRetentionUpdate, now time.Time) (*time.Time, string, error) {
	var expiry *time.Time
	source := "override"
	switch in.Mode {
	case "days":
		if in.Days == nil || *in.Days < 1 || *in.Days > 36500 {
			return nil, "", ErrRequestContentInvalid
		}
		date := now.Add(time.Duration(*in.Days) * 24 * time.Hour)
		expiry = &date
	case "date":
		if in.ExpiresAt == nil {
			return nil, "", ErrRequestContentInvalid
		}
		expiry = in.ExpiresAt
	case "permanent":
	case "default":
		source = "default"
		if r.DefaultRetentionDays != nil {
			date := r.StartedAt.Add(time.Duration(*r.DefaultRetentionDays) * 24 * time.Hour)
			expiry = &date
		}
	default:
		return nil, "", ErrRequestContentInvalid
	}
	if expiry != nil && !expiry.After(now) {
		return nil, "", fmt.Errorf("%w：创建时默认期限已过或到期时间无效，请选择新期限", ErrRequestContentInvalid)
	}
	return expiry, source, nil
}
