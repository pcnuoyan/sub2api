package service

import (
	"context"
	"errors"
	"time"
)

var (
	ErrRequestContentNotFound    = errors.New("记录已到期或被删除")
	ErrRequestContentConflict    = errors.New("保留期限已被修改，请刷新后重试")
	ErrRequestContentInvalid     = errors.New("内容记录参数无效")
	ErrRequestContentUnavailable = errors.New("内容记录暂时不可用")
)

const RequestContentConfigKey = "request_content_log_config"

// RequestContentConfig 定义新请求的采集开关和保留策略；空天数表示永久。
type RequestContentConfig struct {
	Version       int  `json:"version"`
	Enabled       bool `json:"enabled"`
	RetentionDays *int `json:"retention_days"`
	MaxTextBytes  int  `json:"max_text_bytes"`
}

// RequestRecord 保存请求元数据；正文与计费数据独立存放。
type RequestRecord struct {
	ID                       int64               `json:"id,string"`
	CaptureID                string              `json:"capture_id"`
	RequestID                *string             `json:"request_id"`
	ClientRequestID          *string             `json:"client_request_id"`
	UpstreamResponseID       *string             `json:"upstream_response_id"`
	UserID                   int64               `json:"user_id,string"`
	APIKeyID                 int64               `json:"api_key_id,string"`
	AccountID                *int64              `json:"account_id,string"`
	GroupID                  *int64              `json:"group_id,string"`
	UserName                 string              `json:"user_name"`
	APIKeyName               string              `json:"api_key_name"`
	AccountName              *string             `json:"account_name"`
	GroupName                *string             `json:"group_name"`
	UsageLogID               *int64              `json:"usage_log_id,string"`
	UsageLogCreatedAt        *time.Time          `json:"usage_log_created_at"`
	SessionID                *string             `json:"session_id"`
	SessionSource            *string             `json:"session_source"`
	RequestedModel           *string             `json:"requested_model"`
	UpstreamModel            *string             `json:"upstream_model"`
	RequestedReasoningEffort *string             `json:"requested_reasoning_effort"`
	ReasoningEffort          *string             `json:"reasoning_effort"`
	Protocol                 string              `json:"protocol"`
	Endpoint                 string              `json:"endpoint"`
	Transport                string              `json:"transport"`
	Stream                   bool                `json:"stream"`
	RequestState             string              `json:"request_state"`
	CaptureState             string              `json:"capture_state"`
	HTTPStatus               *int                `json:"http_status"`
	ErrorCode                *string             `json:"error_code"`
	CaptureIssueCode         *string             `json:"capture_issue_code"`
	StartedAt                time.Time           `json:"started_at"`
	CompletedAt              *time.Time          `json:"completed_at"`
	DurationMS               *int64              `json:"duration_ms"`
	FirstTokenMS             *int64              `json:"first_token_ms"`
	DefaultRetentionDays     *int                `json:"default_retention_days"`
	RetentionSource          string              `json:"retention_source"`
	ExpiresAt                *time.Time          `json:"expires_at"`
	RetentionVersion         int                 `json:"retention_version"`
	RetentionUpdatedBy       *int64              `json:"retention_updated_by,string"`
	SchemaVersion            int                 `json:"schema_version"`
	Metadata                 map[string]any      `json:"metadata"`
	CreatedAt                time.Time           `json:"created_at"`
	UpdatedAt                time.Time           `json:"updated_at"`
	InputPreview             string              `json:"input_preview,omitempty"`
	InputPreviewHasMore      bool                `json:"input_preview_has_more"`
	TurnID                   *int64              `json:"turn_id,string"`
	OriginalThreadID         *string             `json:"original_thread_id"`
	OriginalTurnID           *string             `json:"original_turn_id"`
	IdentitySource           *string             `json:"identity_source"`
	ClientMessageID          *string             `json:"client_message_id"`
	ClientResponseID         *string             `json:"client_response_id"`
	PreviousResponseID       *string             `json:"previous_response_id"`
	RequestKind              *string             `json:"request_kind"`
	CallRole                 string              `json:"call_role"`
	WSConnectionID           *string             `json:"ws_connection_id"`
	WSTurnSequence           *int64              `json:"ws_turn_sequence"`
	AssociationState         string              `json:"association_state"`
	AssociationReason        *string             `json:"association_reason"`
	CompletionEvidence       string              `json:"completion_evidence"`
	ProtocolStopReason       *string             `json:"protocol_stop_reason"`
	DeliveryState            string              `json:"delivery_state"`
	ObservedPhases           []string            `json:"observed_phases"`
	DataVersion              int64               `json:"data_version"`
	AggregatedVersion        int64               `json:"aggregated_version"`
	DeletedAt                *time.Time          `json:"deleted_at"`
	PurgeAfter               *time.Time          `json:"purge_after"`
	Links                    []RequestRecordLink `json:"links,omitempty"`
}

