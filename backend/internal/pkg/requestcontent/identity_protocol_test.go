package requestcontent

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestToolInputReferencesRequireCurrentExplicitThread(t *testing.T) {
	for _, tc := range []struct{ protocol, body string }{
		{"chat_completions", `{"messages":[{"role":"tool","tool_call_id":"old","content":"old-secret"},{"role":"assistant","content":"working"},{"role":"tool","tool_call_id":"current","content":"current-secret"}]}`},
		{"messages", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"old","content":"old-secret"}]},{"role":"assistant","content":[]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"current","content":"current-secret"}]}]}`},
		{"gemini", `{"contents":[{"role":"user","parts":[{"functionResponse":{"id":"old","name":"same-name","response":{"value":"old-secret"}}}]},{"role":"model","parts":[]},{"role":"user","parts":[{"functionResponse":{"id":"current","name":"same-name","response":{"value":"current-secret"}}}]}]}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			headers := http.Header{}
			headers.Set("thread-id", "explicit-thread")
			identity := ExtractIdentity(tc.protocol, []byte(tc.body), headers, true)
			expected := Reference{Kind: "tool_call", Role: "consumed", Value: "current", ScopeKind: "thread", ScopeValue: "explicit-thread"}
			if len(identity.References) != 1 || identity.References[0] != expected {
				t.Fatalf("wrong current scoped reference: %+v", identity)
			}
			if strings.Contains(fmt.Sprint(identity), "secret") || strings.Contains(fmt.Sprint(identity), "same-name") {
				t.Fatal("tool content was included in identity")
			}
			headers.Del("thread-id")
			headers.Set("session-id", "shared-session")
			identity = ExtractIdentity(tc.protocol, []byte(tc.body), headers, true)
			if len(identity.References) != 0 {
				t.Fatalf("tool references used an absent or session-only scope: %+v", identity)
			}
		})
	}
}

func TestToolInputReferencesDoNotGuessIDsOrUseConflictingThreads(t *testing.T) {
	for _, tc := range []struct{ protocol, body string }{
		{"chat_completions", `{"messages":[{"role":"function","name":"tool-name","content":"result"}]}`},
		{"messages", `{"messages":[{"role":"user","content":[{"type":"tool_result","name":"tool-name","content":"result"}]}]}`},
		{"gemini", `{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"tool-name","response":{}}}]}]}`},
	} {
		headers := http.Header{}
		headers.Set("thread-id", "thread")
		if identity := ExtractIdentity(tc.protocol, []byte(tc.body), headers, true); len(identity.References) != 0 {
			t.Fatalf("%s: guessed call ID: %+v", tc.protocol, identity)
		}
	}
	headers := http.Header{}
	headers.Set("thread-id", "header-thread")
	body := []byte(`{"client_metadata":{"thread_id":"body-thread"},"messages":[{"role":"tool","tool_call_id":"call","content":"result"}]}`)
	if identity := ExtractIdentity("chat_completions", body, headers, true); !identity.Conflict || len(identity.References) != 0 {
		t.Fatalf("conflicting thread produced a usable relation: %+v", identity)
	}
}

func TestToolOutputReferencesMatchProtocolIDs(t *testing.T) {
	for _, tc := range []struct {
		protocol, body string
		events         []string
	}{
		{"chat_completions", `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call","type":"function","function":{"name":"name-secret","arguments":"arguments-secret"}}]},"finish_reason":"tool_calls"}]}`, []string{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call","type":"function","function":{"name":"name-secret","arguments":"arguments-secret"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"more-secret"}}]},"finish_reason":"tool_calls"}]}`,
		}},
		{"messages", `{"id":"message","content":[{"type":"tool_use","id":"call","name":"name-secret","input":{"value":"arguments-secret"}}],"stop_reason":"tool_use"}`, []string{
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call","name":"name-secret","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"arguments-secret"}}`,
		}},
		{"gemini", `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"call","name":"name-secret","args":{"value":"arguments-secret"}}}]}}]}`, []string{
			`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"call","name":"name-secret","args":{"value":"arguments-secret"}}}]}}]}`,
		}},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			for _, streaming := range []bool{false, true} {
				observer := NewObserver(tc.protocol, 1024)
				if streaming {
					for _, event := range tc.events {
						observer.Event([]byte(event))
					}
				} else {
					observer.JSON([]byte(tc.body))
				}
				refs, issue := observer.References()
				if len(refs) != 1 || refs[0] != (Reference{Kind: "tool_call", Role: "produced", Value: "call"}) || issue != "" {
					t.Fatalf("streaming=%t: wrong tool output reference: %+v, %s", streaming, refs, issue)
				}
				if strings.Contains(fmt.Sprint(refs), "secret") || len(observer.OutputParts()) != 0 {
					t.Fatal("tool metadata or arguments leaked into stored content")
				}
			}
		})
	}
}
