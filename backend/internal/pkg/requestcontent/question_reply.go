package requestcontent

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

var questionCallID = regexp.MustCompile(`^call_[A-Za-z0-9_-]{1,250}$`)

// classifyInputItem 让正文和身份提取共用消息边界。只有独立的 Codex 异步问答回执
// 属于工具续轮，引用示例、混合正文和其他协议沿用原有用户输入规则。
func classifyInputItem(item gjson.Result, protocol string) (string, []string) {
	kind := inputItemKind(item, protocol)
	if protocol != "responses" || kind != "user" || item.Get("role").String() != "user" {
		return kind, nil
	}
	if typ := item.Get("type").String(); typ != "" && typ != "message" {
		return kind, nil
	}
	content := item.Get("content")
	if content.IsArray() {
		if content.Get("#").Int() != 1 {
			return kind, nil
		}
		content = content.Get("0")
	}
	if content.IsObject() {
		if typ := content.Get("type").String(); typ != "input_text" && typ != "text" {
			return kind, nil
		}
		if content.Get("thought").Bool() || excludedPhase(content.Get("phase").String()) || excludedPhase(content.Get("channel").String()) {
			return kind, nil
		}
		content = content.Get("text")
	}
	if content.Type == gjson.String {
		if ids := questionReplyCalls(content.String()); len(ids) > 0 {
			return "tool_continuation", ids
		}
	}
	return kind, nil
}

// questionReplyCalls 只返回结构化 questionItemId 中的工具标识，不从问答文字推测来源。
// 同一批次可含多个问题，任何一项不完整都保留原消息，去重和引用上限由 referenceSet 处理。
func questionReplyCalls(text string) []string {
	const open = "<send_user_message_question_reply>"
	const close = "</send_user_message_question_reply>"
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, open) || !strings.HasSuffix(text, close) || len(text) > 1<<20 {
		return nil
	}
	raw := strings.TrimSpace(text[len(open) : len(text)-len(close)])
	if !strings.HasPrefix(raw, "[") || !gjson.Valid(raw) {
		return nil
	}
	var ids []string
	valid := true
	gjson.Parse(raw).ForEach(func(_, reply gjson.Result) bool {
		id := questionReplyCallID(reply)
		if id == "" {
			valid = false
			return false
		}
		ids = append(ids, id)
		return true
	})
	if !valid {
		return nil
	}
	return ids
}

// questionReplyCallID 校验固定的三项标识，拒绝缺失、重复或类型不符的问答字段。
func questionReplyCallID(reply gjson.Result) string {
	if !reply.IsObject() {
		return ""
	}
	fields := 0
	reply.ForEach(func(_, _ gjson.Result) bool {
		fields++
		return fields <= 3
	})
	key := reply.Get("questionItemId")
	if fields != 3 || key.Type != gjson.String || reply.Get("question").Type != gjson.String || reply.Get("answer").Type != gjson.String {
		return ""
	}
	raw := key.String()
	if len(raw) > 2048 || !gjson.Valid(raw) {
		return ""
	}
	parts := gjson.Parse(raw).Array()
	if len(parts) != 3 || parts[0].Type != gjson.String || parts[0].String() != "request_user_input_async" ||
		parts[1].Type != gjson.String || !questionCallID.MatchString(parts[1].String()) || parts[2].Type != gjson.Number {
		return ""
	}
	if _, err := strconv.ParseUint(parts[2].Raw, 10, 32); err != nil {
		return ""
	}
	return parts[1].String()
}
