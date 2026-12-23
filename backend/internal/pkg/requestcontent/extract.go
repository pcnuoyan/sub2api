// Package requestcontent 只提取协议明确标注的本轮用户输入和可见回复，不保留原始报文。
package requestcontent

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// Part 是经过白名单提取的文本或媒体类型标记。
type Part struct {
	Type          string
	Phase         string
	Text          string
	ObservedChars int64
	ObservedBytes int64
	Truncated     bool
}

type block struct {
	key          string
	order        int
	kind         string
	phase        string
	text         []byte
	chars, bytes int64
	truncated    bool
}

// Content 在每个方向限制文本总量及块数，不按 SSE 小帧产生数据库记录。
type Content struct {
	limit, used int
	blocks      map[string]*block
	Issue       string
	Tool        bool
}

// NewContent 创建独立的采集预算；预算耗尽只影响留存，不影响转发。
func NewContent(limit int) *Content {
	if limit <= 0 {
		limit = 1 << 20
	}
	return &Content{limit: limit, blocks: make(map[string]*block)}
}

func (c *Content) put(key string, order int, kind, text string, appendText bool) {
	b := c.blocks[key]
	if b == nil {
		if len(c.blocks) >= 512 {
			c.Issue = "content_limit"
			return
		}
		b = &block{key: key, order: order, kind: kind}
		c.blocks[key] = b
	}
	if kind != "text" {
		return
	}
	b.kind = kind
	if !appendText {
		c.used -= len(b.text)
		b.text = nil
		b.chars = 0
		b.bytes = 0
		b.truncated = false
	}
	b.chars += int64(utf8.RuneCountInString(text))
	b.bytes += int64(len(text))
	available := c.limit - c.used
	// 增量已截断后保持一个连续前缀，不能把后续更短字符拼到缺口后面。
	if appendText && b.truncated {
		return
	}
	if len(text) > available {
		text = text[:available]
		for len(text) > 0 && !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
		b.truncated = true
		c.Issue = "content_limit"
	}
	b.text = append(b.text, text...)
	c.used += len(text)
}

// Parts 返回稳定顺序的副本；不暴露任何原始报文字段。
func (c *Content) Parts() []Part {
	ordered := make([]*block, 0, len(c.blocks))
	for _, b := range c.blocks {
		ordered = append(ordered, b)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].order == ordered[j].order {
			return ordered[i].key < ordered[j].key
		}
		return ordered[i].order < ordered[j].order
	})
	parts := make([]Part, 0, len(ordered))
	for _, b := range ordered {
		parts = append(parts, Part{Type: b.kind, Phase: b.phase, Text: string(b.text), ObservedChars: b.chars, ObservedBytes: b.bytes, Truncated: b.truncated})
	}
	return parts
}

// HasVisible 判断是否已采集到可见文本或媒体标记。
func (c *Content) HasVisible() bool {
	if c.used > 0 {
		return true
	}
	for _, b := range c.blocks {
		if b.kind != "text" {
			return true
		}
	}
	return false
}

// Request 包含本轮输入及请求明确提供的模型参数。
type Request struct {
	Content       *Content
	Model, Effort string
	InputState    string
	InputIssue    string
	Stream        bool
	Valid         bool
	Candidates    int
}

