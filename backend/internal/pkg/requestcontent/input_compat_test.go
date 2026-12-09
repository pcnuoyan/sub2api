package requestcontent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestInputCodexControlItems 验证协议控制、代理和工具搜索项目不会误报未知输入或回溯历史提问。
func TestInputCodexControlItems(t *testing.T) {
	tests := []struct {
		name, tail, state, text string
	}{
		{"tool_search", `{"type":"tool_search_output","call_id":"search-1","tools":[{"description":"tool-secret"}]}`, "tool_continuation", ""},
		{"agent_message", `{"type":"agent_message","author":"worker","recipient":"main","content":[{"type":"input_text","text":"agent-secret"}]}`, "assistant_continuation", ""},
		{"compaction", `{"type":"compaction","encrypted_content":"compaction-secret"}`, "assistant_continuation", ""},
		{"context_compaction", `{"type":"context_compaction","encrypted_content":"compaction-secret"}`, "assistant_continuation", ""},
		{"compaction_summary", `{"type":"compaction_summary","encrypted_content":"compaction-secret"}`, "assistant_continuation", ""},
		{"mcp_list", `{"type":"mcp_list_tools","tools":[{"description":"tool-secret"}]}`, "assistant_continuation", ""},
		{"mcp_approval", `{"type":"mcp_approval_request","arguments":"tool-secret"}`, "assistant_continuation", ""},
		{"configuration", `{"type":"configuration_update","reasoning":{"effort":"high"}}`, "assistant_continuation", ""},
		{"additional_tools", `{"type":"additional_tools","role":"developer","tools":[{"description":"instruction-secret"}]}`, "assistant_continuation", ""},
		{"new_user_after_configuration", `{"type":"configuration_update","reasoning":{"effort":"high"}},{"role":"user","content":"current"}`, "captured", "current"},
		{"new_user_after_tools", `{"type":"additional_tools","role":"developer","tools":[{"description":"instruction-secret"}]},{"role":"user","content":"current"}`, "captured", "current"},
		{"new_user_after_agent", `{"type":"agent_message","author":"worker","recipient":"main","content":[{"type":"input_text","text":"agent-secret"}]},{"role":"user","content":"current"}`, "captured", "current"},
		{"new_user_after_search", `{"type":"tool_search_output","call_id":"search-1","tools":[]},{"role":"user","content":"current"}`, "captured", "current"},
		{"unknown_boundary", `{"type":"unknown-control-secret","text":"payload-secret"}`, "unsupported", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"input":[{"role":"user","content":"history-secret"},%s]}`, tc.tail)
			request := Input("responses", []byte(body), 1024)
			if request.InputState != tc.state || joined(request.Content.Parts()) != tc.text {
				t.Fatalf("state=%q text=%q, want state=%q text=%q", request.InputState, joined(request.Content.Parts()), tc.state, tc.text)
			}
			parts, err := json.Marshal(request.Content.Parts())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(parts), "secret") {
				t.Fatal("控制项目、代理、工具或历史正文被保存")
			}
		})
	}
}

// TestInputMessageLevelInternalPhases 验证消息层的内部阶段也能阻止思考正文进入输入记录。
func TestInputMessageLevelInternalPhases(t *testing.T) {
	for _, marker := range []string{`"phase":"analysis"`, `"channel":"analysis"`, `"phase":"commentary"`, `"thought":true`} {
		for _, content := range []string{`"internal-secret"`, `[{"type":"input_text","text":"internal-secret"}]`} {
			body := fmt.Sprintf(`{"input":[{"role":"user","content":"history-secret"},{"role":"user",%s,"content":%s}]}`, marker, content)
			request := Input("responses", []byte(body), 1024)
			if request.InputState != "assistant_continuation" || len(request.Content.Parts()) != 0 {
				t.Fatalf("消息层内部内容被误采集：state=%q parts=%+v", request.InputState, request.Content.Parts())
			}
		}
	}
}

// TestInputToolSearchReferences 验证工具搜索只保留当前尾部调用标识，不采集工具描述或历史调用。
func TestInputToolSearchReferences(t *testing.T) {
	body := []byte(`{"input":[{"type":"tool_search_output","call_id":"old-search","tools":[]},{"role":"user","content":"current"},{"type":"tool_search_output","call_id":"current-search","tools":[{"description":"tool-secret"}]}]}`)
	identity := ExtractIdentity("responses", body, nil, true)
	if len(identity.References) != 1 || identity.References[0].Kind != "tool_call" || identity.References[0].Role != "consumed" || identity.References[0].Value != "current-search" {
		t.Fatalf("工具搜索引用=%+v", identity.References)
	}
	request := Input("responses", body, 1024)
	if request.InputState != "tool_continuation" || len(request.Content.Parts()) != 0 {
		t.Fatalf("工具搜索状态=%q parts=%+v", request.InputState, request.Content.Parts())
	}
}

// TestInputIssueUsesControlledReasons 验证未采集原因可以排查，同时未知协议值和引用内容不会进入诊断。
func TestInputIssueUsesControlledReasons(t *testing.T) {
	tests := []struct {
		name, body, state, issue string
	}{
		{"invalid_json", `{"input":`, "parse_error", "invalid_json"},
		{"input_shape", `{"input":{"payload":"private-secret"}}`, "unsupported", "invalid_input_shape"},
		{"input_item", `{"input":["private-secret"]}`, "unsupported", "invalid_input_item"},
		{"unknown_type", `{"input":[{"type":"private-secret","text":"private-secret"}]}`, "unsupported", "unknown_item_type"},
		{"content_shape", `{"input":[{"role":"user","content":42}]}`, "unsupported", "invalid_message_content"},
		{"unknown_part", `{"input":[{"role":"user","content":[{"type":"private-secret","payload":"private-secret"}]}]}`, "unsupported", "unsupported_content_part"},
		{"opaque_reference", `{"input":[{"type":"item_reference","id":"private-secret"}]}`, "unsupported", "input_reference_unavailable"},
		{"ordinary_input", `{"input":[{"role":"user","content":"current"}]}`, "captured", ""},
		{"tool_input", `{"input":[{"type":"tool_search_output","call_id":"search-1","tools":[]}]}`, "tool_continuation", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := Input("responses", []byte(tc.body), 1024)
			if request.InputState != tc.state || request.InputIssue != tc.issue {
				t.Fatalf("state=%q issue=%q, want state=%q issue=%q", request.InputState, request.InputIssue, tc.state, tc.issue)
			}
			metadata, err := json.Marshal(map[string]any{"state": request.InputState, "issue": request.InputIssue, "parts": request.Content.Parts()})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(metadata), "private-secret") {
				t.Fatal("未知输入原值进入受控诊断或内容记录")
			}
		})
	}
}
