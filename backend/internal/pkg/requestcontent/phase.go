package requestcontent

import (
	"fmt"
	"strings"
)

func excludedPhase(phase string) bool {
	switch phase {
	case "analysis", "reasoning", "thinking", "commentary":
		return true
	default:
		return false
	}
}

// setOutputPhase 允许阶段事实晚于文字到达，并立即撤销不能留存的暂存文字。
func (o *Observer) setOutputPhase(index int, phase string) {
	if phase == "" {
		return
	}
	if phase != "final_answer" && !excludedPhase(phase) {
		phase = "unclassified"
	}
	if current, exists := o.outputPhases[index]; exists && current == phase {
		return
	}
	found := false
	for _, observed := range o.ObservedPhases {
		found = found || observed == phase
	}
	if !found {
		o.ObservedPhases = append(o.ObservedPhases, phase)
	}
	if _, exists := o.outputPhases[index]; !exists && len(o.outputPhases) >= 512 {
		o.ignoreTextOverflow = true
		o.Content.Issue = "content_limit"
		return
	}
	o.outputPhases[index] = phase
	if excludedPhase(phase) {
		o.ignoredOutputs[index] = true
		prefix := fmt.Sprintf("r:%d:", index)
		for key, b := range o.Content.blocks {
			if strings.HasPrefix(key, prefix) {
				o.Content.used -= len(b.text)
				delete(o.Content.blocks, key)
			}
		}
	}
	o.tagOutputBlocks(index)
}

func (o *Observer) tagOutputBlocks(index int) {
	phase := o.outputPhases[index]
	if phase == "" {
		phase = "unclassified"
	}
	prefix := fmt.Sprintf("r:%d:", index)
	for key, b := range o.Content.blocks {
		if strings.HasPrefix(key, prefix) {
			b.phase = phase
		}
	}
}

// OutputParts 有明确最终回答时只保存该回答，其余普通可见文本保留未确认阶段。
func (o *Observer) OutputParts() []Part {
	parts := o.Content.Parts()
	hasFinal := false
	for _, p := range parts {
		hasFinal = hasFinal || p.Phase == "final_answer"
	}
	selected := parts[:0]
	for _, p := range parts {
		if excludedPhase(p.Phase) || hasFinal && p.Phase != "final_answer" {
			continue
		}
		if p.Phase == "" {
			p.Phase = "unclassified"
		}
		selected = append(selected, p)
	}
	return selected
}

// CompletionEvidence 返回协议证据，单次完成不能直接升级为工具链的用户轮次完成。
func (o *Observer) CompletionEvidence() string {
	if !o.Completed || o.Failed || o.pendingTools || !o.Content.HasVisible() {
		return "none"
	}
	switch o.ProtocolStopReason {
	case "length", "max_tokens", "max_output_tokens", "pause_turn", "tool_use", "tool_calls", "function_call", "incomplete", "cancelled", "canceled", "error", "content_filter", "safety", "refusal", "other":
		return "none"
	}
	for _, p := range o.OutputParts() {
		if p.Phase == "final_answer" {
			return "final_phase"
		}
	}
	for _, phase := range o.ObservedPhases {
		if phase == "commentary" {
			return "none"
		}
	}
	if o.Protocol == "messages" && o.ProtocolStopReason == "end_turn" {
		return "protocol_end"
	}
	if o.Content.Tool {
		return "none"
	}
	if (o.Protocol == "chat_completions" || o.Protocol == "gemini") && o.ProtocolStopReason == "stop" {
		if !o.protocolCandidatesComplete() {
			return "none"
		}
		return "protocol_end"
	}
	return "single_response"
}

// protocolCandidatesComplete 区分完整协议终态与 JSON/SSE 传输结束，缺失候选不能确认最终回复。
func (o *Observer) protocolCandidatesComplete() bool {
	if len(o.candidateDone) < max(1, o.ExpectedCandidates) {
		return false
	}
	for _, done := range o.candidateDone {
		if !done {
			return false
		}
	}
	return true
}

// References 返回有界的客户端协议引用事实，不带任何工具正文。
func (o *Observer) References() ([]Reference, string) {
	return o.references.items, o.references.issue
}

func normalizedStopReason(reason string) string {
	reason = strings.ToLower(reason)
	switch reason {
	case "", "completed", "done", "stop", "end_turn", "stop_sequence", "tool_use", "pause_turn", "tool_calls", "function_call", "length", "max_tokens", "max_output_tokens", "incomplete", "cancelled", "canceled", "error", "content_filter", "safety", "refusal":
		return reason
	default:
		return "other"
	}
}

func (o *Observer) stopReason(reason string) {
	reason = normalizedStopReason(reason)
	if reason == "" {
		return
	}
	// 多候选中任何一个被截断都不能被另一个正常 stop 覆盖。
	switch o.ProtocolStopReason {
	case "length", "max_tokens", "max_output_tokens", "incomplete", "error", "content_filter", "safety", "refusal", "other":
		return
	}
	o.ProtocolStopReason = reason
	switch reason {
	case "length", "max_tokens", "max_output_tokens":
		if o.Content.Issue == "" {
			o.Content.Issue = "output_incomplete"
		}
	}
}
