package requestcontent

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestIdentityUsesOriginalFieldsAndRejectsConflicts(t *testing.T) {
	headers := http.Header{}
	headers.Set("thread-id", "thread-1")
	headers.Set("x-codex-turn-metadata", `{"thread_id":"thread-1","turn_id":"turn-1","request_kind":"turn"}`)
	body := []byte(`{"client_metadata":{"thread_id":"thread-1","turn_id":"turn-1","session_id":"shared-session"},"previous_response_id":"resp_previous","input":[{"id":"msg-current","role":"user","content":"new question"}]}`)
	identity := ExtractIdentity("responses", body, headers, true)
	if identity.Conflict || identity.ThreadID != "thread-1" || identity.TurnID != "turn-1" || identity.MessageID != "msg-current" || identity.PreviousResponseID != "resp_previous" || identity.SessionID != "shared-session" {
		t.Fatalf("wrong original identity: %+v", identity)
	}
	headers.Set("thread-id", "other-thread")
	if got := ExtractIdentity("responses", body, headers, true); !got.Conflict {
		t.Fatal("conflicting identity sources were silently merged")
	}
	for _, invalid := range []string{strings.Repeat("x", 256), "id\x00secret", "id\nsecret"} {
		if OpaqueID(invalid) != "" {
			t.Fatal("invalid identity was accepted or truncated")
		}
	}
}

func TestIdentityLaterWSFrameDoesNotReuseHandshakeTurn(t *testing.T) {
	headers := http.Header{}
	headers.Set("x-codex-turn-metadata", `{"thread_id":"thread-1","turn_id":"old-turn"}`)
	body := []byte(`{"client_metadata":{"turn_id":"new-turn"},"input":"question"}`)
	identity := ExtractIdentity("responses", body, headers, false)
	if identity.Conflict || identity.ThreadID != "thread-1" || identity.TurnID != "new-turn" {
		t.Fatalf("stale handshake turn used: %+v", identity)
	}
	identity = ExtractIdentity("responses", []byte(`{"input":"next question"}`), headers, false)
	if identity.TurnID != "" || identity.ThreadID != "thread-1" {
		t.Fatalf("guessed a later frame turn: %+v", identity)
	}
}

func TestIdentityLaterWSFrameDoesNotReuseHandshakeRequestKind(t *testing.T) {
	headers := http.Header{}
	headers.Set("x-codex-turn-metadata", `{"thread_id":"thread-1","request_kind":"prewarm"}`)
	body := []byte(`{"input":"question"}`)
	if got := ExtractIdentity("responses", body, headers, true); got.RequestKind != "prewarm" {
		t.Fatal("first frame lost its explicit request kind")
	}
	if got := ExtractIdentity("responses", body, headers, false); got.RequestKind != "" {
		t.Fatal("later frame inherited a stale prewarm request kind")
	}
	if got := ExtractIdentity("responses", []byte(`{"client_metadata":{"request_kind":"compaction"},"input":"question"}`), headers, false); got.RequestKind != "compaction" {
		t.Fatal("later frame lost its own explicit request kind")
	}
}

func TestIdentityKeepsOnlyCurrentToolReferences(t *testing.T) {
	body := []byte(`{"input":[{"type":"function_call_output","call_id":"old","output":"old-secret"},{"role":"assistant","content":[]},{"type":"function_call_output","call_id":"new","output":"tool-secret"},{"type":"custom_tool_call_output","call_id":"second","output":"other-secret"}]}`)
	identity := ExtractIdentity("responses", body, nil, true)
	if len(identity.References) != 2 || identity.References[0].Value != "second" || identity.References[1].Value != "new" {
		t.Fatalf("wrong current references: %+v", identity.References)
	}
	if strings.Contains(fmt.Sprint(identity), "secret") {
		t.Fatal("tool body leaked into identity")
	}
}

func TestReferencesAreBoundedAndDeduplicated(t *testing.T) {
	r := referenceSet{}
	for i := 0; i < 2000; i++ {
		r.add("tool_call", "produced", fmt.Sprintf("call-%d", i))
	}
	if len(r.items) != 512 || r.issue != "link_limit" {
		t.Fatalf("reference limit not enforced: %d %s", len(r.items), r.issue)
	}
	r = referenceSet{}
	for range 2000 {
		r.add("tool_call", "produced", "same")
	}
	if len(r.items) != 1 || r.issue != "" {
		t.Fatal("duplicate observations exhausted reference budget")
	}
}

func TestCommentaryIsRemovedWhenPhaseArrivesLate(t *testing.T) {
	o := NewObserver("responses", 1024)
	events := []string{
		`{"type":"response.output_text.delta","output_index":0,"delta":"progress-secret"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","phase":"commentary","content":[{"type":"output_text","text":"progress-secret"}]}}`,
		`{"type":"response.output_text.delta","output_index":0,"delta":"more-secret"}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","phase":"final_answer","content":[]}}`,
		`{"type":"response.output_text.delta","output_index":1,"delta":"final"}`,
		`{"type":"response.completed","response":{"id":"resp-final","status":"completed","output":[]}}`,
	}
	for _, event := range events {
		o.Event([]byte(event))
	}
	parts := o.OutputParts()
	if joined(parts) != "final" || len(parts) != 1 || parts[0].Phase != "final_answer" || o.CompletionEvidence() != "final_phase" {
		t.Fatalf("wrong final output: %+v, evidence=%s", parts, o.CompletionEvidence())
	}
	if strings.Contains(joined(o.Content.Parts()), "secret") {
		t.Fatal("commentary remained in capture memory")
	}
}

