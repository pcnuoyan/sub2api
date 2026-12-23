package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestcontent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type captureIdentityOptions struct {
	headers      http.Header
	firstFrame   bool
	connectionID string
	sequence     int64
}

// contentIdentityHeaders 仅复制归组所需的白名单头，避免为长连接额外保留鉴权信息。
func contentIdentityHeaders(headers http.Header) http.Header {
	out := make(http.Header)
	for _, name := range []string{"thread-id", "x-codex-turn-metadata", "x-codex-parent-thread-id", "session-id", "session_id", "x-openai-subagent"} {
		limit := 4096
		if name == "x-codex-turn-metadata" {
			limit = requestcontent.MaxTurnMetadataBytes
		}
		if value := headers.Get(name); value != "" && len(value) <= limit {
			out.Set(name, value)
		}
	}
	return out
}

// applyContentIdentity 保存原始请求身份，并返回提取或补全作用域时发生的引用采集异常。
func applyContentIdentity(record *service.RequestRecord, identity requestcontent.Identity, inputState string, options captureIdentityOptions) string {
	record.SchemaVersion = 2
	record.OriginalThreadID = contentString(identity.ThreadID, 255)
	record.OriginalTurnID = contentString(identity.TurnID, 255)
	record.IdentitySource = contentString(identity.Source, 32)
	record.ClientMessageID = contentString(identity.MessageID, 255)
	record.PreviousResponseID = contentString(identity.PreviousResponseID, 255)
	record.RequestKind = contentString(identity.RequestKind, 32)
	record.SessionID = contentString(identity.SessionID, 255)
	record.SessionSource = contentString(identity.SessionSource, 32)
	record.WSConnectionID = contentString(options.connectionID, 255)
	if options.sequence > 0 {
		sequence := options.sequence
		record.WSTurnSequence = &sequence
	}
	record.CallRole = "continuation"
	if inputState == "captured" {
		record.CallRole = "root"
	}
	if identity.RequestKind != "" && identity.RequestKind != "turn" {
		record.CallRole = "auxiliary"
	}
	record.CompletionEvidence = "none"
	record.DeliveryState = "unknown"
	if identity.Conflict {
		record.AssociationState = "conflict"
		record.AssociationReason = contentString("identity_conflict", 64)
	}
	if !appendContentReferences(record, identity.References) {
		identity.ReferenceIssue = "link_limit"
	}
	// 工具结果可能属于不同提问，截断后的来源不能作为归组证据。必须在 Begin 前隔离，
	// 避免响应结束前就被后台挂入某一提问。用户输入块超限不影响独立提问的归属。
	if inputState == "tool_continuation" && identity.ReferenceIssue == "link_limit" && record.AssociationState != "conflict" {
		record.AssociationState = "conflict"
		record.AssociationReason = contentString("link_limit", 64)
	}
	return identity.ReferenceIssue
}

// appendContentReferences 在输入与输出之间共用引用预算，只保存客户端命名空间的引用。
func appendContentReferences(record *service.RequestRecord, references []requestcontent.Reference) bool {
	used := 0
	seen := make(map[string]service.RequestRecordLink, len(record.Links))
	for _, link := range record.Links {
		key := link.RefKind + ":" + link.RefRole + ":" + link.RefValue
		seen[key] = link
		used += contentReferenceBytes(link)
	}
	for _, ref := range references {
		key := ref.Kind + ":" + ref.Role + ":" + ref.Value
		link := service.RequestRecordLink{RefKind: ref.Kind, RefRole: ref.Role, RefNamespace: "client", RefValue: ref.Value, RelationState: "pending"}
		if ref.Kind == "parent_turn" {
			if ref.Role != "consumed" || ref.ScopeKind != "thread" || requestcontent.OpaqueID(ref.ScopeValue) == "" {
				continue
			}
			link.ScopeKind = contentString("thread", 32)
			link.ScopeValue = contentString(ref.ScopeValue, 255)
		} else if record.OriginalThreadID != nil {
			link.ScopeKind = contentString("thread", 32)
			link.ScopeValue = record.OriginalThreadID
		} else if record.WSConnectionID != nil {
			link.ScopeKind = contentString("connection", 32)
			link.ScopeValue = record.WSConnectionID
		} else if ref.Kind == "tool_call" {
			responseID := record.PreviousResponseID
			if ref.Role == "produced" {
				responseID = record.ClientResponseID
			}
			if responseID != nil {
				link.ScopeKind = contentString("response", 32)
				link.ScopeValue = responseID
			}
		}
		if previous, exists := seen[key]; exists {
			// 数据库的引用唯一键不含 scope；冲突时显式隔离，不能静默选择父线程。
			if !sameContentReferenceScope(previous, link) {
				record.AssociationState = "conflict"
				record.AssociationReason = contentString("identity_conflict", 64)
			}
			continue
		}
		size := contentReferenceBytes(link)
		if len(record.Links) >= 512 || used+size > 64<<10 {
			return false
		}
		record.Links = append(record.Links, link)
		seen[key] = link
		used += size
	}
	return true
}

// contentReferenceBytes 与服务层 normalizeTurnCapture 的预算一致，避免输出引用挤占输入来源的额度。
func contentReferenceBytes(link service.RequestRecordLink) int {
	size := len(link.RefValue) + 64
	if link.ScopeValue != nil {
		size += len(*link.ScopeValue)
	}
	return size
}

func sameContentReferenceScope(a, b service.RequestRecordLink) bool {
	return (a.ScopeKind == nil && b.ScopeKind == nil || a.ScopeKind != nil && b.ScopeKind != nil && *a.ScopeKind == *b.ScopeKind) &&
		(a.ScopeValue == nil && b.ScopeValue == nil || a.ScopeValue != nil && b.ScopeValue != nil && *a.ScopeValue == *b.ScopeValue)
}
