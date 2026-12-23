package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestcontent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// captureIdentityCompatRecord 经过真实采集服务队列取得起止记录，验证白名单归一化后的实际存储参数。
func captureIdentityCompatRecord(t *testing.T, body string, headers http.Header) *contentCaptureTestRepository {
	t.Helper()
	repo := &contentCaptureTestRepository{enabled: true}
	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	c := contentTestContext(svc)
	if headers != nil {
		c.Request.Header = headers.Clone()
	}
	session := beginContentCapture(svc, c, contentTestKey(), "responses", []byte(body), "http", time.Now())
	if session == nil {
		t.Fatal("内容采集未建立")
	}
	session.observer.JSON([]byte(`{"id":"response-current","status":"completed","output":[]}`))
	session.finishLocked(false, false)
	svc.Stop()
	if len(repo.begins) != 1 || len(repo.finishes) != 1 || len(repo.inputs) != 1 {
		t.Fatalf("采集记录数量异常：begin=%d finish=%d input=%d", len(repo.begins), len(repo.finishes), len(repo.inputs))
	}
	return repo
}

// TestRequestContentQuestionReply 验证异步确认经过采集队列后只保留来源，不保存问答正文。
func TestRequestContentQuestionReply(t *testing.T) {
	reply := `<send_user_message_question_reply>[{"questionItemId":"[\"request_user_input_async\",\"call_confirm\",0]","question":"提交吗？","answer":"确认"}]</send_user_message_question_reply>`
	headers := make(http.Header)
	headers.Set("thread-id", "thread-current")
	headers.Set("x-codex-turn-metadata", `{"turn_id":"turn-current"}`)
	body := fmt.Sprintf(`{"input":[{"role":"user","id":"confirmation","content":[{"type":"input_text","text":%q}]}]}`, reply)
	repo := captureIdentityCompatRecord(t, body, headers)
	require.Empty(t, repo.inputs[0])
	for _, rec := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
		require.Equal(t, "continuation", rec.CallRole)
		require.Equal(t, "tool_continuation", rec.Metadata["input_state"])
		require.Equal(t, true, rec.Metadata["question_reply"])
		require.Nil(t, rec.ClientMessageID)
		require.Equal(t, "pending", rec.AssociationState)
		require.NotEmpty(t, rec.Links)
		link := rec.Links[0]
		require.Equal(t, "tool_call", link.RefKind)
		require.Equal(t, "consumed", link.RefRole)
		require.Equal(t, "call_confirm", link.RefValue)
		require.Equal(t, "thread", *link.ScopeKind)
		require.Equal(t, "thread-current", *link.ScopeValue)
	}
	headers.Del("x-codex-turn-metadata")
	unscoped := captureIdentityCompatRecord(t, body, headers)
	require.Equal(t, "conflict", unscoped.begins[0].AssociationState)
}

// TestRequestContentToolReferenceBudget 验证工具来源不完整时从采集开始就隔离，单纯输出超限不改变已有归属。
func TestRequestContentToolReferenceBudget(t *testing.T) {
	results := make([]string, 513)
	for i := range results {
		results[i] = fmt.Sprintf(`{"type":"function_call_output","call_id":"tool-%d","output":"private"}`, i)
	}
	for _, tc := range []struct {
		name, thread, kind string
		count              int
		reason             string
	}{
		{"within_budget", "shared", "turn", 511, ""},
		{"output_only_exceeds_budget", "shared", "turn", 512, ""},
		// 200 条工具引用含作用域占用 65,290 字节，追加响应 ID 后才超出 64 KiB。
		{"output_only_exceeds_bytes", strings.Repeat("x", 255), "turn", 200, ""},
		{"input_exceeds_count", "shared", "turn", 513, "link_limit"},
		{"input_exceeds_bytes", strings.Repeat("x", 240), "turn", 220, "link_limit"},
		{"auxiliary_tools", "shared", "subagent", 513, "link_limit"},
		{"compaction_tools", "shared", "compaction", 513, "link_limit"},
		{"identity_conflict", "shared", "turn", 513, "identity_conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"client_metadata":{"thread_id":%q,"request_kind":%q},"input":[%s]}`, tc.thread, tc.kind, strings.Join(results[:tc.count], ","))
			headers := make(http.Header)
			if tc.reason == "identity_conflict" {
				headers.Set("thread-id", "other-thread")
			}
			repo := captureIdentityCompatRecord(t, body, headers)
			require.Empty(t, repo.inputs[0])
			for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
				require.LessOrEqual(t, len(record.Links), 512)
				if tc.reason == "" {
					require.Equal(t, "pending", record.AssociationState)
					require.Nil(t, record.AssociationReason)
				} else {
					require.Equal(t, "conflict", record.AssociationState)
					require.NotNil(t, record.AssociationReason)
					require.Equal(t, tc.reason, *record.AssociationReason)
				}
			}
			if tc.reason == "" {
				require.Len(t, repo.begins[0].Links, tc.count)
			}
			if tc.name == "within_budget" {
				require.Nil(t, repo.finishes[0].CaptureIssueCode)
			} else {
				require.Equal(t, "partial", repo.finishes[0].CaptureState)
				require.NotNil(t, repo.finishes[0].CaptureIssueCode)
				require.Equal(t, "link_limit", *repo.finishes[0].CaptureIssueCode)
			}
		})
	}
}