// Input 读取本轮用户消息，跳过指令和控制标记；工具回传或 assistant 续写不会再次保存历史提问。
func Input(protocol string, body []byte, limit int) Request {
	r := Request{Content: NewContent(limit), InputState: "empty"}
	if !gjson.ValidBytes(body) {
		r.Content.Issue = "parse_error"
		r.InputState = "parse_error"
		r.InputIssue = "invalid_json"
		return r
	}
	j := gjson.ParseBytes(body)
	r.Valid = true
	r.Model = j.Get("model").String()
	r.Stream = j.Get("stream").Bool()
	r.Candidates = 1
	if protocol == "chat_completions" && j.Get("n").Int() > 1 {
		r.Candidates = min(int(j.Get("n").Int()), 512)
	}
	if protocol == "gemini" && j.Get("generationConfig.candidateCount").Int() > 1 {
		r.Candidates = min(int(j.Get("generationConfig.candidateCount").Int()), 512)
	}
	r.Effort = j.Get("reasoning.effort").String()
	if r.Effort == "" {
		r.Effort = j.Get("reasoning_effort").String()
	}
	if protocol == "messages" && r.Effort == "" {
		r.Effort = j.Get("output_config.effort").String()
	}
	if protocol == "gemini" {
		r.Effort = j.Get("generationConfig.thinkingConfig.thinkingLevel").String()
	}
	field := "messages"
	if protocol == "responses" {
		field = "input"
	}
	if protocol == "gemini" {
		field = "contents"
	}
	value := j.Get(field)
	if protocol == "responses" && value.Type == gjson.String {
		r.Content.put("0", 0, "text", value.String(), false)
		if r.Content.HasVisible() {
			r.InputState = "captured"
		}
		return r
	}
	if !value.IsArray() {
		if value.Exists() && value.Type != gjson.Null {
			r.InputState = "unsupported"
			r.Content.Issue = "unsupported_input"
			r.InputIssue = "invalid_input_shape"
		}
		return r
	}
	items := value.Array()
	selected := make([]int, 0)
	unsupportedReason := ""
	for i := len(items) - 1; i >= 0; i-- {
		kind, _ := classifyInputItem(items[i], protocol)
		if kind == "instruction" {
			continue
		}
		if kind != "user" {
			if len(selected) == 0 {
				r.InputState = kind
				if kind == "unsupported" {
					unsupportedReason = inputItemIssue(items[i])
				}
			}
			break
		}
		selected = append(selected, i)
	}
	hasInputContent := false
	for i := len(selected) - 1; i >= 0; i-- {
		item := items[selected[i]]
		field := "content"
		if protocol == "gemini" {
			field = "parts"
		}
		content := item.Get(field)
		index := len(selected) - 1 - i
		key := fmt.Sprintf("input:%d", index)
		order := index * 1024
		if content.Type == gjson.String {
			r.Content.put(key, order, "text", content.String(), false)
		} else if content.IsArray() {
			hasInputContent = hasInputContent || len(content.Array()) > 0
			r.Content.readParts(content, key, order, protocol, false)
		} else if content.IsObject() {
			hasInputContent = true
			r.Content.readPart(content, key, order, protocol, false)
		} else if protocol == "responses" {
			typ := item.Get("type").String()
			hasInputContent = hasInputContent || typ != "" && typ != "message" || item.Get("text").Exists() || content.Exists() && content.Type != gjson.Null
			if content.Exists() && content.Type != gjson.Null {
				unsupportedReason = "invalid_message_content"
			}
			r.Content.readPart(item, key, order, protocol, false)
		} else if content.Exists() && content.Type != gjson.Null {
			hasInputContent = true
			unsupportedReason = "invalid_message_content"
		}
	}
	if r.Content.HasVisible() {
		r.InputState = "captured"
	} else if len(selected) > 0 {
		switch {
		case r.Content.Tool:
			r.InputState = "tool_continuation"
		case len(r.Content.blocks) == 0 && hasInputContent:
			r.InputState = "unsupported"
		default:
			r.InputState = "empty"
		}
	}
	if r.InputState == "unsupported" {
		r.Content.Issue = "unsupported_input"
		if unsupportedReason == "" {
			unsupportedReason = "unsupported_content_part"
		}
		r.InputIssue = unsupportedReason
	}
	return r
}

