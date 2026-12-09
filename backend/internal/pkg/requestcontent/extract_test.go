package requestcontent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func joined(parts []Part) string {
	var out strings.Builder
	for _, p := range parts {
		out.WriteString(p.Text)
	}
	return out.String()
}

func TestInputOnlyCurrentUserAndMediaMarkers(t *testing.T) {
	tests := []struct {
		name, protocol, body, want string
		kinds                      []string
	}{
		{"responses", "responses", `{"model":"m","reasoning":{"effort":"ultra"},"instructions":"system-secret","input":[{"role":"user","content":"history-secret"},{"role":"assistant","content":"old-reply"},{"role":"user","content":[{"type":"input_text","text":"本轮"},{"type":"input_image","image_url":"data:image/png;base64,secret"},{"type":"input_file","file_data":"secret"}]}]}`, "本轮", []string{"text", "image", "file"}},
		{"responses-tool", "responses", `{"input":[{"role":"user","content":"history-secret"},{"type":"function_call_output","output":"tool-secret"}]}`, "", nil},
		{"chat", "chat_completions", `{"messages":[{"role":"system","content":"system-secret"},{"role":"user","content":"history-secret"},{"role":"assistant","content":"old"},{"role":"user","content":[{"type":"text","text":"新问题"},{"type":"input_audio","input_audio":{"data":"secret"}}]}]}`, "新问题", []string{"text", "audio"}},
		{"messages", "messages", `{"system":"secret","messages":[{"role":"user","content":"history-secret"},{"role":"assistant","content":[{"type":"thinking","thinking":"secret"}]},{"role":"user","content":[{"type":"tool_result","content":"tool-secret"},{"type":"text","text":"继续"},{"type":"document","source":{"data":"secret"}}]}]}`, "继续", []string{"text", "file"}},
		{"gemini", "gemini", `{"contents":[{"role":"user","parts":[{"text":"history-secret"}]},{"role":"model","parts":[{"text":"old"}]},{"role":"user","parts":[{"text":"你好"},{"thought":true,"text":"thinking-secret"},{"inlineData":{"mimeType":"image/png","data":"secret"}},{"functionResponse":{"response":"secret"}}]}]}`, "你好", []string{"text", "image"}},
		{"direct", "responses", `{"input":"直接问题"}`, "直接问题", []string{"text"}},
		{"assistant-tail", "chat_completions", `{"messages":[{"role":"user","content":"history-secret"},{"role":"assistant","content":"prefix"}]}`, "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Input(tc.protocol, []byte(tc.body), 1024)
			if !r.Valid {
				t.Fatal("valid request rejected")
			}
			parts := r.Content.Parts()
			if got := joined(parts); got != tc.want {
				t.Fatalf("text %q want %q", got, tc.want)
			}
			var kinds []string
			for _, p := range parts {
				kinds = append(kinds, p.Type)
				if p.Type != "text" && p.Text != "" {
					t.Fatal("media retained payload")
				}
			}
			if !reflect.DeepEqual(kinds, tc.kinds) {
				t.Fatalf("kinds %v want %v", kinds, tc.kinds)
			}
		})
	}
}

func TestOutputJSONWhitelist(t *testing.T) {
	tests := []struct{ protocol, body, want string }{
		{"responses", `{"id":"r1","status":"completed","output":[{"type":"reasoning","summary":[{"text":"secret"}]},{"type":"message","role":"assistant","phase":"analysis","content":[{"type":"output_text","text":"secret"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"结果"}]},{"type":"function_call","arguments":"secret"},{"type":"image_generation_call","result":"secret"}]}`, "结果"},
		{"chat_completions", `{"choices":[{"message":{"role":"assistant","reasoning_content":"secret","tool_calls":[{"arguments":"secret"}],"content":"结果","audio":{"data":"secret"}}}]}`, "结果"},
		{"messages", `{"id":"a","content":[{"type":"thinking","thinking":"secret"},{"type":"redacted_thinking","data":"secret"},{"type":"text","text":"结果"},{"type":"tool_use","input":{"data":"secret"}}]}`, "结果"},
		{"gemini", `{"candidates":[{"content":{"parts":[{"thought":true,"text":"secret"},{"text":"结果"},{"functionCall":{"args":"secret"}},{"inlineData":{"mimeType":"image/png","data":"secret"}}]},"finishReason":"STOP"}]}`, "结果"},
	}
	for _, tc := range tests {
		t.Run(tc.protocol, func(t *testing.T) {
			o := NewObserver(tc.protocol, 1024)
			o.JSON([]byte(tc.body))
			if !o.Completed || !o.Terminal || o.Failed {
				t.Fatal("missing successful terminal")
			}
			if got := joined(o.Content.Parts()); got != tc.want {
				t.Fatalf("got %q", got)
			}
			raw, _ := json.Marshal(o.Content.Parts())
			if strings.Contains(string(raw), "secret") {
				t.Fatal("private field leaked")
			}
		})
	}
}