// TestRequestContentLargeUserInput 验证大量用户消息触及扫描上限时仍保留独立提问。
func TestRequestContentLargeUserInput(t *testing.T) {
	body := `{"input":[` + strings.Repeat(`{"role":"user","content":"question"},`, 512) + `{"role":"user","content":"end"}]}`
	repo := captureIdentityCompatRecord(t, body, nil)
	require.NotEmpty(t, repo.inputs[0])
	for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
		require.Equal(t, "root", record.CallRole)
		require.Equal(t, "pending", record.AssociationState)
		require.Nil(t, record.AssociationReason)
	}
}

// TestRequestContentIdentityCompatAuxiliaryInput 验证压缩、记忆和预热不重复留存历史，子代理任务仍留存但保持辅助分类。
func TestRequestContentIdentityCompatAuxiliaryInput(t *testing.T) {
	tests := []struct {
		kind, wantText, wantState, wantRole string
	}{
		{"compaction", "", "assistant_continuation", "auxiliary"},
		{"memory", "", "assistant_continuation", "auxiliary"},
		{"prewarm", "", "assistant_continuation", "auxiliary"},
		{"subagent", "latest-input", "captured", "auxiliary"},
		{"turn", "latest-input", "captured", "root"},
	}
	for _, tc := range tests {
		t.Run(tc.kind, func(t *testing.T) {
			body := fmt.Sprintf(`{"client_metadata":{"thread_id":"thread-current","turn_id":"turn-current","request_kind":%q},"input":[{"role":"user","content":"older-input-secret"},{"role":"assistant","content":"older-answer-secret"},{"role":"user","content":"latest-input"}]}`, tc.kind)
			repo := captureIdentityCompatRecord(t, body, nil)
			if got := contentTestText(repo.inputs[0]); got != tc.wantText {
				t.Fatalf("输入正文=%q，期望=%q", got, tc.wantText)
			}
			if tc.wantText == "" && len(repo.inputs[0]) != 0 {
				t.Fatalf("辅助历史输入仍生成了内容块：%+v", repo.inputs[0])
			}
			for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
				if record.CallRole != tc.wantRole || record.RequestKind == nil || *record.RequestKind != tc.kind || record.Metadata["input_state"] != tc.wantState {
					t.Fatalf("辅助调用分类异常：role=%q kind=%v metadata=%v", record.CallRole, record.RequestKind, record.Metadata)
				}
				if _, exists := record.Metadata["input_issue"]; exists {
					t.Fatalf("合法辅助或普通请求被标记为输入异常：%v", record.Metadata)
				}
			}
		})
	}
}

