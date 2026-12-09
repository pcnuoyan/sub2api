package requestcontent

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestIdentityRequiresCompleteExplicitParent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		header string
	}{
		{"flat", `{"client_metadata":{"thread_id":"child","turn_id":"child-turn","x-codex-parent-thread-id":"parent","parent_turn_id":"parent-turn"}}`, ""},
		{"embedded", `{"client_metadata":{"x-codex-turn-metadata":"{\"thread_id\":\"child\",\"turn_id\":\"child-turn\",\"parent_thread_id\":\"parent\",\"parent_turn_id\":\"parent-turn\"}"}}`, ""},
		{"header", `{}`, `{"thread_id":"child","turn_id":"child-turn","parent_thread_id":"parent","parent_turn_id":"parent-turn"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			headers.Set("x-codex-turn-metadata", tc.header)
			identity := ExtractIdentity("responses", []byte(tc.body), headers, true)
			if identity.Conflict || identity.RequestKind != "subagent" || identity.ParentThreadID != "parent" || identity.ParentTurnID != "parent-turn" {
				t.Fatalf("wrong parent identity: %+v", identity)
			}
			if len(identity.References) != 1 || identity.References[0] != (Reference{Kind: "parent_turn", Role: "consumed", Value: "parent-turn", ScopeKind: "thread", ScopeValue: "parent"}) {
				t.Fatalf("parent relation lost its own thread scope: %+v", identity.References)
			}
		})
	}
	for _, body := range []string{
		`{"client_metadata":{"parent_thread_id":"parent"}}`,
		`{"client_metadata":{"parent_turn_id":"parent-turn"}}`,
		`{"client_metadata":{"parent_thread_id":"parent","root_turn_id":"root-turn"}}`,
		`{"client_metadata":{"session_id":"shared","root_turn_id":"root-turn"}}`,
	} {
		identity := ExtractIdentity("responses", []byte(body), nil, true)
		if len(identity.References) != 0 || identity.RequestKind == "subagent" {
			t.Fatalf("incomplete parent identity was guessed: %+v", identity)
		}
	}
}

func TestIdentityRejectsConflictingOrSelfParent(t *testing.T) {
	for _, tc := range []struct{ body, header string }{
		{`{"client_metadata":{"parent_thread_id":"one","parent_turn_id":"turn"}}`, `{"parent_thread_id":"two","parent_turn_id":"turn"}`},
		{`{"client_metadata":{"parent_thread_id":"parent","parent_turn_id":"one"}}`, `{"parent_thread_id":"parent","parent_turn_id":"two"}`},
		{`{"client_metadata":{"thread_id":"self","turn_id":"turn","parent_thread_id":"self","parent_turn_id":"turn"}}`, ""},
		{`{"client_metadata":{"thread_id":"one","parent_thread_id":"parent","parent_turn_id":"turn"}}`, `{"thread_id":"two"}`},
	} {
		headers := http.Header{}
		headers.Set("x-codex-turn-metadata", tc.header)
		identity := ExtractIdentity("responses", []byte(tc.body), headers, true)
		if !identity.Conflict || len(identity.References) != 0 {
			t.Fatalf("unsafe parent relation was emitted: %+v", identity)
		}
	}
}

func TestIdentityParentPreservesExplicitAuxiliaryKind(t *testing.T) {
	body := []byte(`{"client_metadata":{"parent_thread_id":"parent","parent_turn_id":"turn","request_kind":"compaction"}}`)
	identity := ExtractIdentity("responses", body, nil, true)
	if identity.RequestKind != "compaction" || len(identity.References) != 1 {
		t.Fatalf("parent relation erased compaction classification: %+v", identity)
	}
}

func TestIdentityLaterFrameDoesNotInheritParentTurn(t *testing.T) {
	headers := http.Header{}
	headers.Set("x-codex-turn-metadata", `{"thread_id":"child","parent_thread_id":"parent","parent_turn_id":"old"}`)
	identity := ExtractIdentity("responses", []byte(`{"input":"question"}`), headers, false)
	if identity.ParentTurnID != "" || len(identity.References) != 0 {
		t.Fatalf("handshake parent turn leaked into a later frame: %+v", identity)
	}
	identity = ExtractIdentity("responses", []byte(`{"client_metadata":{"parent_turn_id":"new"}}`), headers, false)
	if identity.Conflict || len(identity.References) != 1 || identity.References[0].Value != "new" {
		t.Fatalf("current parent identity was replaced by handshake: %+v", identity)
	}
}

func TestIdentityAcceptsCanonicalMetadataLimit(t *testing.T) {
	for _, size := range []int{4097, MaxTurnMetadataBytes, MaxTurnMetadataBytes + 1} {
		metadata := `{"thread_id":"thread","turn_id":"turn","padding":""}`
		metadata = strings.Replace(metadata, `"padding":""`, `"padding":"`+strings.Repeat("x", size-len(metadata))+`"`, 1)
		if len(metadata) != size {
			t.Fatal("incorrect metadata size in test")
		}
		body, err := json.Marshal(map[string]any{"client_metadata": map[string]string{"x-codex-turn-metadata": metadata}})
		if err != nil {
			t.Fatal(err)
		}
		headers := http.Header{}
		headers.Set("x-codex-turn-metadata", metadata)
		for _, identity := range []Identity{
			ExtractIdentity("responses", body, nil, true),
			ExtractIdentity("responses", []byte(`{}`), headers, true),
		} {
			accepted := identity.ThreadID == "thread" && identity.TurnID == "turn"
			if accepted != (size <= MaxTurnMetadataBytes) {
				t.Fatalf("size %d: wrong metadata limit behavior: %+v", size, identity)
			}
		}
	}
}

func TestIdentityDoesNotPromoteHistoricalItemMetadata(t *testing.T) {
	body := []byte(`{"client_metadata":{"thread_id":"thread","turn_id":"current"},"input":[{"role":"user","id":"item-id","content":"question","internal_chat_message_metadata_passthrough":{"turn_id":"historical","id":"not-a-message-id"}}]}`)
	identity := ExtractIdentity("responses", body, nil, true)
	if identity.Conflict || identity.TurnID != "current" || identity.MessageID != "item-id" {
		t.Fatalf("historical item metadata changed request identity: %+v", identity)
	}
	identity = ExtractIdentity("responses", []byte(`{"input":[{"role":"user","content":"question","internal_chat_message_metadata_passthrough":{"turn_id":"historical","id":"not-a-message-id"}}]}`), nil, true)
	if identity.TurnID != "" || identity.MessageID != "" {
		t.Fatalf("invented request identity from item passthrough: %+v", identity)
	}
}

func TestReferenceDeduplicationIncludesScope(t *testing.T) {
	refs := referenceSet{}
	refs.addScoped("parent_turn", "consumed", "same-turn", "thread", "one")
	refs.addScoped("parent_turn", "consumed", "same-turn", "thread", "two")
	refs.addScoped("parent_turn", "consumed", "same-turn", "thread", "one")
	if len(refs.items) != 2 || refs.issue != "" {
		t.Fatalf("different parent threads were deduplicated: %+v", refs)
	}
}
