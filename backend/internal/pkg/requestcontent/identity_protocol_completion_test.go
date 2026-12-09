package requestcontent

import "testing"

func TestToolProtocolFinalStopConfirmsCompletion(t *testing.T) {
	for _, tc := range []struct{ protocol, body, event string }{
		{"chat_completions", `{"choices":[{"index":0,"message":{"content":"answer"},"finish_reason":"stop"}]}`, `{"choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`},
		{"gemini", `{"candidates":[{"index":0,"content":{"parts":[{"text":"answer"}]},"finishReason":"STOP"}]}`, `{"candidates":[{"index":0,"content":{"parts":[{"text":"answer"}]},"finishReason":"STOP"}]}`},
	} {
		for _, streaming := range []bool{false, true} {
			observer := NewObserver(tc.protocol, 1024)
			if streaming {
				observer.Event([]byte(tc.event))
			} else {
				observer.JSON([]byte(tc.body))
			}
			if observer.CompletionEvidence() != "protocol_end" {
				t.Fatalf("%s streaming=%t: explicit final stop was not confirmed", tc.protocol, streaming)
			}
		}
	}
}

func TestToolProtocolFinalStopRequiresEveryCandidate(t *testing.T) {
	for _, tc := range []struct{ protocol, first, second, complete, unfinished string }{
		{"chat_completions",
			`{"choices":[{"index":0,"delta":{"content":"first"},"finish_reason":"stop"}]}`,
			`{"choices":[{"index":1,"delta":{"content":"second"},"finish_reason":"stop"}]}`,
			`{"choices":[{"index":0,"message":{"content":"first"},"finish_reason":"stop"},{"index":1,"message":{"content":"second"},"finish_reason":"stop"}]}`,
			`{"choices":[{"index":0,"message":{"content":"first"},"finish_reason":"stop"},{"index":1,"message":{"content":"unfinished"}}]}`},
		{"gemini",
			`{"candidates":[{"index":0,"content":{"parts":[{"text":"first"}]},"finishReason":"STOP"}]}`,
			`{"candidates":[{"index":1,"content":{"parts":[{"text":"second"}]},"finishReason":"STOP"}]}`,
			`{"candidates":[{"index":0,"content":{"parts":[{"text":"first"}]},"finishReason":"STOP"},{"index":1,"content":{"parts":[{"text":"second"}]},"finishReason":"STOP"}]}`,
			`{"candidates":[{"index":0,"content":{"parts":[{"text":"first"}]},"finishReason":"STOP"},{"index":1,"content":{"parts":[{"text":"unfinished"}]}}]}`},
	} {
		observer := NewObserver(tc.protocol, 1024)
		observer.ExpectedCandidates = 2
		observer.Event([]byte(tc.first))
		if observer.CompletionEvidence() != "none" {
			t.Fatalf("%s: missing second candidate was treated as final", tc.protocol)
		}
		observer.Event([]byte(tc.second))
		if observer.CompletionEvidence() != "protocol_end" {
			t.Fatalf("%s: completed candidates not recognized", tc.protocol)
		}
		for _, body := range []string{tc.unfinished, tc.complete} {
			observer = NewObserver(tc.protocol, 1024)
			observer.ExpectedCandidates = 2
			observer.JSON([]byte(body))
			want := "none"
			if body == tc.complete {
				want = "protocol_end"
			}
			if observer.CompletionEvidence() != want {
				t.Fatalf("%s JSON: evidence=%s want=%s", tc.protocol, observer.CompletionEvidence(), want)
			}
		}
	}
}

func TestToolProtocolDoesNotConfuseCaptureLimitWithModelStop(t *testing.T) {
	for _, tc := range []struct{ protocol, normal, limited, tools string }{
		{"chat_completions",
			`{"choices":[{"message":{"content":"long answer"},"finish_reason":"stop"}]}`,
			`{"choices":[{"message":{"content":"partial answer"},"finish_reason":"length"}]}`,
			`{"choices":[{"message":{"content":"working","tool_calls":[{"id":"call","type":"function"}]},"finish_reason":"stop"}]}`},
		{"gemini",
			`{"candidates":[{"content":{"parts":[{"text":"long answer"}]},"finishReason":"STOP"}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"partial answer"}]},"finishReason":"MAX_TOKENS"}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"working"},{"functionCall":{"id":"call","name":"tool"}}]},"finishReason":"STOP"}]}`},
	} {
		observer := NewObserver(tc.protocol, 4)
		observer.JSON([]byte(tc.normal))
		if observer.ProtocolStopReason != "stop" || observer.CompletionEvidence() != "protocol_end" || observer.Content.Issue != "content_limit" {
			t.Fatalf("%s: local capture limit changed model completion facts", tc.protocol)
		}
		observer = NewObserver(tc.protocol, 1024)
		observer.JSON([]byte(tc.limited))
		if observer.CompletionEvidence() != "none" || observer.Content.Issue != "output_incomplete" {
			t.Fatalf("%s: model token limit became a final answer", tc.protocol)
		}
		observer = NewObserver(tc.protocol, 1024)
		observer.JSON([]byte(tc.tools))
		if observer.CompletionEvidence() != "none" {
			t.Fatalf("%s: pending tool became a final answer", tc.protocol)
		}
	}
}

func TestToolProtocolNormalCandidateDoesNotOverrideFilteredCandidate(t *testing.T) {
	for _, tc := range []struct{ protocol, body string }{
		{"chat_completions", `{"choices":[{"index":0,"message":{"content":"filtered"},"finish_reason":"content_filter"},{"index":1,"message":{"content":"answer"},"finish_reason":"stop"}]}`},
		{"gemini", `{"candidates":[{"index":0,"content":{"parts":[{"text":"filtered"}]},"finishReason":"SAFETY"},{"index":1,"content":{"parts":[{"text":"answer"}]},"finishReason":"STOP"}]}`},
	} {
		observer := NewObserver(tc.protocol, 1024)
		observer.ExpectedCandidates = 2
		observer.JSON([]byte(tc.body))
		if observer.CompletionEvidence() != "none" || observer.ProtocolStopReason == "stop" {
			t.Fatalf("%s: normal candidate overrode a filtered candidate", tc.protocol)
		}
	}
}