// inputItemKind 只跳过已知指令；未知项目和模型、工具轮次均阻止回溯历史用户输入。
func inputItemKind(item gjson.Result, protocol string) string {
	if !item.IsObject() {
		return "unsupported"
	}
	role := strings.TrimSpace(item.Get("role").String())
	typ := item.Get("type").String()
	if protocol == "responses" {
		switch typ {
		case "tool_search_output":
			return "tool_continuation"
		case "agent_message", "compaction", "context_compaction", "compaction_summary", "mcp_list_tools", "mcp_approval_request", "configuration_update", "additional_tools":
			// 已知控制项目是轮次边界；单独追加配置或压缩结果不能重新采集此前用户消息。
			return "assistant_continuation"
		}
	}
	if role == "system" || role == "developer" || protocol == "responses" && role == "" && typ == "compaction_trigger" {
		return "instruction"
	}
	// 消息层阶段同样有约束力，不能因正文使用字符串格式而把内部消息当作用户输入。
	if item.Get("thought").Bool() || excludedPhase(item.Get("phase").String()) || excludedPhase(item.Get("channel").String()) {
		return "assistant_continuation"
	}
	if role == "tool" || role == "function" || strings.HasSuffix(typ, "_call_output") || typ == "mcp_approval_response" {
		return "tool_continuation"
	}
	if role == "assistant" || role == "model" || typ == "reasoning" || strings.HasSuffix(typ, "_call") {
		return "assistant_continuation"
	}
	user := role == "user" || protocol == "gemini" && role == "" || protocol == "responses" && role == "" && (typ == "message" || typ == "input_text" || typ == "text" || typ == "input_image" || typ == "input_audio" || typ == "input_video" || typ == "input_file" || typ == "")
	if !user {
		return "unsupported"
	}
	content := item.Get("content")
	if protocol == "gemini" {
		content = item.Get("parts")
	}
	parts := content.Array()
	if content.IsObject() {
		parts = []gjson.Result{content}
	}
	toolOnly := len(parts) > 0
	for _, part := range parts {
		if part.Get("type").String() != "tool_result" && !part.Get("functionResponse").Exists() && !part.Get("function_response").Exists() {
			toolOnly = false
			break
		}
	}
	if toolOnly {
		return "tool_continuation"
	}
	return "user"
}

// inputItemIssue 只返回固定诊断枚举，避免把未知协议字段或正文写入元数据。
func inputItemIssue(item gjson.Result) string {
	if !item.IsObject() {
		return "invalid_input_item"
	}
	if item.Get("type").String() == "item_reference" {
		return "input_reference_unavailable"
	}
	return "unknown_item_type"
}

func (c *Content) readParts(items gjson.Result, key string, order int, protocol string, output bool) {
	items.ForEach(func(index, item gjson.Result) bool {
		i := int(index.Int())
		c.readPart(item, fmt.Sprintf("%s:%d", key, i), order+i, protocol, output)
		return true
	})
}

func (c *Content) readPart(item gjson.Result, key string, order int, protocol string, output bool) {
	if item.Get("thought").Bool() || excludedPhase(item.Get("phase").String()) || excludedPhase(item.Get("channel").String()) {
		return
	}
	typ := item.Get("type").String()
	if protocol == "gemini" {
		if item.Get("functionCall").Exists() || item.Get("functionResponse").Exists() || item.Get("function_call").Exists() || item.Get("function_response").Exists() {
			c.Tool = true
			return
		}
		if item.Get("text").Type == gjson.String {
			c.put(key, order, "text", item.Get("text").String(), false)
			return
		}
		for _, field := range []string{"inlineData", "fileData", "inline_data", "file_data"} {
			if v := item.Get(field); v.Exists() {
				mime := v.Get("mimeType").String()
				if mime == "" {
					mime = v.Get("mime_type").String()
				}
				kind := "file"
				for _, k := range []string{"image", "audio", "video"} {
					if strings.HasPrefix(mime, k+"/") {
						kind = k
					}
				}
				c.put(key, order, kind, "", false)
				return
			}
		}
		return
	}
	switch typ {
	case "":
		if protocol == "responses" && item.Get("text").Type == gjson.String {
			c.put(key, order, "text", item.Get("text").String(), false)
		}
	case "text", "input_text", "output_text":
		if (output && typ == "input_text") || (!output && typ == "output_text") {
			return
		}
		c.put(key, order, "text", item.Get("text").String(), false)
	case "refusal":
		if output {
			c.put(key, order, "text", item.Get("refusal").String(), false)
		}
	case "image", "image_url", "input_image":
		c.put(key, order, "image", "", false)
	case "input_audio", "audio":
		c.put(key, order, "audio", "", false)
	case "video", "input_video", "video_url":
		c.put(key, order, "video", "", false)
	case "file", "input_file", "document":
		c.put(key, order, "file", "", false)
	case "tool_use", "server_tool_use", "tool_result":
		c.Tool = true
	}
}

