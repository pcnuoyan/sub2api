package service

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// normalizeTurnCapture 验证关联标识而不截断，防止不同长标识被合并。
func normalizeTurnCapture(r *RequestRecord) {
	invalid := false
	for _, value := range []**string{&r.OriginalThreadID, &r.OriginalTurnID, &r.ClientMessageID, &r.ClientResponseID, &r.PreviousResponseID} {
		if *value != nil && (!utf8.ValidString(**value) || len(**value) > 255 || strings.IndexFunc(**value, func(c rune) bool { return c < 32 || c == 127 }) >= 0) {
			*value = nil
			invalid = true
		}
	}
	if invalid {
		r.AssociationState = "conflict"
		reason := "identity_invalid"
		r.AssociationReason = &reason
	}
	if r.IdentitySource != nil {
		switch *r.IdentitySource {
		case "client_metadata", "client_header", "codex_turn_metadata", "root_capture":
		default:
			r.IdentitySource = nil
		}
	}
	if r.RequestKind != nil {
		switch *r.RequestKind {
		case "turn", "prewarm", "compaction", "memory", "subagent", "other":
		default:
			v := "other"
			r.RequestKind = &v
		}
	}
	if r.ProtocolStopReason != nil {
		switch *r.ProtocolStopReason {
		case "", "completed", "done", "stop", "end_turn", "stop_sequence", "tool_use", "pause_turn", "tool_calls", "function_call", "length", "max_tokens", "max_output_tokens", "incomplete", "cancelled", "canceled", "error", "content_filter", "safety", "refusal", "other":
		default:
			v := "other"
			r.ProtocolStopReason = &v
		}
	}
	if r.WSConnectionID != nil {
		if _, e := uuid.Parse(*r.WSConnectionID); e != nil {
			r.WSConnectionID = nil
		}
	}
	if r.CallRole != "continuation" && r.CallRole != "auxiliary" {
		r.CallRole = "root"
	}
	if r.AssociationState != "conflict" {
		r.AssociationState = "pending"
	}
	switch r.CompletionEvidence {
	case "final_phase", "protocol_end", "single_response":
	default:
		r.CompletionEvidence = "none"
	}
	switch r.DeliveryState {
	case "written", "failed":
	default:
		r.DeliveryState = "unknown"
	}
	phases := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, p := range r.ObservedPhases {
		switch p {
		case "final_answer", "commentary", "unclassified", "analysis", "reasoning", "thinking":
			if !seen[p] {
				phases = append(phases, p)
				seen[p] = true
			}
		}
	}
	r.ObservedPhases = phases
	out := make([]RequestRecordLink, 0, min(512, len(r.Links)))
	used := 0
	for _, l := range r.Links {
		if l.RefKind != "response" && l.RefKind != "tool_call" && l.RefKind != "parent_turn" {
			continue
		}
		if l.RefRole != "produced" && l.RefRole != "consumed" {
			continue
		}
		if l.RefNamespace != "client" && l.RefNamespace != "upstream" {
			continue
		}
		if l.RefValue == "" || len(l.RefValue) > 255 || !utf8.ValidString(l.RefValue) || strings.IndexFunc(l.RefValue, func(c rune) bool { return c < 32 || c == 127 }) >= 0 {
			continue
		}
		if (l.ScopeKind == nil) != (l.ScopeValue == nil) {
			l.ScopeKind = nil
			l.ScopeValue = nil
		}
		if l.ScopeValue != nil && (len(*l.ScopeValue) > 255 || !utf8.ValidString(*l.ScopeValue) || strings.IndexFunc(*l.ScopeValue, func(c rune) bool { return c < 32 || c == 127 }) >= 0 || (*l.ScopeKind != "thread" && *l.ScopeKind != "connection" && *l.ScopeKind != "response")) {
			l.ScopeKind = nil
			l.ScopeValue = nil
		}
		used += len(l.RefValue) + 64
		if l.ScopeValue != nil {
			used += len(*l.ScopeValue)
		}
		if len(out) >= 512 || used > 64<<10 {
			reason := "link_limit"
			r.AssociationReason = &reason
			r.AssociationState = "conflict"
			break
		}
		l.TargetRecordID = nil
		l.RelationState = "pending"
		l.IssueCode = nil
		out = append(out, l)
	}
	r.Links = out
}