// TestRequestContentIdentityCompatSubagentAuxiliaryKind 验证子代理标记不覆盖压缩、记忆和预热类型，普通子代理任务仍可采集。
func TestRequestContentIdentityCompatSubagentAuxiliaryKind(t *testing.T) {
	for _, kind := range []string{"compaction", "memory", "prewarm", "turn"} {
		t.Run(kind, func(t *testing.T) {
			headers := make(http.Header)
			headers.Set("x-openai-subagent", "worker")
			body := fmt.Sprintf(`{"client_metadata":{"thread_id":"child-thread","turn_id":"child-turn","request_kind":%q},"input":[{"role":"user","content":"historical-input"}]}`, kind)
			repo := captureIdentityCompatRecord(t, body, headers)
			wantKind, wantState, wantText := kind, "assistant_continuation", ""
			if kind == "turn" {
				wantKind, wantState, wantText = "subagent", "captured", "historical-input"
			}
			if got := contentTestText(repo.inputs[0]); got != wantText {
				t.Fatalf("子代理 %s 输入=%q，期望=%q", kind, got, wantText)
			}
			if wantText == "" && len(repo.inputs[0]) != 0 {
				t.Fatalf("子代理辅助历史仍生成内容块：%+v", repo.inputs[0])
			}
			for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
				if record.RequestKind == nil || *record.RequestKind != wantKind || record.CallRole != "auxiliary" || record.Metadata["input_state"] != wantState {
					t.Fatalf("子代理辅助类型被覆盖：kind=%v role=%q metadata=%v", record.RequestKind, record.CallRole, record.Metadata)
				}
			}
		})
	}
}

// TestRequestContentIdentityCompatInputIssue 验证受控原因经过采集和服务白名单后保留，原始未知内容不落库。
func TestRequestContentIdentityCompatInputIssue(t *testing.T) {
	tests := []struct {
		issue, body string
	}{
		{"invalid_json", `{"input":`},
		{"invalid_input_shape", `{"input":{"raw":"sensitive-secret"}}`},
		{"invalid_input_item", `{"input":["sensitive-secret"]}`},
		{"unknown_item_type", `{"input":[{"type":"sensitive-secret","text":"sensitive-secret"}]}`},
		{"invalid_message_content", `{"input":[{"role":"user","content":42}]}`},
		{"unsupported_content_part", `{"input":[{"role":"user","content":[{"type":"sensitive-secret","payload":"sensitive-secret"}]}]}`},
		{"input_reference_unavailable", `{"input":[{"type":"item_reference","id":"sensitive-secret"}]}`},
	}
	for _, tc := range tests {
		t.Run(tc.issue, func(t *testing.T) {
			repo := captureIdentityCompatRecord(t, tc.body, nil)
			for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
				if record.Metadata["input_issue"] != tc.issue {
					t.Fatalf("受控原因未保留：metadata=%v，期望=%q", record.Metadata, tc.issue)
				}
				encoded, err := json.Marshal(record.Metadata)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(encoded), "sensitive-secret") {
					t.Fatalf("原始未知内容进入诊断：%s", encoded)
				}
			}
			if len(repo.inputs[0]) != 0 {
				t.Fatalf("不可解析内容仍被保存：%+v", repo.inputs[0])
			}
		})
	}
}

// TestRequestContentIdentityCompatParentScope 验证父轮次引用使用父线程作用域，当前请求与响应仍使用子线程。
func TestRequestContentIdentityCompatParentScope(t *testing.T) {
	tests := []struct {
		name, body string
		headers    http.Header
	}{
		{"body", `{"client_metadata":{"thread_id":"child-thread","turn_id":"child-turn","parent_thread_id":"parent-thread","parent_turn_id":"parent-turn"},"previous_response_id":"previous-child-response","input":"worker-task"}`, nil},
		{"headers", `{"previous_response_id":"previous-child-response","input":"worker-task"}`, http.Header{"X-Codex-Turn-Metadata": {`{"thread_id":"child-thread","turn_id":"child-turn","parent_turn_id":"parent-turn"}`}, "X-Codex-Parent-Thread-Id": {"parent-thread"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := captureIdentityCompatRecord(t, tc.body, tc.headers)
			if got := contentTestText(repo.inputs[0]); got != "worker-task" {
				t.Fatalf("子代理任务内容丢失：%q", got)
			}
			for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
				if record.OriginalThreadID == nil || *record.OriginalThreadID != "child-thread" || record.OriginalTurnID == nil || *record.OriginalTurnID != "child-turn" || record.CallRole != "auxiliary" {
					t.Fatalf("子代理身份被父关系覆盖：thread=%v turn=%v role=%q", record.OriginalThreadID, record.OriginalTurnID, record.CallRole)
				}
				parentLinks := 0
				for _, link := range record.Links {
					wantScope := "child-thread"
					if link.RefKind == "parent_turn" {
						parentLinks++
						wantScope = "parent-thread"
						if link.RefRole != "consumed" || link.RefValue != "parent-turn" {
							t.Fatalf("父轮次引用错误：%+v", link)
						}
					}
					if link.ScopeKind == nil || *link.ScopeKind != "thread" || link.ScopeValue == nil || *link.ScopeValue != wantScope {
						t.Fatalf("引用作用域错误：%+v，期望=%q", link, wantScope)
					}
				}
				if parentLinks != 1 {
					t.Fatalf("父轮次引用数量=%d，期望=1", parentLinks)
				}
			}
		})
	}
}

