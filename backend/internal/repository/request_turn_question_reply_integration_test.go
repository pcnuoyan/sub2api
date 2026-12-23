package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresQuestionReply 验证异步确认回执只延续发起确认的那轮提问。
func TestRequestTurnPostgresQuestionReply(t *testing.T) {
	for _, tc := range []struct {
		name      string
		replyTurn string
	}{
		{"same_turn", "original"},
		{"different_turn_without_root", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			// orderTurnTool 的工具引用作用域是 shared 线程。
			root := parentTurnFixtureRecord(751, "root", "shared", "original")
			rootID, err := repo.Begin(ctx, &root, turnFixtureText("请提交并推送", "input", ""))
			require.NoError(t, err)
			root.Links = []service.RequestRecordLink{orderTurnTool("produced", "call_confirm")}
			finishTurnFixture(t, repo, rootID, root, "")
			require.NoError(t, repo.aggregateTurnRecord(ctx, rootID))
			stored, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, stored.TurnID)
			turnID := *stored.TurnID

			reply := turnFixtureRecord(root.UserID, "tool_continuation")
			reply.CallRole = "continuation"
			reply.OriginalThreadID, reply.OriginalTurnID = root.OriginalThreadID, turnStringPointer(tc.replyTurn)
			reply.Metadata["question_reply"] = true
			reply.Links = []service.RequestRecordLink{orderTurnTool("consumed", "call_confirm")}
			replyID, err := repo.Begin(ctx, &reply, nil)
			require.NoError(t, err)
			reply.Links = append(reply.Links, orderTurnTool("produced", "call_push"))
			finishTurnFixture(t, repo, replyID, reply, "")
			require.NoError(t, repo.aggregateTurnRecord(ctx, replyID))
			receipt, err := repo.Get(ctx, replyID)
			require.NoError(t, err)
			waiting, err := repo.GetTurn(ctx, turnID)
			require.NoError(t, err)
			require.Equal(t, "waiting_tool", waiting.ExecutionState)
			require.Equal(t, &rootID, waiting.InputRecordID)
			require.Nil(t, waiting.FinalRecordID)
			if tc.replyTurn != *root.OriginalTurnID {
				// 另一轮尚未创建根提问，不能因工具标识匹配就借用原提问的归属。
				require.Equal(t, "conflict", receipt.AssociationState)
				require.Equal(t, turnStringPointer("source_conflict"), receipt.AssociationReason)
				require.Nil(t, receipt.TurnID)
				require.EqualValues(t, 1, waiting.CallCount)
				require.EqualValues(t, 1, waiting.ToolCallCount)
				return
			}
			require.Equal(t, "linked", receipt.AssociationState)
			require.Equal(t, &turnID, receipt.TurnID)
			require.EqualValues(t, 2, waiting.CallCount)

			final := turnFixtureRecord(root.UserID, "tool_continuation")
			final.CallRole = "continuation"
			final.OriginalThreadID, final.OriginalTurnID = root.OriginalThreadID, root.OriginalTurnID
			final.Links = []service.RequestRecordLink{orderTurnTool("consumed", "call_push")}
			finalID, err := repo.Begin(ctx, &final, nil)
			require.NoError(t, err)
			finishTurnFixture(t, repo, finalID, final, "已提交并推送")
			require.NoError(t, repo.aggregateTurnRecord(ctx, finalID))

			// 确认两段引用都已解析，避免只靠相同轮次标识归组也能通过。
			var resolved int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_record_links
				WHERE ref_kind='tool_call' AND ref_role='consumed' AND relation_state='resolved'
				AND ((record_id=$1 AND target_record_id=$2) OR (record_id=$3 AND target_record_id=$1))`,
				replyID, rootID, finalID).Scan(&resolved))
			require.Equal(t, 2, resolved)
			detail, err := repo.TurnDetail(ctx, turnID)
			require.NoError(t, err)
			require.Equal(t, "completed", detail.Turn.ExecutionState)
			require.Equal(t, "final_phase", detail.Turn.CompletionEvidence)
			require.EqualValues(t, 3, detail.Turn.CallCount)
			require.EqualValues(t, 2, detail.Turn.ToolCallCount)
			require.Equal(t, &rootID, detail.Turn.InputRecordID)
			require.Equal(t, &finalID, detail.Turn.FinalRecordID)
			require.NotNil(t, detail.Input)
			require.NotNil(t, detail.FinalOutput)
			require.Equal(t, rootID, detail.Input.RecordID)
			require.Equal(t, finalID, detail.FinalOutput.RecordID)
			require.NotNil(t, detail.Input.Page)
			require.Len(t, detail.Input.Page.Items, 1)
			require.Equal(t, turnStringPointer("请提交并推送"), detail.Input.Page.Items[0].TextContent)
			require.NotNil(t, detail.FinalOutput.Page)
			require.Len(t, detail.FinalOutput.Page.Items, 1)
			require.Equal(t, turnStringPointer("已提交并推送"), detail.FinalOutput.Page.Items[0].TextContent)
		})
	}
}