func TestResponsesSSEChunkingSnapshotsAndReasoning(t *testing.T) {
	events := []string{
		`{"type":"response.created","response":{"id":"r1"}}`,
		`{"type":"response.reasoning_text.delta","delta":"secret"}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"你"}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"好"}`,
		`{"type":"response.output_text.done","output_index":0,"content_index":0,"text":"你好"}`,
		`{"type":"response.content_part.done","output_index":0,"content_index":0,"part":{"type":"output_text","text":"你好"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"你好"}]}}`,
		`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"你好"}]}]}}`,
	}
	stream := ": keepalive\r\n\r\n"
	for _, e := range events {
		stream += "event: message\r\ndata: " + e + "\r\n\r\n"
	}
	for _, size := range []int{1, 2, 7, 31, len(stream)} {
		t.Run(string(rune(size)), func(t *testing.T) {
			o := NewObserver("responses", 1024)
			for pos := 0; pos < len(stream); pos += size {
				o.Feed([]byte(stream[pos:min(pos+size, len(stream))]), true)
			}
			o.Finish(true)
			if got := joined(o.Content.Parts()); got != "你好" {
				t.Fatalf("got %q", got)
			}
			if !o.Completed || o.ResponseID != "r1" || o.Content.Issue != "" {
				t.Fatalf("observer %+v", o)
			}
		})
	}
}

func TestStreamingProtocols(t *testing.T) {
	tests := []struct {
		protocol string
		events   []string
		want     string
	}{
		{"chat_completions", []string{`{"choices":[{"index":0,"delta":{"reasoning_content":"secret","content":"你"}}]}`, `{"choices":[{"index":0,"delta":{"content":"好"},"finish_reason":"stop"}]}`, `[DONE]`}, "你好"},
		{"messages", []string{`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"secret"}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"secret"}}`, `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`, `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好"}}`, `{"type":"message_stop"}`}, "你好"},
		{"gemini", []string{`{"candidates":[{"index":0,"content":{"parts":[{"thought":true,"text":"secret"},{"text":"你"}]}}]}`, `{"candidates":[{"index":0,"content":{"parts":[{"text":"好"}]},"finishReason":"STOP"}]}`}, "你好"},
	}
	for _, tc := range tests {
		t.Run(tc.protocol, func(t *testing.T) {
			o := NewObserver(tc.protocol, 1024)
			for _, e := range tc.events {
				o.Event([]byte(e))
			}
			if got := joined(o.Content.Parts()); got != tc.want || !o.Completed {
				t.Fatalf("got %q completed %v", got, o.Completed)
			}
		})
	}
}

func TestTruncationPreservesUTF8PrefixAndCounts(t *testing.T) {
	o := NewObserver("responses", 5)
	for _, s := range []string{"你", "好", "x"} {
		body, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": s})
		o.Event(body)
	}
	p := o.Content.Parts()[0]
	if p.Text != "你" || !utf8.ValidString(p.Text) || !p.Truncated || p.ObservedChars != 3 || p.ObservedBytes != 7 || o.Content.Issue != "content_limit" {
		t.Fatalf("part %+v", p)
	}
	o.Event([]byte(`{"type":"response.output_text.done","text":"你好x"}`))
	if p = o.Content.Parts()[0]; p.ObservedBytes != 7 || p.Text != "你" {
		t.Fatalf("snapshot duplicated count %+v", p)
	}
}

