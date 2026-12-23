package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// recomputeFixtureTurn 在行锁内执行汇总，确认状态更新与待办清除同时提交。
func recomputeFixtureTurn(t *testing.T, repo *requestContentRepository, id int64) *service.RequestTurn {
	t.Helper()
	ctx := context.Background()
	tx, err := repo.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `UPDATE request_turns SET recompute_pending_at=NOW() WHERE id=$1`, id)
	require.NoError(t, err)
	started := time.Now()
	require.NoError(t, recomputeTurn(ctx, tx, id))
	t.Logf("提问汇总耗时 %v", time.Since(started))
	var cleared bool
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT recompute_pending_at IS NULL FROM request_turns WHERE id=$1`, id).Scan(&cleared))
	require.True(t, cleared)
	require.NoError(t, tx.Commit())
	result, err := repo.GetTurn(ctx, id)
	require.NoError(t, err)
	return result
}

// TestRequestTurnPostgresRecomputeLarge 使用七千条辅助调用验证去重、完成证据和末次事件时间。
func TestRequestTurnPostgresRecomputeLarge(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 610, "large-thread", "large-turn")
	last := turn.StartedAt.Add(time.Hour)
	_, err := db.Exec(`WITH added AS (
 INSERT INTO request_records(capture_id,user_id,api_key_id,user_name,api_key_name,protocol,endpoint,transport,stream,
                             started_at,turn_id,association_state,call_role)
 SELECT gen_random_uuid(),610,610,'用户','密钥','responses','/v1/responses','http',false,$2,$1,'linked','auxiliary'
 FROM generate_series(1,7000)
 RETURNING id
)
INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,resolve_deadline)
SELECT id,610,610,'responses','tool_call','produced','client','tool-'||(id%3500),NOW()+INTERVAL '24 hours'
FROM added`, turn.ID, last)
	require.NoError(t, err)

	summary := recomputeFixtureTurn(t, repo, turn.ID)
	require.EqualValues(t, 7001, summary.CallCount)
	require.EqualValues(t, 3500, summary.ToolCallCount)
	require.Equal(t, turn.AggregateVersion+1, summary.AggregateVersion)
	require.True(t, summary.LastEventAt.Equal(last))
	require.Equal(t, "completed", summary.ExecutionState)
	require.Equal(t, "complete", summary.CaptureState)
	require.Equal(t, "single_response", summary.CompletionEvidence)
	require.Equal(t, &rootID, summary.FinalRecordID)

	// 主调用也产出同一工具时，总数不变，但单响应证据已不足。
	_, err = db.Exec(`INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,resolve_deadline)
 VALUES ($1,610,610,'responses','tool_call','produced','client','tool-0',NOW()+INTERVAL '24 hours')`, rootID)
	require.NoError(t, err)
	summary = recomputeFixtureTurn(t, repo, turn.ID)
	require.EqualValues(t, 3500, summary.ToolCallCount)
	require.Equal(t, "unknown", summary.ExecutionState)
	require.Nil(t, summary.FinalRecordID)
	require.Nil(t, summary.CompletedAt)
}

// TestRequestTurnPostgresRecomputeCausality 验证并列候选、重复引用、后继覆盖及未确认来源。
func TestRequestTurnPostgresRecomputeCausality(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 611, "chain-thread", "chain-turn")
	child := turnFixtureRecord(611, "tool_continuation")
	child.CallRole = "continuation"
	childID, err := repo.Begin(context.Background(), &child, nil)
	require.NoError(t, err)
	finishTurnFixture(t, repo, childID, child, "后续输出")
	_, err = db.Exec(`UPDATE request_records SET turn_id=$1,association_state='linked',completion_evidence='final_phase' WHERE id IN ($2,$3)`, turn.ID, rootID, childID)
	require.NoError(t, err)
	summary := recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, turnStringPointer("multiple_final_candidates"), summary.IssueCode)
	require.Nil(t, summary.FinalRecordID)

	_, err = db.Exec(`INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,target_record_id,relation_state,resolve_deadline)
 SELECT $1,611,611,'responses','tool_call','consumed','client','tool-'||i,$2,'resolved',NOW()+INTERVAL '24 hours'
 FROM generate_series(1,3) i`, childID, rootID)
	require.NoError(t, err)
	summary = recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, "completed", summary.ExecutionState)
	require.Equal(t, &childID, summary.FinalRecordID)

	_, err = db.Exec(`UPDATE request_records SET delivery_state='failed' WHERE id=$1`, childID)
	require.NoError(t, err)
	summary = recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, turnStringPointer("final_superseded"), summary.IssueCode)
	require.Nil(t, summary.FinalRecordID)
	require.Nil(t, summary.CompletedAt)
	require.Equal(t, "none", summary.CompletionEvidence)

	_, err = db.Exec(`UPDATE request_record_links SET relation_state='expired' WHERE record_id=$1`, childID)
	require.NoError(t, err)
	summary = recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, turnStringPointer("association_unconfirmed"), summary.IssueCode)
	require.Nil(t, summary.FinalRecordID)

	// 来源明确，但时钟倒序。保留事实并结束汇总，避免负时长违反数据库约束。
	_, err = db.Exec(`UPDATE request_record_links SET relation_state='resolved' WHERE record_id=$1`, childID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_records SET delivery_state='written',started_at=$2::timestamptz-INTERVAL '2 seconds',
		completed_at=$2::timestamptz-INTERVAL '1 second' WHERE id=$1`, childID, turn.StartedAt)
	require.NoError(t, err)
	summary = recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, turnStringPointer("final_time_conflict"), summary.IssueCode)
	require.Equal(t, "unknown", summary.ExecutionState)
	require.Nil(t, summary.FinalRecordID)
	require.Nil(t, summary.CompletedAt)
}

