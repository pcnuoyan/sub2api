package requestcontent

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const maxReferences = 512
const maxReferenceBytes = 64 << 10

// MaxTurnMetadataBytes 与 Codex canonical 轮次元数据的协议上限保持一致。
const MaxTurnMetadataBytes = 8096

// Reference 只描述协议标识的产生和消费，不包含工具名称、参数或结果。
type Reference struct {
	Kind, Role, Value     string
	ScopeKind, ScopeValue string
}

// Identity 保存改写前的客户端身份；不从文字、时间或路由哈希推测。
type Identity struct {
	ThreadID, TurnID, Source, SessionID, SessionSource string
	PreviousResponseID, MessageID, RequestKind         string
	ParentThreadID, ParentTurnID                       string
	QuestionReply                                      bool
	Conflict                                           bool
	References                                         []Reference
	ReferenceIssue                                     string
}

// OpaqueID 拒绝超长或控制字符标识，不截断身份以免产生碰撞。
func OpaqueID(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 255 || !utf8.ValidString(value) {
		return ""
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return value
}

func identityString(value gjson.Result) string {
	if value.Type != gjson.String {
		return ""
	}
	return OpaqueID(value.String())
}

// ExtractIdentity 读取白名单字段；WS后续帧不复用握手中可能陈旧的轮次标识。
func ExtractIdentity(protocol string, body []byte, headers http.Header, firstFrame bool) Identity {
	r := Identity{}
	if protocol != "responses" && protocol != "chat_completions" && protocol != "messages" && protocol != "gemini" || !gjson.ValidBytes(body) {
		return r
	}
	j := gjson.ParseBytes(body)
	bodyMeta := j.Get("client_metadata")
	embedded := gjson.Result{}
	if raw := bodyMeta.Get("x-codex-turn-metadata"); raw.Type == gjson.String && len(raw.String()) <= MaxTurnMetadataBytes && gjson.Valid(raw.String()) {
		embedded = gjson.Parse(raw.String())
	}
	headerMeta := gjson.Result{}
	if raw := headers.Get("x-codex-turn-metadata"); len(raw) <= MaxTurnMetadataBytes && gjson.Valid(raw) {
		headerMeta = gjson.Parse(raw)
	}
	merge := func(current *string, value string) {
		if value == "" {
			return
		}
		if *current != "" && *current != value {
			r.Conflict = true
			return
		}
		*current = value
	}
	merge(&r.ThreadID, identityString(bodyMeta.Get("thread_id")))
	merge(&r.ThreadID, identityString(embedded.Get("thread_id")))
	merge(&r.TurnID, identityString(bodyMeta.Get("turn_id")))
	merge(&r.TurnID, identityString(embedded.Get("turn_id")))
	merge(&r.ParentThreadID, identityString(bodyMeta.Get("parent_thread_id")))
	merge(&r.ParentThreadID, identityString(bodyMeta.Get("x-codex-parent-thread-id")))
	merge(&r.ParentThreadID, identityString(embedded.Get("parent_thread_id")))
	merge(&r.ParentTurnID, identityString(bodyMeta.Get("parent_turn_id")))
	merge(&r.ParentTurnID, identityString(embedded.Get("parent_turn_id")))
	if r.ThreadID != "" || r.TurnID != "" {
		r.Source = "client_metadata"
	}
	if headerThread := OpaqueID(headers.Get("thread-id")); headerThread != "" {
		merge(&r.ThreadID, headerThread)
		r.Source = "client_header"
	}
	merge(&r.ThreadID, identityString(headerMeta.Get("thread_id")))
	merge(&r.ParentThreadID, OpaqueID(headers.Get("x-codex-parent-thread-id")))
	merge(&r.ParentThreadID, identityString(headerMeta.Get("parent_thread_id")))
	if firstFrame {
		merge(&r.TurnID, identityString(headerMeta.Get("turn_id")))
		merge(&r.ParentTurnID, identityString(headerMeta.Get("parent_turn_id")))
	}
	if r.Source == "" && (r.ThreadID != "" || r.TurnID != "") {
		r.Source = "codex_turn_metadata"
	}
	r.SessionID = identityString(bodyMeta.Get("session_id"))
	if r.SessionID != "" {
		r.SessionSource = "client_metadata"
	} else {
		for _, name := range []string{"session-id", "session_id"} {
			if r.SessionID = OpaqueID(headers.Get(name)); r.SessionID != "" {
				r.SessionSource = "client_header"
				break
			}
		}
	}
	kind := identityString(bodyMeta.Get("request_kind"))
	if kind == "" {
		kind = identityString(embedded.Get("request_kind"))
	}
	// 握手中的预热/压缩类型只描述首帧，不能污染同一连接后续的普通提问。
	if kind == "" && firstFrame {
		kind = identityString(headerMeta.Get("request_kind"))
	}
	kind = strings.ToLower(kind)
	switch kind {
	case "", "turn", "prewarm", "compaction", "memory", "subagent":
		r.RequestKind = kind
	default:
		r.RequestKind = "other"
	}
	if headers.Get("x-openai-subagent") != "" || bodyMeta.Get("x-openai-subagent").String() != "" {
		// 子代理同样会执行压缩、记忆和预热，不能用来源标记覆盖具体用途而重复采集历史输入。
		switch r.RequestKind {
		case "compaction", "memory", "prewarm":
		default:
			r.RequestKind = "subagent"
		}
	}
	if protocol == "responses" {
		r.PreviousResponseID = identityString(j.Get("previous_response_id"))
	}
	refs := referenceSet{}
	refs.add("response", "consumed", r.PreviousResponseID)
	if r.ParentThreadID != "" && r.ParentTurnID != "" {
		if r.ParentThreadID == r.ThreadID && r.ParentTurnID == r.TurnID {
			r.Conflict = true
		}
		if !r.Conflict {
			refs.addScoped("parent_turn", "consumed", r.ParentTurnID, "thread", r.ParentThreadID)
			if r.RequestKind == "" || r.RequestKind == "turn" {
				r.RequestKind = "subagent"
			}
		}
	}
	// 仅观察尾部当前用户/工具输入，避免把历史工具结果再次接到本轮。
	field := "messages"
	if protocol == "responses" {
		field = "input"
	} else if protocol == "gemini" {
		field = "contents"
	}
	items := j.Get(field).Array()
	userCount := 0
	currentKind := ""
	observed := 0
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		kind, questionCalls := classifyInputItem(item, protocol)
		if kind == "instruction" {
			continue
		}
		if kind != "user" && kind != "tool_continuation" {
			break
		}
		if currentKind == "" {
			currentKind = kind
		}
		if kind != currentKind {
			break
		}
		observed++
		if observed > 512 {
			refs.issue = "link_limit"
			break
		}
		if kind == "user" && protocol == "responses" {
			userCount++
			if userCount == 1 {
				r.MessageID = identityString(item.Get("id"))
			} else {
				r.MessageID = ""
			}
		}
		if protocol == "responses" {
			if len(questionCalls) > 0 {
				r.QuestionReply = true
				// 用户消息外壳可由客户端自行构造，必须有完整的原始轮次和线程才能验证回执。
				if r.ThreadID == "" || r.TurnID == "" {
					r.Conflict = true
				}
				for _, callID := range questionCalls {
					refs.add("tool_call", "consumed", callID)
				}
			}
			if typ := item.Get("type").String(); strings.HasSuffix(typ, "_call_output") || typ == "tool_search_output" {
				refs.add("tool_call", "consumed", identityString(item.Get("call_id")))
			}
		} else if kind == "tool_continuation" && r.ThreadID != "" && !r.Conflict {
			appendToolInputReferences(&refs, protocol, item, r.ThreadID)
		}
		if refs.issue != "" {
			break
		}
	}
	r.References, r.ReferenceIssue = refs.items, refs.issue
	return r
}