// runTurnAggregator 使用独立有界任务，数据库归组不会阻塞内容写入队列。
func (s *RequestContentService) runTurnAggregator() {
	defer close(s.aggregateDone)
	repo, ok := s.repo.(RequestTurnRepository)
	if !ok || s.disabled {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var lastReport time.Time
	var failures RequestTurnAggregationError
	failedBatches, completed := 0, 0
	// 归组异常按固定分类聚合，最多每三十秒报告一次，不拼接原始错误。
	report := func() {
		if failedBatches == 0 {
			return
		}
		log.Printf("[request_content] 归组批次异常：批次=%d，已完成=%d，失败=%d，超时=%d，取消=%d，数据库=%d，租约释放失败=%d", failedBatches, completed, failures.Failed, failures.Timeout, failures.Canceled, failures.Database, failures.LeaseRelease)
		failures = RequestTurnAggregationError{}
		failedBatches, completed = 0, 0
		lastReport = time.Now()
	}
	defer report()
	for {
		select {
		case <-s.stop:
			return
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
			done, err := repo.AggregateTurns(ctx, 50)
			cancel()
			if err != nil && s.ctx.Err() == nil {
				s.failed.Add(1)
				failedBatches++
				completed += done
				var batchFailure *RequestTurnAggregationError
				if errors.As(err, &batchFailure) {
					failures.Failed += batchFailure.Failed
					failures.Timeout += batchFailure.Timeout
					failures.Canceled += batchFailure.Canceled
					failures.Database += batchFailure.Database
					failures.LeaseRelease += batchFailure.LeaseRelease
				} else {
					failures.Failed++
					switch {
					case errors.Is(err, context.DeadlineExceeded):
						failures.Timeout++
					case errors.Is(err, context.Canceled):
						failures.Canceled++
					default:
						failures.Database++
					}
				}
			}
			if failedBatches > 0 && (lastReport.IsZero() || time.Since(lastReport) >= 30*time.Second) {
				report()
			}
		}
	}
}
func (s *RequestContentService) turnRepository() (RequestTurnRepository, error) {
	r, ok := s.repo.(RequestTurnRepository)
	if !ok {
		return nil, ErrRequestContentUnavailable
	}
	return r, nil
}
func (s *RequestContentService) ListTurns(ctx context.Context, f RequestContentListFilter) (*RequestTurnList, error) {
	if f.Page == 0 {
		f.Page = 1
	}
	if f.PageSize == 0 {
		f.PageSize = 20
	}
	if f.Page < 1 || f.Page > 1000000 || (f.PageSize != 10 && f.PageSize != 20 && f.PageSize != 50 && f.PageSize != 100) || len(f.Search) > 256 || len(f.Model) > 200 || f.UserID != nil && *f.UserID <= 0 {
		return nil, ErrRequestContentInvalid
	}
	switch f.State {
	case "", "in_progress", "waiting_tool", "completed", "failed", "interrupted", "unknown":
	default:
		return nil, ErrRequestContentInvalid
	}
	switch f.Retention {
	case "", "default", "override", "permanent":
	default:
		return nil, ErrRequestContentInvalid
	}
	if f.StartedAfter != nil && f.StartedBefore != nil && f.StartedAfter.After(*f.StartedBefore) {
		return nil, ErrRequestContentInvalid
	}
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.ListTurns(ctx, f)
}
func (s *RequestContentService) TurnDetail(ctx context.Context, id int64) (*RequestTurnDetail, error) {
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.TurnDetail(ctx, id)
}
func (s *RequestContentService) GetTurn(ctx context.Context, id int64) (*RequestTurn, error) {
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.GetTurn(ctx, id)
}
func (s *RequestContentService) TurnOutputCandidates(ctx context.Context, id int64, cursor string) (*RequestTurnOutputCandidatePage, error) {
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.TurnOutputCandidates(ctx, id, cursor)
}
func (s *RequestContentService) TurnContents(ctx context.Context, id int64, direction string, recordID int64, cursor string) (*RequestTurnSourceContent, error) {
	if direction != "input" && direction != "output" || recordID < 0 {
		return nil, ErrRequestContentInvalid
	}
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.TurnContents(ctx, id, direction, recordID, cursor)
}
func (s *RequestContentService) TurnCalls(ctx context.Context, id int64, page, size int) (*RequestContentList, error) {
	if page < 1 || page > 1000000 || (size != 10 && size != 20 && size != 50 && size != 100) {
		return nil, ErrRequestContentInvalid
	}
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.TurnCalls(ctx, id, page, size)
}
func (s *RequestContentService) TurnFilters(ctx context.Context) (*RequestContentFilters, error) {
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.TurnFilters(ctx)
}
func (s *RequestContentService) UpdateTurnRetention(ctx context.Context, id, admin int64, in RequestContentRetentionUpdate) (*RequestTurn, error) {
	if s.disabled {
		return nil, ErrRequestContentUnavailable
	}
	if in.Version == nil || *in.Version < 0 {
		return nil, ErrRequestContentInvalid
	}
	r, e := s.turnRepository()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.UpdateTurnRetention(ctx, id, admin, in)
}
func (s *RequestContentService) DeleteTurn(ctx context.Context, id int64) error {
	if s.disabled {
		return ErrRequestContentUnavailable
	}
	r, e := s.turnRepository()
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.DeleteTurn(ctx, id)
}