// RequestContentPart 是有序的可见内容块，媒体类型不保存原件或URL。
type RequestContentPart struct {
	ID            int64          `json:"id,string"`
	RecordID      int64          `json:"record_id,string"`
	Direction     string         `json:"direction"`
	PartIndex     int            `json:"part_index"`
	ContentType   string         `json:"content_type"`
	TextContent   *string        `json:"text_content"`
	ObservedChars *int64         `json:"observed_chars"`
	ObservedBytes *int64         `json:"observed_bytes"`
	StoredChars   int64          `json:"stored_chars"`
	StoredBytes   int64          `json:"stored_bytes"`
	IsTruncated   bool           `json:"is_truncated"`
	Metadata      map[string]any `json:"metadata"`
	CreatedAt     time.Time      `json:"created_at"`
	TextOffset    int            `json:"text_offset"`
	TextComplete  bool           `json:"text_complete"`
	Sanitized     bool           `json:"-"`
	OutputPhase   *string        `json:"output_phase"`
}

type RequestContentListFilter struct {
	PageSize      int
	Page          int    `json:",omitempty"`
	Snapshot      string `json:",omitempty"`
	Cursor        string
	StartedAfter  *time.Time
	StartedBefore *time.Time
	UserID        *int64
	Model         string
	State         string
	Retention     string
	Search        string
	Association   string
	History       string
}

type RequestContentList struct {
	Items      []RequestRecord `json:"items"`
	NextCursor string          `json:"next_cursor"`
	HasMore    bool            `json:"has_more"`
	PageSize   int             `json:"page_size"`
	Page       int             `json:"page,omitempty"`
	Total      *int64          `json:"total,omitempty"`
	TotalPages *int64          `json:"total_pages,omitempty"`
	Snapshot   string          `json:"snapshot,omitempty"`
}

type RequestContentPage struct {
	Items      []RequestContentPart `json:"items"`
	NextCursor string               `json:"next_cursor"`
	HasMore    bool                 `json:"has_more"`
}

type RequestContentDetail struct {
	Record *RequestRecord      `json:"record"`
	Input  *RequestContentPage `json:"input"`
	Output *RequestContentPage `json:"output"`
}

type RequestContentFilterUser struct {
	ID   int64  `json:"id,string"`
	Name string `json:"name"`
}

type RequestContentFilters struct {
	Users  []RequestContentFilterUser `json:"users"`
	Models []string                   `json:"models"`
}

type RequestContentRetentionUpdate struct {
	Version   *int       `json:"version"`
	Mode      string     `json:"mode"`
	Days      *int       `json:"days"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// RequestContentRepository 将采集写入和管理员查询封装在独立表中。
type RequestContentRepository interface {
	GetConfig(context.Context) (RequestContentConfig, error)
	SetConfig(context.Context, RequestContentConfig) error
	Begin(context.Context, *RequestRecord, []RequestContentPart) (int64, error)
	Finish(context.Context, int64, *RequestRecord, []RequestContentPart) error
	List(context.Context, RequestContentListFilter) (*RequestContentList, error)
	Get(context.Context, int64) (*RequestRecord, error)
	Contents(context.Context, int64, string, string) (*RequestContentPage, error)
	Filters(context.Context) (*RequestContentFilters, error)
	UpdateRetention(context.Context, int64, int64, RequestContentRetentionUpdate) (*RequestRecord, error)
	Delete(context.Context, int64) error
	Cleanup(context.Context, int) (int64, error)
}