type referenceSet struct {
	items []Reference
	bytes int
	issue string
	seen  map[string]struct{}
}

func (r *referenceSet) add(kind, role, value string) {
	r.addScoped(kind, role, value, "", "")
}

func (r *referenceSet) addScoped(kind, role, value, scopeKind, scopeValue string) {
	value = OpaqueID(value)
	if value == "" {
		return
	}
	if scopeKind != "" || scopeValue != "" {
		scopeValue = OpaqueID(scopeValue)
		if scopeKind != "thread" || scopeValue == "" {
			return
		}
	}
	key := strings.Join([]string{kind, role, scopeKind, scopeValue, value}, "\x00")
	if _, ok := r.seen[key]; ok {
		return
	}
	if len(r.items) >= maxReferences || r.bytes+len(key) > maxReferenceBytes {
		r.issue = "link_limit"
		return
	}
	if r.seen == nil {
		r.seen = make(map[string]struct{})
	}
	r.seen[key] = struct{}{}
	r.items = append(r.items, Reference{Kind: kind, Role: role, Value: value, ScopeKind: scopeKind, ScopeValue: scopeValue})
	r.bytes += len(key)
}

// appendToolInputReferences 只使用当前线程内的显式调用标识，工具名称不能替代调用 ID。
func appendToolInputReferences(refs *referenceSet, protocol string, item gjson.Result, threadID string) {
	add := func(value gjson.Result) {
		refs.addScoped("tool_call", "consumed", identityString(value), "thread", threadID)
	}
	switch protocol {
	case "chat_completions":
		if item.Get("role").String() == "tool" {
			add(item.Get("tool_call_id"))
		}
	case "messages":
		item.Get("content").ForEach(func(_, part gjson.Result) bool {
			if part.Get("type").String() == "tool_result" {
				add(part.Get("tool_use_id"))
			}
			return refs.issue == ""
		})
	case "gemini":
		item.Get("parts").ForEach(func(_, part gjson.Result) bool {
			add(part.Get("functionResponse.id"))
			add(part.Get("function_response.id"))
			return refs.issue == ""
		})
	}
}