// Observer 解析真正写向客户端的 JSON 或 SSE，忽略 reasoning/thinking/tool 内容。
type Observer struct {
	Content            *Content
	Protocol           string
	Completed, Failed  bool
	Terminal           bool
	ResponseID         string
	buffer             []byte
	discardLine        bool
	discardEvent       bool
	sseData            []byte
	jsonOverflow       bool
	Seen               bool
	ignoredOutputs     map[int]bool
	ignoreTextOverflow bool
	ExpectedCandidates int
	candidateDone      map[int]bool
	outputPhases       map[int]string
	ObservedPhases     []string
	ProtocolStopReason string
	references         referenceSet
	pendingTools       bool
}

// NewObserver 为一次 HTTP 请求或一个 WebSocket 轮次建立可见回复观察器。
func NewObserver(protocol string, limit int) *Observer {
	return &Observer{Content: NewContent(limit), Protocol: protocol, ignoredOutputs: make(map[int]bool), outputPhases: make(map[int]string), ExpectedCandidates: 1, candidateDone: make(map[int]bool)}
}

// Feed 只用于已成功写向客户端的字节；SSE 逐行消费，避免保留整个思考流。
func (o *Observer) Feed(p []byte, sse bool) {
	maxFrame := o.Content.limit*2 + 65536
	if !sse {
		if len(o.buffer)+len(p) > maxFrame {
			o.jsonOverflow = true
			o.Content.Issue = "event_limit"
			o.buffer = nil
			return
		}
		if !o.jsonOverflow {
			o.buffer = append(o.buffer, p...)
		}
		return
	}
	for len(p) > 0 {
		index := bytes.IndexByte(p, '\n')
		n := len(p)
		if index >= 0 {
			n = index
		}
		if !o.discardLine {
			if len(o.buffer)+n > maxFrame {
				o.buffer = nil
				o.discardLine = true
				o.discardEvent = true
				o.sseData = nil
				o.Content.Issue = "event_limit"
			} else {
				o.buffer = append(o.buffer, p[:n]...)
			}
		}
		p = p[n:]
		if index < 0 {
			break
		}
		p = p[1:]
		if !o.discardLine {
			o.line(strings.TrimSuffix(string(o.buffer), "\r"))
		}
		o.buffer = nil
		o.discardLine = false
	}
}

func (o *Observer) line(line string) {
	if line == "" {
		if len(o.sseData) > 0 && !o.discardEvent {
			o.Event(o.sseData)
		}
		o.sseData = nil
		o.discardEvent = false
		return
	}
	if o.discardEvent {
		return
	}
	if strings.HasPrefix(line, "data:") {
		value := strings.TrimPrefix(line, "data:")
		value = strings.TrimPrefix(value, " ")
		if len(o.sseData)+len(value) > o.Content.limit*2+65536 {
			o.Content.Issue = "event_limit"
			o.sseData = nil
			o.discardEvent = true
			return
		}
		if len(o.sseData) > 0 {
			o.sseData = append(o.sseData, '\n')
		}
		o.sseData = append(o.sseData, value...)
	}
}

// Finish 解析末尾报文，不以连接正常关闭代替协议终态。
func (o *Observer) Finish(sse bool) {
	if sse {
		if len(o.buffer) > 0 && !o.discardLine {
			o.line(strings.TrimSuffix(string(o.buffer), "\r"))
		}
		o.line("")
	} else if !o.jsonOverflow && len(o.buffer) > 0 {
		o.JSON(o.buffer)
	}
	o.buffer = nil
	o.sseData = nil
}

