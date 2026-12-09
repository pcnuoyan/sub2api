package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRequestContentMetadataOnlyKeepsKnownStates 验证元数据只保留固定枚举，不通过扩展字段泄露正文或凭据。
func TestRequestContentMetadataOnlyKeepsKnownStates(t *testing.T) {
	original := RequestRecord{Metadata: map[string]any{"input_state": "tool_continuation", "output_state": "tool_only", "body": "secret", "reasoning": "secret", "authorization": "secret"}}
	cloned := cloneContentRecord(original)
	require.Equal(t, map[string]any{"input_state": "tool_continuation", "output_state": "tool_only"}, cloned.Metadata)
	original.Metadata["input_state"] = "secret"
	require.Equal(t, "tool_continuation", cloned.Metadata["input_state"])
	for _, value := range []any{"secret", map[string]any{"secret": "value"}, true, 1, nil} {
		cloned = cloneContentRecord(RequestRecord{Metadata: map[string]any{"input_state": value, "output_state": value, "input_issue": value}})
		require.Empty(t, cloned.Metadata)
	}
	for _, state := range []string{"captured", "tool_continuation", "assistant_continuation", "empty", "unsupported", "parse_error"} {
		cloned = cloneContentRecord(RequestRecord{Metadata: map[string]any{"input_state": state}})
		require.Equal(t, state, cloned.Metadata["input_state"])
	}
	for _, state := range []string{"captured", "tool_only", "no_visible_output", "incomplete", "parse_error"} {
		cloned = cloneContentRecord(RequestRecord{Metadata: map[string]any{"output_state": state}})
		require.Equal(t, state, cloned.Metadata["output_state"])
	}
	for _, issue := range []string{"invalid_json", "invalid_input_shape", "invalid_input_item", "unknown_item_type", "invalid_message_content", "unsupported_content_part", "input_reference_unavailable"} {
		cloned = cloneContentRecord(RequestRecord{Metadata: map[string]any{"input_issue": issue}})
		require.Equal(t, issue, cloned.Metadata["input_issue"])
	}
}
