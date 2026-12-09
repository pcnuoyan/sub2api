package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRequestTurnCaptureRejectsIdentityCollision 验证关联身份不会因截断或UTF8修复产生碰撞。
func TestRequestTurnCaptureRejectsIdentityCollision(t *testing.T) {
	for _, invalid := range []string{strings.Repeat("x", 256), "thread\x00secret", string([]byte{'t', 0xff})} {
		record := cloneContentRecord(RequestRecord{OriginalThreadID: &invalid, Metadata: map[string]any{"input_state": "captured"}})
		require.Nil(t, record.OriginalThreadID)
		require.Equal(t, "conflict", record.AssociationState)
		require.Equal(t, "identity_invalid", *record.AssociationReason)
	}
}

// TestRequestTurnCapturePreservesWhitelistedEvidence 验证归组事实经过队列复制后仍完整且未知元数据不透传。
func TestRequestTurnCapturePreservesWhitelistedEvidence(t *testing.T) {
	thread, kind, source, stop, scope := "thread-a", "turn", "client_metadata", "completed", "thread"
	r := RequestRecord{OriginalThreadID: &thread, RequestKind: &kind, IdentitySource: &source, ProtocolStopReason: &stop, CompletionEvidence: "final_phase", DeliveryState: "written", ObservedPhases: []string{"commentary", "final_answer", "secret"}, Links: []RequestRecordLink{{RefKind: "tool_call", RefRole: "produced", RefNamespace: "client", RefValue: "call-a", ScopeKind: &scope, ScopeValue: &thread}}, Metadata: map[string]any{"input_state": "captured", "body": "secret"}}
	out := cloneContentRecord(r)
	thread = "mutated"
	require.Equal(t, "thread-a", *out.OriginalThreadID)
	require.Equal(t, "thread-a", *out.Links[0].ScopeValue)
	require.Equal(t, []string{"commentary", "final_answer"}, out.ObservedPhases)
	require.Equal(t, "final_phase", out.CompletionEvidence)
	require.Equal(t, "written", out.DeliveryState)
	require.NotContains(t, out.Metadata, "body")
}

// TestRequestTurnCaptureBoundsReferences 验证引用预算不会随工具数量无限增长。
func TestRequestTurnCaptureBoundsReferences(t *testing.T) {
	r := RequestRecord{}
	for i := 0; i < 600; i++ {
		r.Links = append(r.Links, RequestRecordLink{RefKind: "tool_call", RefRole: "produced", RefNamespace: "client", RefValue: "call"})
	}
	out := cloneContentRecord(r)
	require.LessOrEqual(t, len(out.Links), 512)
	require.Equal(t, "conflict", out.AssociationState)
	require.Equal(t, "link_limit", *out.AssociationReason)
}

// TestRequestTurnDisabledModuleStopsAllWorkers 验证兼容回滚开关阻止采集、清理、配置及保留写入。
func TestRequestTurnDisabledModuleStopsAllWorkers(t *testing.T) {
	t.Setenv("REQUEST_CONTENT_MODULE_DISABLED", "1")
	config := DefaultRequestContentConfig()
	config.Enabled = true
	repo := &requestContentTestRepo{config: config}
	svc := NewRequestContentService(repo)
	defer svc.Stop()
	require.False(t, svc.SnapshotConfig().Enabled)
	require.Nil(t, svc.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 1}, nil))
	svc.cleanupExpired()
	require.Zero(t, repo.cleanupCalls)
	require.ErrorIs(t, svc.SetConfig(context.Background(), config), ErrRequestContentUnavailable)
	_, err := svc.UpdateRetention(context.Background(), 1, 1, RequestContentRetentionUpdate{})
	require.ErrorIs(t, err, ErrRequestContentUnavailable)
	require.ErrorIs(t, svc.Delete(context.Background(), 1), ErrRequestContentUnavailable)
	svc.Stop()
	select {
	case <-svc.aggregateDone:
	default:
		t.Fatal("归组worker未停止")
	}
}

// TestRequestTurnOutputPhaseFiltering 验证过程阶段即使误传入服务层也不会成为正文。
func TestRequestTurnOutputPhaseFiltering(t *testing.T) {
	text, final, commentary := "可见内容", "final_answer", "commentary"
	parts, _, _ := normalizeContentParts([]RequestContentPart{{ContentType: "text", TextContent: &text, OutputPhase: &commentary}, {ContentType: "text", TextContent: &text, OutputPhase: &final}}, "output", 1024)
	require.Len(t, parts, 1)
	require.Equal(t, "final_answer", *parts[0].OutputPhase)
}