// JSON 提取非流式最终可见消息，错误对象只设置状态而不保存原始错误报文。
func (o *Observer) JSON(body []byte) {
	if !gjson.ValidBytes(body) {
		o.Content.Issue = "parse_error"
		return
	}
	j := gjson.ParseBytes(body)
	o.Seen = true
	if j.Get("error").Exists() {
		o.Failed = true
		o.Terminal = true
		o.ProtocolStopReason = "error"
		return
	}
	switch o.Protocol {
	case "responses":
		if !j.Get("output").IsArray() {
			o.Content.Issue = "unsupported_response"
			return
		}
		o.response(j)
		status := j.Get("status").String()
		o.Completed = status == "" || status == "completed"
		o.ProtocolStopReason = normalizedStopReason(status)
	case "chat_completions":
		if !j.Get("choices").IsArray() {
			o.Content.Issue = "unsupported_response"
			return
		}
		j.Get("choices").ForEach(func(i, item gjson.Result) bool {
			o.chatMessage(item.Get("message"), int(i.Int()), false)
			o.stopReason(item.Get("finish_reason").String())
			index := int(i.Int())
			if item.Get("index").Exists() {
				index = int(item.Get("index").Int())
			}
			o.candidate(index, item.Get("finish_reason").Type == gjson.String && item.Get("finish_reason").String() != "")
			return i.Int() < 511
		})
		o.Completed = true
	case "messages":
		if !j.Get("content").IsArray() {
			o.Content.Issue = "unsupported_response"
			return
		}
		o.Content.readParts(j.Get("content"), "message", 0, "messages", true)
		j.Get("content").ForEach(func(_, part gjson.Result) bool {
			o.pendingTools = o.pendingTools || part.Get("type").String() == "tool_use"
			if part.Get("type").String() == "tool_use" {
				o.references.add("tool_call", "produced", identityString(part.Get("id")))
			}
			return true
		})
		o.ResponseID = j.Get("id").String()
		o.stopReason(j.Get("stop_reason").String())
		o.Completed = true
	case "gemini":
		if !j.Get("candidates").IsArray() && !j.Get("promptFeedback").Exists() {
			o.Content.Issue = "unsupported_response"
			return
		}
		o.gemini(j)
		o.Completed = true
	}
	o.Terminal = true
}

func (o *Observer) response(j gjson.Result) {
	if id := identityString(j.Get("id")); id != "" {
		o.ResponseID = id
		o.references.add("response", "produced", id)
	}
	j.Get("output").ForEach(func(i, item gjson.Result) bool { o.responseItem(item, int(i.Int())); return i.Int() < 511 })
	if j.Get("status").String() == "failed" {
		o.Failed = true
	}
}

func (o *Observer) responseItem(item gjson.Result, index int) {
	typ := item.Get("type").String()
	if strings.HasSuffix(typ, "_call") && typ != "image_generation_call" {
		o.Content.Tool = true
		o.references.add("tool_call", "produced", identityString(item.Get("call_id")))
	}
	switch typ {
	case "function_call", "custom_tool_call", "local_shell_call", "shell_call", "computer_call", "apply_patch_call", "mcp_approval_request":
		o.Content.Tool = true
		o.pendingTools = true
	}
	phase := item.Get("phase").String()
	if phase == "" {
		phase = item.Get("channel").String()
	}
	o.setOutputPhase(index, phase)
	if excludedPhase(phase) {
		if len(o.ignoredOutputs) < 512 {
			o.ignoredOutputs[index] = true
		} else if !o.ignoredOutputs[index] {
			// 不再能有界跟踪分析阶段时，停止后续文字采集，避免缺失标记时误存思考。
			o.ignoreTextOverflow = true
			o.Content.Issue = "content_limit"
		}
		prefix := fmt.Sprintf("r:%d:", index)
		for key, b := range o.Content.blocks {
			if strings.HasPrefix(key, prefix) {
				o.Content.used -= len(b.text)
				delete(o.Content.blocks, key)
			}
		}
		return
	}
	if o.ignoredOutputs[index] || o.ignoreTextOverflow {
		return
	}
	if item.Get("type").String() == "message" && (item.Get("role").String() == "assistant" || item.Get("role").String() == "") {
		o.Content.readParts(item.Get("content"), fmt.Sprintf("r:%d", index), index*1024, "responses", true)
		o.tagOutputBlocks(index)
	}
	if item.Get("type").String() == "image_generation_call" {
		o.Content.put(fmt.Sprintf("image:%d", index), index*1024, "image", "", false)
	}
}