// TestRequestTurnPostgresRecomputeRelaySuccessor 验证辅助中继自身不影响完成状态，
// 但经它继续执行的主调用会撤销旧回复，后续主调用完成后可重新确认最终回复。
func TestRequestTurnPostgresRecomputeRelaySuccessor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		relays []string
	}{
		{"direct", nil},
		{"one_relay", []string{"agent"}},
		{"several_relays", []string{"agent", "worker", "tool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := turnIntegrationRepo(t)
			ctx := context.Background()
			const user = 612
			root := orderTurnRoot(user, "initial")
			rootID, err := repo.Begin(ctx, &root, turnFixtureText("用户提问", "input", ""))
			require.NoError(t, err)
			finishTurnFixture(t, repo, rootID, root, "前序回复")
			require.NoError(t, repo.aggregateTurnRecord(ctx, rootID))
			stored, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, stored.TurnID)
			turnID := *stored.TurnID
			prev := "initial"
			for _, name := range tc.relays {
				relay := orderTurnReply(user, prev)
				relay.CallRole = "auxiliary"
				relay.ClientResponseID = turnStringPointer(name)
				addTurnChainCall(t, repo, relay)
				prev = name
			}
			before, err := repo.GetTurn(ctx, turnID)
			require.NoError(t, err)
			require.Equal(t, &rootID, before.FinalRecordID)
			require.Equal(t, "completed", before.ExecutionState)

			next := orderTurnReply(user, prev)
			next.ClientResponseID = turnStringPointer("waiting")
			next.Links = []service.RequestRecordLink{orderTurnTool("produced", "missing-result")}
			nextID, err := repo.Begin(ctx, &next, nil)
			require.NoError(t, err)
			finishTurnFixture(t, repo, nextID, next, "")
			aggregateTurnFixture(t, repo)
			waiting, err := repo.GetTurn(ctx, turnID)
			require.NoError(t, err)
			require.EqualValues(t, len(tc.relays)+2, waiting.CallCount)
			require.EqualValues(t, 1, waiting.ToolCallCount)
			require.Equal(t, "unknown", waiting.ExecutionState)
			require.Equal(t, turnStringPointer("final_superseded"), waiting.IssueCode)
			require.Nil(t, waiting.FinalRecordID)
			require.Nil(t, waiting.CompletedAt)

			reply := orderTurnReply(user, "waiting")
			reply.Links = []service.RequestRecordLink{orderTurnTool("consumed", "missing-result")}
			replyID := addTurnChainCall(t, repo, reply)
			after, err := repo.GetTurn(ctx, turnID)
			require.NoError(t, err)
			require.Equal(t, &replyID, after.FinalRecordID)
			require.Equal(t, "completed", after.ExecutionState)
			require.Nil(t, after.IssueCode)
		})
	}
}

// TestRequestTurnPostgresRecomputeRelayBounds 模拟历史异常引用，
// 验证跨提问中继不提供因果证据，遇到环路时也不会确认旧回复。
func TestRequestTurnPostgresRecomputeRelayBounds(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	const user = 613
	_, rootID, turn := parentTurnFixtureRoot(t, repo, user, "main", "first")
	_, otherRootID, other := parentTurnFixtureRoot(t, repo, user, "main", "second")
	first := parentTurnFixtureRecord(user, "auxiliary", "worker", "first")
	first.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first")}
	first.ClientResponseID = turnStringPointer("first-result")
	firstID := addTurnChainCall(t, repo, first)
	second := orderTurnReply(user, "first-result")
	second.CallRole = "auxiliary"
	second.ClientResponseID = turnStringPointer("second-result")
	secondID := addTurnChainCall(t, repo, second)
	replyID := addTurnChainCall(t, repo, orderTurnReply(user, "second-result"))
	_, err := db.Exec(`UPDATE request_records SET completion_evidence='final_phase' WHERE id=$1`, rootID)
	require.NoError(t, err)
	valid := recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, &replyID, valid.FinalRecordID)

	// 同一条错误的跨提问路径不能证明两个候选的先后，也不能直接撤销独立的主回复。
	_, err = db.Exec(`UPDATE request_records SET turn_id=$2 WHERE id=$1`, secondID, other.ID)
	require.NoError(t, err)
	ambiguous := recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, turnStringPointer("multiple_final_candidates"), ambiguous.IssueCode)
	require.Nil(t, ambiguous.FinalRecordID)
	_, err = db.Exec(`UPDATE request_records SET delivery_state='failed' WHERE id=$1`, replyID)
	require.NoError(t, err)
	isolated := recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, &rootID, isolated.FinalRecordID)

	_, err = db.Exec(`UPDATE request_records SET turn_id=$2 WHERE id=$1`, secondID, turn.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_record_links SET target_record_id=$2
		WHERE record_id=$1 AND ref_role='consumed'`, firstID, secondID)
	require.NoError(t, err)
	cycle := recomputeFixtureTurn(t, repo, turn.ID)
	require.Equal(t, turnStringPointer("association_unconfirmed"), cycle.IssueCode)
	require.Nil(t, cycle.FinalRecordID)
	assertParentTurnPrimary(t, repo, other.ID, otherRootID, 1, 0)
}
