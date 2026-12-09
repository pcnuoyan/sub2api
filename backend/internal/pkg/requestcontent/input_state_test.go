package requestcontent

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestInputStateAndSupportedMessageShapes 覆盖桥接支持的输入格式和轮次边界，避免空采集与历史重复保存。
func TestInputStateAndSupportedMessageShapes(t *testing.T) {
	tests := []struct {
		name, protocol, body, state, text string
	}{
		{"trailing_instructions", "responses", `{"input":[{"role":"user","content":"history-secret"},{"role":"assistant","content":"old"},{"role":"user","content":"current"},{"role":"developer","content":"system-secret"},{"role":"system","content":"system-secret"},{"type":"compaction_trigger"}]}`, "captured", "current"},
		{"interspersed_instructions", "responses", `{"input":[{"role":"assistant","content":"old"},{"role":"user","content":"one"},{"role":"developer","content":"system-secret"},{"role":"user","content":"two"}]}`, "captured", "onetwo"},
		{"content_object", "responses", `{"input":[{"role":"user","content":{"type":"input_text","text":"current"}}]}`, "captured", "current"},
		{"untyped_object", "responses", `{"input":[{"role":"user","content":{"text":"current"}}]}`, "captured", "current"},
		{"untyped_array", "responses", `{"input":[{"content":[{"text":"current"}]}]}`, "captured", "current"},
		{"direct_untyped_text", "responses", `{"input":[{"text":"current"}]}`, "captured", "current"},
		{"tool_then_instructions", "responses", `{"input":[{"role":"user","content":"history-secret"},{"type":"function_call_output","output":"tool-secret"},{"role":"developer","content":"system-secret"},{"type":"compaction_trigger"}]}`, "tool_continuation", ""},
		{"assistant_then_instructions", "responses", `{"input":[{"role":"user","content":"history-secret"},{"role":"assistant","content":"assistant-secret"},{"role":"system","content":"system-secret"}]}`, "assistant_continuation", ""},
		{"reasoning_barrier", "responses", `{"input":[{"role":"user","content":"history-secret"},{"type":"reasoning","summary":[{"text":"reasoning-secret"}]},{"type":"compaction_trigger"}]}`, "assistant_continuation", ""},
		{"unknown_barrier", "responses", `{"input":[{"role":"user","content":"history-secret"},{"type":"unknown-control","text":"secret"},{"type":"compaction_trigger"}]}`, "unsupported", ""},
		{"tool_then_new_user", "responses", `{"input":[{"role":"user","content":"history-secret"},{"type":"function_call_output","output":"tool-secret"},{"role":"user","content":"current"},{"role":"developer","content":"system-secret"}]}`, "captured", "current"},
		{"chat_trailing_system", "chat_completions", `{"messages":[{"role":"user","content":"current"},{"role":"system","content":"system-secret"}]}`, "captured", "current"},
		{"chat_tool_tail", "chat_completions", `{"messages":[{"role":"user","content":"history-secret"},{"role":"tool","content":"tool-secret"},{"role":"system","content":"system-secret"}]}`, "tool_continuation", ""},
		{"messages_tool_only", "messages", `{"messages":[{"role":"user","content":"history-secret"},{"role":"user","content":[{"type":"tool_result","content":"tool-secret"}]}]}`, "tool_continuation", ""},
		{"messages_tool_and_text", "messages", `{"messages":[{"role":"assistant","content":"old"},{"role":"user","content":[{"type":"tool_result","content":"tool-secret"},{"type":"text","text":"current"}]}]}`, "captured", "current"},
		{"gemini_tool_only", "gemini", `{"contents":[{"role":"user","parts":[{"text":"history-secret"}]},{"role":"user","parts":[{"functionResponse":{"response":{"value":"tool-secret"}}}]}]}`, "tool_continuation", ""},
		{"tool_block_is_history_barrier", "messages", `{"messages":[{"role":"user","content":"history-secret"},{"role":"user","content":[{"type":"tool_result","content":"tool-secret"}]},{"role":"user","content":"current"}]}`, "captured", "current"},
		{"empty_text", "responses", `{"input":""}`, "empty", ""},
		{"missing_input", "responses", `{}`, "empty", ""},
		{"empty_content", "responses", `{"input":[{"role":"user","content":[]}]}`, "empty", ""},
		{"unknown_part", "responses", `{"input":[{"role":"user","content":{"type":"opaque","payload":"secret"}}]}`, "unsupported", ""},
		{"numeric_content", "responses", `{"input":[{"role":"user","content":42}]}`, "unsupported", ""},
		{"invalid_item", "responses", `{"input":["secret"]}`, "unsupported", ""},
		{"invalid_input_shape", "responses", `{"input":{"secret":"value"}}`, "unsupported", ""},
		{"invalid_json", "responses", `{"input":`, "parse_error", ""},
		{"analysis_not_saved", "responses", `{"input":[{"role":"user","content":[{"text":"thinking-secret","channel":"analysis"},{"text":"current"}]}]}`, "captured", "current"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := Input(tc.protocol, []byte(tc.body), 1024)
			if request.InputState != tc.state || joined(request.Content.Parts()) != tc.text {
				t.Fatalf("got state=%s text=%q, want state=%s text=%q", request.InputState, joined(request.Content.Parts()), tc.state, tc.text)
			}
			stored, _ := json.Marshal(request.Content.Parts())
			if strings.Contains(string(stored), "secret") {
				t.Fatal("history, instruction, tool result or thought entered stored parts")
			}
		})
	}
}

