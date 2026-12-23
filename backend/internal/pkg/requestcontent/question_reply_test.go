package requestcontent

import (
	"fmt"
	"strings"
	"testing"
)

const (
	questionReplyItem = `{"questionItemId":"[\"request_user_input_async\",\"call_abc\",0]","question":"是否提交？","answer":"确认提交"}`
	questionReplyText = "<send_user_message_question_reply>\n[" + questionReplyItem + "]\n</send_user_message_question_reply>"
)

// questionReplyBody 按客户端实际消息结构保留线程、轮次及消息标识，便于验证回执不会成为新提问。
func questionReplyBody(items ...string) []byte {
	return []byte(`{"client_metadata":{"thread_id":"thread-1","turn_id":"turn-1"},"input":[` + strings.Join(items, ",") + `]}`)
}

// TestQuestionReplyContinuation 验证回复只留下当前批次的工具引用，多个问题共用的调用只计一次。
func TestQuestionReplyContinuation(t *testing.T) {
	second := strings.Replace(questionReplyItem, `,0]`, `,1]`, 1)
	other := strings.Replace(questionReplyItem, "call_abc", "call_other", 1)
	multiple := strings.Replace(questionReplyText, questionReplyItem, strings.Join([]string{questionReplyItem, second, other}, ","), 1)
	user := `{"role":"user","id":"msg-reply","content":%q}`
	part := `{"type":"message","role":"user","id":"msg-reply","content":[{"type":"input_text","text":%q}]}`
	reply := fmt.Sprintf(user, questionReplyText)
	for _, tc := range []struct {
		name  string
		body  []byte
		calls []string
	}{
		{"string", questionReplyBody(reply), []string{"call_abc"}},
		{"input_text", questionReplyBody(fmt.Sprintf(part, " \n"+questionReplyText+"\t ")), []string{"call_abc"}},
		{"multiple", questionReplyBody(fmt.Sprintf(part, multiple)), []string{"call_abc", "call_other"}},
		{"adjacent_tools", questionReplyBody(
			`{"type":"function_call_output","call_id":"call_before","output":"旧工具结果"}`,
			reply,
			`{"type":"custom_tool_call_output","call_id":"call_after","output":"新工具结果"}`,
		), []string{"call_before", "call_abc", "call_after"}},
		{"history_boundary", questionReplyBody(
			fmt.Sprintf(user, strings.Replace(questionReplyText, "call_abc", "call_old", 1)),
			`{"type":"function_call_output","call_id":"call_history","output":"历史工具结果"}`,
			`{"role":"assistant","content":[]}`,
			`{"type":"function_call_output","call_id":"call_current","output":"当前工具结果"}`,
			reply,
			`{"role":"developer","content":"指令"}`,
		), []string{"call_current", "call_abc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := Input("responses", tc.body, 4096)
			if request.InputState != "tool_continuation" || request.InputIssue != "" || len(request.Content.Parts()) != 0 {
				t.Fatalf("回执被保存为正文或误判输入，状态=%q 原因=%q", request.InputState, request.InputIssue)
			}
			identity := ExtractIdentity("responses", tc.body, nil, true)
			if identity.ThreadID != "thread-1" || identity.TurnID != "turn-1" || identity.MessageID != "" || identity.Conflict || identity.ReferenceIssue != "" {
				t.Fatalf("回执身份异常，%+v", identity)
			}
			want := make(map[string]bool)
			for _, call := range tc.calls {
				want[call] = true
			}
			for _, ref := range identity.References {
				if ref.Kind != "tool_call" || ref.Role != "consumed" || !want[ref.Value] {
					t.Fatalf("工具引用错误或重复，%+v", ref)
				}
				delete(want, ref.Value)
			}
			if len(want) != 0 {
				t.Fatalf("遗漏工具引用，%v", want)
			}
		})
	}
}

// TestQuestionReplyRejectsLookalikes 验证近似、残缺或混杂普通文本的回执仍按完整用户消息采集。
func TestQuestionReplyRejectsLookalikes(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"ordinary", "确认提交"},
		{"quoted", "请解释 " + questionReplyText},
		{"trailing_text", questionReplyText + " 另外请推送"},
		{"missing_end", strings.TrimSuffix(questionReplyText, "</send_user_message_question_reply>")},
		{"invalid_json", strings.Replace(questionReplyText, questionReplyItem, "{", 1)},
		{"empty_array", strings.Replace(questionReplyText, questionReplyItem, "", 1)},
		{"wrong_tool", strings.Replace(questionReplyText, "request_user_input_async", "another_tool", 1)},
		{"missing_call", strings.Replace(questionReplyText, "call_abc", "", 1)},
		{"invalid_index", strings.Replace(questionReplyText, `,0]`, `,-1]`, 1)},
		{"wrong_id_type", strings.Replace(questionReplyText, `"[\"request_user_input_async\",\"call_abc\",0]"`, `["request_user_input_async","call_abc",0]`, 1)},
		{"missing_question", strings.Replace(questionReplyText, `"question":"是否提交？",`, "", 1)},
		{"wrong_answer_type", strings.Replace(questionReplyText, `"确认提交"`, "true", 1)},
		{"invalid_second_item", strings.Replace(questionReplyText, questionReplyItem, questionReplyItem+",{}", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := questionReplyBody(fmt.Sprintf(`{"role":"user","id":"msg-user","content":%q}`, tc.text))
			request := Input("responses", body, 4096)
			identity := ExtractIdentity("responses", body, nil, true)
			if request.InputState != "captured" || joined(request.Content.Parts()) != tc.text || identity.MessageID != "msg-user" || len(identity.References) != 0 {
				t.Fatalf("普通用户消息被错误识别为回执，状态=%q 身份=%+v", request.InputState, identity)
			}
		})
	}
}

// TestQuestionReplyMessageBoundary 验证混合输入、后续新提问和其他协议中的同名文本不会消费工具调用。
func TestQuestionReplyMessageBoundary(t *testing.T) {
	reply := fmt.Sprintf(`{"role":"user","content":%q}`, questionReplyText)
	for _, tc := range []struct {
		name, protocol string
		body           []byte
		text           string
	}{
		{"mixed_parts", "responses", questionReplyBody(fmt.Sprintf(
			`{"role":"user","content":[{"type":"input_text","text":%q},{"type":"input_text","text":"请解释"}]}`, questionReplyText,
		)), questionReplyText + "请解释"},
		{"new_question", "responses", questionReplyBody(reply, `{"role":"user","content":"新的问题"}`), "新的问题"},
		{"chat", "chat_completions", []byte(fmt.Sprintf(`{"client_metadata":{"thread_id":"thread-1","turn_id":"turn-1"},"messages":[%s]}`, reply)), questionReplyText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := Input(tc.protocol, tc.body, 4096)
			identity := ExtractIdentity(tc.protocol, tc.body, nil, true)
			if request.InputState != "captured" || joined(request.Content.Parts()) != tc.text || len(identity.References) != 0 {
				t.Fatalf("用户消息边界识别错误，状态=%q 引用=%+v", request.InputState, identity.References)
			}
		})
	}
}