// TestRequestContentIdentityCompatLargeMetadata 验证超过旧 4096 限制但未超过协议上限的头不会丢失，越界头仍被拒绝。
func TestRequestContentIdentityCompatLargeMetadata(t *testing.T) {
	for _, size := range []int{4097, requestcontent.MaxTurnMetadataBytes, requestcontent.MaxTurnMetadataBytes + 1} {
		t.Run(fmt.Sprintf("bytes_%d", size), func(t *testing.T) {
			base := `{"thread_id":"header-thread","turn_id":"header-turn","padding":""}`
			raw := strings.Replace(base, `"padding":""`, `"padding":"`+strings.Repeat("x", size-len(base))+`"`, 1)
			if len(raw) != size {
				t.Fatalf("测试数据长度=%d，期望=%d", len(raw), size)
			}
			headers := make(http.Header)
			headers.Set("x-codex-turn-metadata", raw)
			headers.Set("Authorization", "Bearer sensitive-secret")
			filtered := contentIdentityHeaders(headers)
			if filtered.Get("Authorization") != "" {
				t.Fatal("身份头白名单保留了鉴权值")
			}
			wantRetained := size <= requestcontent.MaxTurnMetadataBytes
			if got := filtered.Get("x-codex-turn-metadata"); (got == raw) != wantRetained || !wantRetained && got != "" {
				t.Fatalf("元数据头保留错误：原始=%d，保留=%d", size, len(got))
			}
			repo := captureIdentityCompatRecord(t, `{"input":"question"}`, headers)
			for _, record := range []service.RequestRecord{repo.begins[0], repo.finishes[0]} {
				if wantRetained {
					if record.OriginalThreadID == nil || *record.OriginalThreadID != "header-thread" || record.OriginalTurnID == nil || *record.OriginalTurnID != "header-turn" {
						t.Fatalf("合法大元数据头的身份丢失：thread=%v turn=%v", record.OriginalThreadID, record.OriginalTurnID)
					}
				} else if record.OriginalThreadID != nil || record.OriginalTurnID != nil {
					t.Fatalf("越界元数据头仍生成身份：thread=%v turn=%v", record.OriginalThreadID, record.OriginalTurnID)
				}
			}
		})
	}
}

// TestRequestContentIdentityCompatScopeConflict 验证同一引用的不同父线程不会静默去重，同作用域重试仍可幂等处理。
func TestRequestContentIdentityCompatScopeConflict(t *testing.T) {
	for _, separate := range []bool{false, true} {
		for _, conflict := range []bool{false, true} {
			t.Run(fmt.Sprintf("separate_%t_conflict_%t", separate, conflict), func(t *testing.T) {
				record := service.RequestRecord{OriginalThreadID: contentString("child-thread", 255)}
				first := requestcontent.Reference{Kind: "parent_turn", Role: "consumed", Value: "same-turn", ScopeKind: "thread", ScopeValue: "first-parent"}
				second := first
				if conflict {
					second.ScopeValue = "second-parent"
				}
				if separate {
					if !appendContentReferences(&record, []requestcontent.Reference{first}) || !appendContentReferences(&record, []requestcontent.Reference{second}) {
						t.Fatal("少量引用意外超出预算")
					}
				} else if !appendContentReferences(&record, []requestcontent.Reference{first, second}) {
					t.Fatal("少量引用意外超出预算")
				}
				if len(record.Links) != 1 || record.Links[0].ScopeValue == nil || *record.Links[0].ScopeValue != "first-parent" {
					t.Fatalf("引用去重或原作用域保存错误：%+v", record.Links)
				}
				if conflict {
					if record.AssociationState != "conflict" || record.AssociationReason == nil || *record.AssociationReason != "identity_conflict" {
						t.Fatalf("作用域冲突未隔离：state=%q reason=%v", record.AssociationState, record.AssociationReason)
					}
				} else if record.AssociationState == "conflict" || record.AssociationReason != nil {
					t.Fatalf("同作用域重试误报冲突：state=%q reason=%v", record.AssociationState, record.AssociationReason)
				}
			})
		}
	}
}