// TestOutputStateDistinguishesToolOnlyReplies 验证合法工具输出与空回复、未完成、解析异常分别标记。
func TestOutputStateDistinguishesToolOnlyReplies(t *testing.T) {
	tests := []struct {
		name, protocol, body, state string
	}{
		{"responses_tool", "responses", `{"status":"completed","output":[{"type":"function_call","arguments":"tool-secret"}]}`, "tool_only"},
		{"chat_tool", "chat_completions", `{"choices":[{"message":{"content":null,"tool_calls":[{"function":{"arguments":"tool-secret"}}]}}]}`, "tool_only"},
		{"messages_tool", "messages", `{"content":[{"type":"tool_use","input":{"value":"tool-secret"}}]}`, "tool_only"},
		{"gemini_tool", "gemini", `{"candidates":[{"content":{"parts":[{"functionCall":{"args":{"value":"tool-secret"}}}]},"finishReason":"STOP"}]}`, "tool_only"},
		{"empty_completed", "responses", `{"status":"completed","output":[]}`, "no_visible_output"},
		{"empty_chat_tools", "chat_completions", `{"choices":[{"message":{"content":null,"tool_calls":[],"function_call":null}}]}`, "no_visible_output"},
		{"reasoning_only", "responses", `{"status":"completed","output":[{"type":"reasoning","summary":[{"text":"reasoning-secret"}]}]}`, "no_visible_output"},
		{"partial_empty", "responses", `{"status":"incomplete","output":[]}`, "incomplete"},
		{"invalid_json", "responses", `{`, "parse_error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			observer := NewObserver(tc.protocol, 1024)
			observer.JSON([]byte(tc.body))
			if observer.OutputState() != tc.state || len(observer.Content.Parts()) != 0 {
				t.Fatalf("state=%s parts=%+v", observer.OutputState(), observer.Content.Parts())
			}
		})
	}
	observer := NewObserver("responses", 1024)
	observer.Event([]byte(`{"type":"response.output_item.added","item":{"type":"function_call","arguments":"secret"}}`))
	observer.Event([]byte(`{"type":"response.completed","response":{"output":[]}}`))
	if observer.OutputState() != "tool_only" || len(observer.Content.Parts()) != 0 {
		t.Fatal("streamed tool-only reply was misclassified or its payload was saved")
	}
	observer.Event([]byte(`{"type":"response.output_text.delta","output_index":1,"delta":"visible"}`))
	if observer.OutputState() != "captured" {
		t.Fatal("visible reply did not override tool-only metadata")
	}
}