func TestOversizeSSEEventDoesNotPoisonFollowingEvent(t *testing.T) {
	o := NewObserver("responses", 32)
	stream := "data: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"" + strings.Repeat("x", 70000) + "\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"visible\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"
	for i := 0; i < len(stream); i += 19 {
		o.Feed([]byte(stream[i:min(i+19, len(stream))]), true)
	}
	o.Finish(true)
	if joined(o.Content.Parts()) != "visible" || !o.Completed || o.Content.Issue != "event_limit" {
		t.Fatalf("observer %+v", o)
	}
	if len(o.buffer) != 0 || len(o.sseData) != 0 {
		t.Fatal("raw buffer retained")
	}
}

func TestTerminalAndUnknownStates(t *testing.T) {
	for _, event := range []string{"response.done", "response.completed", "response.incomplete", "response.failed", "response.cancelled"} {
		t.Run(event, func(t *testing.T) {
			o := NewObserver("responses", 1024)
			o.Event([]byte(`{"type":"` + event + `","response":{"output":[]}}`))
			o.Event([]byte(`[DONE]`))
			want := event == "response.done" || event == "response.completed"
			if o.Completed != want || !o.Terminal || o.Failed != (event == "response.failed") {
				t.Fatalf("incorrect state %+v", o)
			}
		})
	}
	o := NewObserver("responses", 1024)
	o.JSON([]byte(`{}`))
	if o.Completed || o.Content.Issue != "unsupported_response" {
		t.Fatal("unknown JSON was treated as completion")
	}
	o = NewObserver("responses", 1024)
	o.Event([]byte(`{"type":"response.output_text.delta","delta":"partial"}`))
	o.Finish(true)
	if o.Completed || o.Terminal {
		t.Fatal("disconnect was treated as completion")
	}
}

func TestAnalysisPhaseExcludedEvenWhenSnapshotArrivesLater(t *testing.T) {
	o := NewObserver("responses", 1024)
	o.Event([]byte(`{"type":"response.output_text.delta","output_index":0,"delta":"secret"}`))
	o.Event([]byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","phase":"analysis","content":[{"type":"output_text","text":"secret"}]}}`))
	o.Event([]byte(`{"type":"response.output_text.delta","output_index":0,"delta":"more-secret"}`))
	o.Event([]byte(`{"type":"response.output_text.delta","output_index":1,"delta":"visible"}`))
	if joined(o.Content.Parts()) != "visible" {
		t.Fatal("analysis text retained")
	}
}

func TestMultipleCandidatesRequireAllTerminals(t *testing.T) {
	for _, protocol := range []string{"chat_completions", "gemini"} {
		t.Run(protocol, func(t *testing.T) {
			o := NewObserver(protocol, 1024)
			o.ExpectedCandidates = 2
			first := `{"choices":[{"index":0,"delta":{"content":"one"},"finish_reason":"stop"}]}`
			second := `{"choices":[{"index":1,"delta":{"content":"two"},"finish_reason":null}]}`
			last := `{"choices":[{"index":1,"delta":{},"finish_reason":"stop"}]}`
			if protocol == "gemini" {
				first = `{"candidates":[{"index":0,"content":{"parts":[{"text":"one"}]},"finishReason":"STOP"}]}`
				second = `{"candidates":[{"index":1,"content":{"parts":[{"text":"two"}]}}]}`
				last = `{"candidates":[{"index":1,"finishReason":"STOP"}]}`
			}
			o.Event([]byte(first))
			if o.Completed || o.Terminal {
				t.Fatal("first candidate completed entire request")
			}
			o.Event([]byte(second))
			if o.Completed {
				t.Fatal("active candidate lost")
			}
			o.Event([]byte(last))
			if !o.Completed || !o.Terminal {
				t.Fatal("all candidates did not finish")
			}
		})
	}
	o := NewObserver("chat_completions", 1024)
	o.ExpectedCandidates = 2
	o.Event([]byte(`{"choices":[{"index":0,"delta":{"content":"one"},"finish_reason":"stop"}]}`))
	o.Event([]byte(`[DONE]`))
	if o.Completed {
		t.Fatal("DONE hid a missing candidate")
	}
	if r := Input("chat_completions", []byte(`{"n":2,"messages":[]}`), 1024); r.Candidates != 2 {
		t.Fatal("requested n ignored")
	}
	if r := Input("gemini", []byte(`{"generationConfig":{"candidateCount":3},"contents":[]}`), 1024); r.Candidates != 3 {
		t.Fatal("requested candidateCount ignored")
	}
}