func (o *Observer) chatMessage(message gjson.Result, index int, delta bool) {
	if len(message.Get("tool_calls").Array()) > 0 || message.Get("function_call").IsObject() {
		o.Content.Tool = true
		o.pendingTools = true
	}
	message.Get("tool_calls").ForEach(func(i, call gjson.Result) bool {
		o.references.add("tool_call", "produced", identityString(call.Get("id")))
		return i.Int() < 511 && o.references.issue == ""
	})
	key := fmt.Sprintf("c:%d", index)
	v := message.Get("content")
	if v.Type == gjson.String {
		o.Content.put(key, index*1024, "text", v.String(), delta)
	} else if v.IsArray() {
		v.ForEach(func(i, part gjson.Result) bool {
			partIndex := i.Int()
			if part.Get("index").Exists() {
				partIndex = part.Get("index").Int()
			}
			partKey := fmt.Sprintf("%s:%d", key, partIndex)
			if delta && part.Get("type").String() == "text" {
				o.Content.put(partKey, index*1024+int(partIndex), "text", part.Get("text").String(), true)
			} else {
				o.Content.readPart(part, partKey, index*1024+int(partIndex), "chat_completions", true)
			}
			return true
		})
	}
	if refusal := message.Get("refusal"); refusal.Type == gjson.String {
		o.Content.put(key+":refusal", index*1024+999, "text", refusal.String(), delta)
	}
	if message.Get("audio").Exists() {
		o.Content.put(key+":audio", index*1024+1000, "audio", "", false)
	}
}

func (o *Observer) gemini(j gjson.Result) {
	if id := j.Get("responseId").String(); id != "" {
		o.ResponseID = id
	}
	j.Get("candidates").ForEach(func(i, item gjson.Result) bool {
		candidate := i.Int()
		if item.Get("index").Exists() {
			candidate = item.Get("index").Int()
		}
		base := int(candidate) * 1024
		item.Get("content.parts").ForEach(func(k, part gjson.Result) bool {
			if part.Get("thought").Bool() {
				return true
			}
			o.references.add("tool_call", "produced", identityString(part.Get("functionCall.id")))
			o.references.add("tool_call", "produced", identityString(part.Get("function_call.id")))
			key := fmt.Sprintf("g:%d:media:%d", candidate, k.Int())
			if part.Get("text").Type == gjson.String {
				// Gemini 每帧的parts下标会重置；按候选追加文字，避免思考块改变下标导致顺序颠倒。
				o.Content.put(fmt.Sprintf("g:%d:text", candidate), base, "text", part.Get("text").String(), true)
			} else {
				o.Content.readPart(part, key, base+int(k.Int()), "gemini", true)
			}
			return k.Int() < 511
		})
		if item.Get("finishReason").String() != "" {
			o.stopReason(item.Get("finishReason").String())
			o.candidate(int(candidate), true)
		} else {
			o.candidate(int(candidate), false)
		}
		return i.Int() < 511
	})
}

// candidate 只有所有预期候选均结束，才把整轮视为正常完成。
func (o *Observer) candidate(index int, done bool) {
	if _, ok := o.candidateDone[index]; !ok && len(o.candidateDone) >= 512 {
		o.Content.Issue = "content_limit"
		o.Completed = false
		return
	}
	o.candidateDone[index] = o.candidateDone[index] || done
	o.Completed = len(o.candidateDone) >= o.ExpectedCandidates
	for _, finished := range o.candidateDone {
		if !finished {
			o.Completed = false
			break
		}
	}
	o.Terminal = o.Completed
}

// OutputState 区分已保存回复、工具调用及未完成采集，不保存工具参数或原始报文。
func (o *Observer) OutputState() string {
	if o.Content.Issue == "parse_error" {
		return "parse_error"
	}
	if o.Content.HasVisible() {
		return "captured"
	}
	if !o.Completed && !o.Failed {
		return "incomplete"
	}
	if o.Content.Tool {
		return "tool_only"
	}
	return "no_visible_output"
}

