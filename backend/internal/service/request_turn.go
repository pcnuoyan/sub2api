package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrRequestTurnContentChanged = errors.New("内容来源已变化，请重新加载")

// RequestTurnManagedError 防止单调用操作意外扩大到整轮。
type RequestTurnManagedError struct{ TurnID int64 }

func (e *RequestTurnManagedError) Error() string {
	return fmt.Sprintf("该调用由提问 %d 统一管理", e.TurnID)
}

// RequestRecordLink 只保存协议引用事实，不保存工具参数或工具输出。
type RequestRecordLink struct {
	RefKind        string  `json:"ref_kind"`
	RefRole        string  `json:"ref_role"`
	RefNamespace   string  `json:"ref_namespace"`
	RefValue       string  `json:"ref_value"`
	ScopeKind      *string `json:"scope_kind"`
	ScopeValue     *string `json:"scope_value"`
	TargetRecordID *int64  `json:"target_record_id,string"`
	RelationState  string  `json:"relation_state"`
	IssueCode      *string `json:"issue_code"`
}

// RequestTurn 是一条用户提问的元数据；正文通过调用引用读取。
type RequestTurn struct {
	ID                       int64      `json:"id,string"`
	TurnUID                  string     `json:"turn_uid"`
	UserID                   int64      `json:"user_id,string"`
	APIKeyID                 int64      `json:"api_key_id,string"`
	Protocol                 string     `json:"protocol"`
	ExternalThreadID         *string    `json:"external_thread_id"`
	ExternalTurnID           *string    `json:"external_turn_id"`
	IdentitySource           string     `json:"identity_source"`
	RootRecordID             *int64     `json:"root_record_id,string"`
	InputRecordID            *int64     `json:"input_record_id,string"`
	FinalRecordID            *int64     `json:"final_record_id,string"`
	ExecutionState           string     `json:"execution_state"`
	CaptureState             string     `json:"capture_state"`
	CompletionEvidence       string     `json:"completion_evidence"`
	IssueCode                *string    `json:"issue_code"`
	CallCount                int64      `json:"call_count"`
	ToolCallCount            int64      `json:"tool_call_count"`
	StartedAt                time.Time  `json:"started_at"`
	LastEventAt              time.Time  `json:"last_event_at"`
	CompletedAt              *time.Time `json:"completed_at"`
	DefaultRetentionDays     *int       `json:"default_retention_days"`
	RetentionSource          string     `json:"retention_source"`
	ExpiresAt                *time.Time `json:"expires_at"`
	RetentionVersion         int        `json:"retention_version"`
	RetentionUpdatedBy       *int64     `json:"retention_updated_by,string"`
	AggregateVersion         int64      `json:"aggregate_version"`
	DeletedAt                *time.Time `json:"deleted_at"`
	PurgeAfter               *time.Time `json:"purge_after"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
	UserName                 string     `json:"user_name"`
	APIKeyName               string     `json:"api_key_name"`
	RequestedModel           *string    `json:"requested_model"`
	RequestedReasoningEffort *string    `json:"requested_reasoning_effort"`
	InputPreview             string     `json:"input_preview"`
	InputPreviewHasMore      bool       `json:"input_preview_has_more"`
}

type RequestTurnList struct {
	Items      []RequestTurn `json:"items"`
	Page       int           `json:"page"`
	PageSize   int           `json:"page_size"`
	Total      int64         `json:"total"`
	TotalPages int64         `json:"total_pages"`
	Snapshot   string        `json:"snapshot"`
}
type RequestTurnDetail struct {
	Turn                       *RequestTurn                 `json:"turn"`
	Input                      *RequestTurnSourceContent    `json:"input"`
	FinalOutput                *RequestTurnSourceContent    `json:"final_output"`
	UnconfirmedOutput          *RequestTurnSourceContent    `json:"unconfirmed_output"`
	OutputCandidates           []RequestTurnOutputCandidate `json:"output_candidates"`
	ContentVersion             int64                        `json:"content_version"`
	OutputCandidatesNextCursor string                       `json:"output_candidates_next_cursor"`
	OutputCandidatesHasMore    bool                         `json:"output_candidates_has_more"`
}
type RequestTurnSourceContent struct {
	RecordID int64               `json:"record_id,string"`
	Phase    string              `json:"phase"`
	Evidence string              `json:"evidence"`
	Page     *RequestContentPage `json:"page"`
}
type RequestTurnOutputCandidate struct {
	RecordID     int64      `json:"record_id,string"`
	Phase        string     `json:"phase"`
	Evidence     string     `json:"evidence"`
	RequestState string     `json:"request_state"`
	CompletedAt  *time.Time `json:"completed_at"`
}
type RequestTurnOutputCandidatePage struct {
	Items      []RequestTurnOutputCandidate `json:"items"`
	NextCursor string                       `json:"next_cursor"`
	HasMore    bool                         `json:"has_more"`
}

// RequestTurnRepository 扩展内容存储；旧 mock 无需实现后台归组接口。
type RequestTurnRepository interface {
	AggregateTurns(context.Context, int) (int, error)
	ListTurns(context.Context, RequestContentListFilter) (*RequestTurnList, error)
	GetTurn(context.Context, int64) (*RequestTurn, error)
	TurnDetail(context.Context, int64) (*RequestTurnDetail, error)
	TurnContents(context.Context, int64, string, int64, string) (*RequestTurnSourceContent, error)
	TurnOutputCandidates(context.Context, int64, string) (*RequestTurnOutputCandidatePage, error)
	TurnCalls(context.Context, int64, int, int) (*RequestContentList, error)
	TurnFilters(context.Context) (*RequestContentFilters, error)
	UpdateTurnRetention(context.Context, int64, int64, RequestContentRetentionUpdate) (*RequestTurn, error)
	DeleteTurn(context.Context, int64) error
}