func TestFinalPhaseSelectsOnlyFinalBody(t *testing.T) {
	o := NewObserver("responses", 1024)
	o.JSON([]byte(`{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"unconfirmed-progress"}]},{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"answer"}]}]}`))
	if joined(o.OutputParts()) != "answer" || o.CompletionEvidence() != "final_phase" {
		t.Fatal("unclassified text was presented as final")
	}
}

func TestToolsAndCommentaryDoNotConfirmFinalAnswer(t *testing.T) {
	for _, body := range []string{
		`{"status":"completed","output":[{"type":"message","phase":"commentary","content":[{"type":"output_text","text":"working"}]}]}`,
		`{"status":"completed","output":[{"type":"function_call","call_id":"call-1","arguments":"secret"}]}`,
		`{"status":"completed","output":[{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"answer"}]},{"type":"function_call","call_id":"call-1","arguments":"secret"}]}`,
	} {
		o := NewObserver("responses", 1024)
		o.JSON([]byte(body))
		if !o.Completed || o.CompletionEvidence() != "none" {
			t.Fatalf("tool/commentary call became completed answer: %s", body)
		}
	}
}

func TestToolReferencesUseClientVisibleResponse(t *testing.T) {
	o := NewObserver("responses", 1024)
	o.Event([]byte(`{"type":"response.created","response":{"id":"client-response"}}`))
	o.Event([]byte(`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call-1","arguments":"secret"}}`))
	o.Event([]byte(`{"type":"response.completed","response":{"id":"client-response","output":[{"type":"function_call","call_id":"call-1","arguments":"secret"}]}}`))
	refs, issue := o.References()
	if len(refs) != 2 || issue != "" || refs[0].Value != "client-response" || refs[1].Value != "call-1" {
		t.Fatalf("wrong references: %+v, issue=%s", refs, issue)
	}
	if len(o.OutputParts()) != 0 {
		t.Fatal("tool data stored as body")
	}
}

func TestHostedToolDoesNotHideExplicitFinalAnswer(t *testing.T) {
	o := NewObserver("responses", 1024)
	o.JSON([]byte(`{"status":"completed","output":[{"type":"web_search_call","id":"ws-1","status":"completed"},{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"answer"}]}]}`))
	if o.CompletionEvidence() != "final_phase" || joined(o.OutputParts()) != "answer" {
		t.Fatal("completed hosted tool prevented explicit final answer")
	}
}

func TestMessagesStopReasonsRemainDistinct(t *testing.T) {
	for _, tc := range []struct{ reason, evidence string }{{"end_turn", "protocol_end"}, {"tool_use", "none"}, {"pause_turn", "none"}, {"max_tokens", "none"}} {
		o := NewObserver("messages", 1024)
		o.Event([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"visible"}}`))
		o.Event([]byte(`{"type":"message_delta","delta":{"stop_reason":"` + tc.reason + `"}}`))
		o.Event([]byte(`{"type":"message_stop"}`))
		if o.CompletionEvidence() != tc.evidence || o.ProtocolStopReason != tc.reason {
			t.Fatalf("%s: evidence=%s, reason=%s", tc.reason, o.CompletionEvidence(), o.ProtocolStopReason)
		}
	}
}

func TestResponseDoneMarkerCannotInventProtocolCompletion(t *testing.T) {
	o := NewObserver("responses", 1024)
	o.Event([]byte(`{"type":"response.output_item.done","item":{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"partial answer"}]}}`))
	o.Event([]byte(`[DONE]`))
	if o.Completed || o.CompletionEvidence() != "none" {
		t.Fatal("bare SSE end marker became Responses completion")
	}
	o = NewObserver("responses", 1024)
	o.Event([]byte(`{"type":"response.completed","response":{"status":"canceled","output":[]}}`))
	if o.Completed || o.ProtocolStopReason != "canceled" {
		t.Fatal("contradictory canceled status was ignored")
	}
}

func BenchmarkTurnCapture(b *testing.B) {
	bodies := map[string][]byte{
		"ordinary":          []byte(`{"client_metadata":{"thread_id":"thread-1","turn_id":"turn-1"},"input":"请说明重试策略与故障恢复。"}`),
		"tool_continuation": []byte(`{"client_metadata":{"thread_id":"thread-1","turn_id":"turn-1"},"previous_response_id":"resp-1","input":[{"type":"function_call_output","call_id":"call-1","output":"tool result omitted"}]}`),
	}
	for name, body := range bodies {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Input("responses", body, 1<<20)
				ExtractIdentity("responses", body, nil, true)
			}
		})
	}
	b.Run("sse_commentary_final", func(b *testing.B) {
		stream := []byte("data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"message\",\"phase\":\"commentary\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"delta\":\"working\"}\n\ndata: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"type\":\"message\",\"phase\":\"final_answer\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":1,\"delta\":\"answer\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"status\":\"completed\",\"output\":[]}}\n\n")
		b.ReportAllocs()
		for b.Loop() {
			o := NewObserver("responses", 1<<20)
			o.Feed(stream, true)
			o.Finish(true)
			o.OutputParts()
			o.CompletionEvidence()
		}
	})
}