// Event 处理一个完整 SSE/WS 事件，终态中的完整正文覆盖同块增量，避免重复。
func (o *Observer) Event(body []byte) {
	if strings.TrimSpace(string(body)) == "[DONE]" {
		if o.Protocol == "chat_completions" && !o.Failed && !o.Terminal && len(o.candidateDone) == 0 {
			o.Completed = true
		}
		o.Terminal = true
		if o.ProtocolStopReason == "" {
			o.ProtocolStopReason = "done"
		}
		return
	}
	if !gjson.ValidBytes(body) {
		o.Content.Issue = "parse_error"
		return
	}
	j := gjson.ParseBytes(body)
	o.Seen = true
	typ := j.Get("type").String()
	if typ == "error" || typ == "response.failed" || j.Get("error").Exists() {
		o.Failed = true
		o.Terminal = true
		o.ProtocolStopReason = "error"
		if typ == "response.failed" {
			o.response(j.Get("response"))
		}
		return
	}
	switch o.Protocol {
	case "responses":
		index, part := int(j.Get("output_index").Int()), int(j.Get("content_index").Int())
		key := fmt.Sprintf("r:%d:%d", index, part)
		order := index*1024 + part
		phase := j.Get("phase").String()
		if phase == "" {
			phase = j.Get("channel").String()
		}
		if phase != "" {
			o.setOutputPhase(index, phase)
		}
		if (o.ignoreTextOverflow || o.ignoredOutputs[index] || excludedPhase(phase)) && (strings.Contains(typ, "output_text") || strings.Contains(typ, "content_part") || strings.Contains(typ, "refusal")) {
			return
		}
		switch typ {
		case "response.output_text.delta", "response.refusal.delta":
			o.Content.put(key, order, "text", j.Get("delta").String(), true)
		case "response.output_text.done":
			o.Content.put(key, order, "text", j.Get("text").String(), false)
		case "response.refusal.done":
			o.Content.put(key, order, "text", j.Get("refusal").String(), false)
		case "response.content_part.done":
			o.Content.readPart(j.Get("part"), key, order, "responses", true)
		case "response.output_item.added", "response.output_item.done":
			o.responseItem(j.Get("item"), index)
		case "response.function_call_arguments.delta", "response.function_call_arguments.done", "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
			o.Content.Tool = true
			o.pendingTools = true
		case "response.completed", "response.done", "response.incomplete", "response.cancelled", "response.canceled":
			o.response(j.Get("response"))
			status := j.Get("response.status").String()
			o.Completed = (typ == "response.completed" || typ == "response.done") && !o.Failed && (status == "" || status == "completed")
			o.Terminal = true
			o.ProtocolStopReason = normalizedStopReason(strings.TrimPrefix(typ, "response."))
			if status != "" && status != "completed" {
				o.ProtocolStopReason = normalizedStopReason(status)
			}
		case "response.created":
			o.ResponseID = identityString(j.Get("response.id"))
			o.references.add("response", "produced", o.ResponseID)
		}
		if b := o.Content.blocks[key]; b != nil {
			b.phase = o.outputPhases[index]
		}
	case "chat_completions":
		j.Get("choices").ForEach(func(i, item gjson.Result) bool {
			index := int(item.Get("index").Int())
			o.chatMessage(item.Get("delta"), index, true)
			if item.Get("finish_reason").Type == gjson.String {
				o.stopReason(item.Get("finish_reason").String())
				o.candidate(index, true)
			} else {
				o.candidate(index, false)
			}
			return i.Int() < 511
		})
		if id := j.Get("id").String(); id != "" {
			o.ResponseID = id
		}
	case "messages":
		index := int(j.Get("index").Int())
		key := fmt.Sprintf("message:%d", index)
		switch typ {
		case "content_block_start":
			o.Content.readPart(j.Get("content_block"), key, index, "messages", true)
			o.pendingTools = o.pendingTools || j.Get("content_block.type").String() == "tool_use"
			if j.Get("content_block.type").String() == "tool_use" {
				o.references.add("tool_call", "produced", identityString(j.Get("content_block.id")))
			}
		case "content_block_delta":
			if j.Get("delta.type").String() == "text_delta" {
				o.Content.put(key, index, "text", j.Get("delta.text").String(), true)
			}
		case "message_start":
			o.ResponseID = j.Get("message.id").String()
		case "message_delta":
			o.stopReason(j.Get("delta.stop_reason").String())
		case "message_stop":
			o.Completed = true
			o.Terminal = true
		}
	case "gemini":
		o.gemini(j)
	}
}
