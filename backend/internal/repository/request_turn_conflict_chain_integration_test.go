package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// addTurnChainCall 只处理指定调用，让引用复验与清理的执行顺序由用例控制。
func addTurnChainCall(t *testing.T, repo *requestContentRepository, rec service.RequestRecord) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := repo.Begin(ctx, &rec, nil)
	require.NoError(t, err)
	finishTurnFixture(t, repo, id, rec, "链路上的回复")
	require.NoError(t, repo.aggregateTurnRecord(ctx, id))
	return id
}

// addTurnChainParent 让不同主提问下的父代理使用同一嵌套身份。
func addTurnChainParent(t *testing.T, repo *requestContentRepository, user int64, turn string) int64 {
	t.Helper()
	parent := parentTurnFixtureRecord(user, "auxiliary", "nested", "task")
	parent.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", turn)}
	return addTurnChainCall(t, repo, parent)
}

// TestRequestTurnPostgresConflictChain 验证来源变为冲突时，已有的下游回复会失效，新引用也不能沿用旧归属。
func TestRequestTurnPostgresConflictChain(t *testing.T) {
	for _, tc := range []struct {
		name              string
		tool, relay, late bool
	}{
		{name: "existing_response"},
		{name: "new_response", late: true},
		{name: "existing_tool", tool: true},
		{name: "new_tool", tool: true, late: true},
		{name: "response_via_auxiliary", relay: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := turnIntegrationRepo(t)
			ctx := context.Background()
			const user = 731
			_, rootID, first := parentTurnFixtureRoot(t, repo, user, "main", "first")
			_, secondID, second := parentTurnFixtureRoot(t, repo, user, "main", "second")
			_, otherID, other := parentTurnFixtureRoot(t, repo, user, "main", "other")
			addTurnChainParent(t, repo, user, "first")
			worker := parentTurnFixtureRecord(user, "auxiliary", "shared", "step")
			worker.Links = []service.RequestRecordLink{parentTurnFixtureLink("nested", "task")}
			if tc.tool {
				worker.Links = append(worker.Links, orderTurnTool("produced", "worker-tool"))
			} else {
				worker.ClientResponseID = turnStringPointer("worker-result")
			}
			workerID := addTurnChainCall(t, repo, worker)
			linked, err := repo.Get(ctx, workerID)
			require.NoError(t, err)
			require.Equal(t, "linked", linked.AssociationState)
			require.Equal(t, &first.ID, linked.TurnID)

			// 辅助中继自身不参与主回复判定，必须沿已有引用继续通知其下游。
			var relayID int64
			reply := orderTurnReply(user, "worker-result")
			reply.OriginalThreadID = worker.OriginalThreadID
			if tc.relay {
				relay := parentTurnFixtureRecord(user, "auxiliary", "shared", "relay")
				relay.PreviousResponseID = worker.ClientResponseID
				relay.ClientResponseID = turnStringPointer("relay-result")
				relayID = addTurnChainCall(t, repo, relay)
				reply.PreviousResponseID = relay.ClientResponseID
			}
			if tc.tool {
				reply.PreviousResponseID = nil
				reply.Links = []service.RequestRecordLink{orderTurnTool("consumed", "worker-tool")}
			}
			var replyID int64
			if !tc.late {
				replyID = addTurnChainCall(t, repo, reply)
				before, err := repo.GetTurn(ctx, first.ID)
				require.NoError(t, err)
				require.Equal(t, &replyID, before.FinalRecordID)
			}

			// 第二条父调用与第一条复用同一嵌套身份，但实际属于另一提问。
			addTurnChainParent(t, repo, user, "second")
			aggregateTurnFixture(t, repo)
			source, err := repo.Get(ctx, workerID)
			require.NoError(t, err)
			require.Equal(t, "conflict", source.AssociationState)
			if tc.late {
				replyID = addTurnChainCall(t, repo, reply)
				aggregateTurnFixture(t, repo)
			}
			if tc.relay {
				relay, err := repo.Get(ctx, relayID)
				require.NoError(t, err)
				require.NotEqual(t, "linked", relay.AssociationState)
			}
			child, err := repo.Get(ctx, replyID)
			require.NoError(t, err)
			require.NotEqual(t, "linked", child.AssociationState)
			if tc.late {
				require.Nil(t, child.TurnID, "新续轮不能继承冲突来源的旧提问")
			}
			detail, err := repo.TurnDetail(ctx, first.ID)
			require.NoError(t, err)
			require.Equal(t, &rootID, detail.Turn.InputRecordID)
			require.NotEqual(t, &replyID, detail.Turn.FinalRecordID)
			if detail.FinalOutput != nil {
				require.Equal(t, rootID, detail.FinalOutput.RecordID)
			}
			if detail.UnconfirmedOutput != nil {
				require.Equal(t, rootID, detail.UnconfirmedOutput.RecordID)
			}
			candidates, err := repo.TurnOutputCandidates(ctx, first.ID, "")
			require.NoError(t, err)
			require.Len(t, candidates.Items, 1)
			require.Equal(t, rootID, candidates.Items[0].RecordID)
			_, err = repo.TurnContents(ctx, first.ID, "output", replyID, "")
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			assertParentTurnPrimary(t, repo, second.ID, secondID, 2, 0)
			assertParentTurnPrimary(t, repo, other.ID, otherID, 1, 0)
			done, summaries, err := repo.AggregateTurnBatch(ctx, 50)
			require.NoError(t, err)
			require.Zero(t, done)
			require.Zero(t, summaries)
		})
	}
}

// TestRequestTurnPostgresAuxiliarySourceCleanup 验证工具来源删除导致辅助调用被清理时，父提问计数与可见明细同步恢复。
func TestRequestTurnPostgresAuxiliarySourceCleanup(t *testing.T) {
	repo, _ := turnIntegrationRepo(t)
	ctx := context.Background()
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 732, "main", "first")
	aux := parentTurnFixtureRecord(732, "auxiliary", "shared", "aux")
	aux.Links = []service.RequestRecordLink{
		parentTurnFixtureLink("main", "first"),
		orderTurnTool("consumed", "missing"),
		orderTurnTool("produced", "result"),
	}
	id := addTurnChainCall(t, repo, aux)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 1)

	// 辅助调用已通过父轮次关联。工具来源稍后出现，在下一批复验前被删除。
	source := parentTurnFixtureRecord(732, "auxiliary", "shared", "other")
	source.Links = []service.RequestRecordLink{orderTurnTool("produced", "missing")}
	sourceID, err := repo.Begin(ctx, &source, nil)
	require.NoError(t, err)
	finishTurnFixture(t, repo, sourceID, source, "工具来源")
	require.NoError(t, repo.Delete(ctx, sourceID))
	aggregateTurnFixture(t, repo)
	_, err = repo.Get(ctx, id)
	require.ErrorIs(t, err, service.ErrRequestContentNotFound)
	details, err := repo.TurnCalls(ctx, turn.ID, 1, 20)
	require.NoError(t, err)
	require.Len(t, details.Items, 1)
	require.Equal(t, rootID, details.Items[0].ID)
	require.NotNil(t, details.Total)
	require.EqualValues(t, 1, *details.Total)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, *details.Total, 0)
	current, err := repo.GetTurn(ctx, turn.ID)
	require.NoError(t, err)
	require.True(t, current.LastEventAt.Equal(turn.LastEventAt))
}

// TestRequestTurnPostgresMixedSourceCleanup 验证一个工具来源已删除、另一个来源冲突时，
// 两种引用顺序均会清理辅助正文并更新统计，且不会影响独立的主回复。
func TestRequestTurnPostgresMixedSourceCleanup(t *testing.T) {
	for _, tc := range []struct{ name, first, second string }{
		{"deleted_first", "removed", "duplicate"},
		{"conflict_first", "duplicate", "removed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			const user = 736
			_, rootID, turn := parentTurnFixtureRoot(t, repo, user, "main", "first")
			worker := parentTurnFixtureRecord(user, "auxiliary", "shared", "worker")
			worker.Links = []service.RequestRecordLink{
				parentTurnFixtureLink("main", "first"),
				orderTurnTool("consumed", tc.first), orderTurnTool("consumed", tc.second),
			}
			id := addTurnChainCall(t, repo, worker)
			assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 0)
			for _, step := range []string{"removed", "one", "two"} {
				source := parentTurnFixtureRecord(user, "auxiliary", "shared", step)
				key := "duplicate"
				if step == "removed" {
					key = step
				}
				source.Links = []service.RequestRecordLink{orderTurnTool("produced", key)}
				sid, err := repo.Begin(ctx, &source, nil)
				require.NoError(t, err)
				finishTurnFixture(t, repo, sid, source, "工具来源")
				if step == "removed" {
					require.NoError(t, repo.Delete(ctx, sid))
				}
			}
			aggregateTurnFixture(t, repo)
			var cleaned bool
			require.NoError(t, db.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM request_record_contents WHERE record_id=$1)
				FROM request_records WHERE id=$1`, id).Scan(&cleaned))
			require.True(t, cleaned)
			assertParentTurnPrimary(t, repo, turn.ID, rootID, 1, 0)
		})
	}
}

// TestRequestTurnPostgresNestedParentCleanup 验证周期清理移除孙代理后，仍存活的提问也会重算汇总。
func TestRequestTurnPostgresNestedParentCleanup(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	const user = 733
	_, rootID, first := parentTurnFixtureRoot(t, repo, user, "main", "first")
	_, secondID, second := parentTurnFixtureRoot(t, repo, user, "main", "second")
	parentID := addTurnChainParent(t, repo, user, "first")
	before, err := repo.GetTurn(ctx, first.ID)
	require.NoError(t, err)
	worker := parentTurnFixtureRecord(user, "auxiliary", "shared", "step")
	worker.StartedAt = before.LastEventAt
	worker.ExpiresAt, worker.DefaultRetentionDays = nil, nil
	worker.Links = []service.RequestRecordLink{
		parentTurnFixtureLink("nested", "task"),
		orderTurnTool("produced", "worker-tool"),
	}
	workerID := addTurnChainCall(t, repo, worker)
	assertParentTurnPrimary(t, repo, first.ID, rootID, 3, 1)
	withWorker, err := repo.GetTurn(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, withWorker.LastEventAt.After(before.LastEventAt))

	// 在冲突复验前删除第二条提问，确保孙代理由周期清理移除，而非归组任务直接移除。
	addTurnChainParent(t, repo, user, "second")
	assertParentTurnPrimary(t, repo, second.ID, secondID, 2, 0)
	require.NoError(t, repo.DeleteTurn(ctx, second.ID))
	cleaned, err := repo.Cleanup(ctx, 500)
	require.NoError(t, err)
	require.EqualValues(t, 1, cleaned)
	var deleted bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL FROM request_records WHERE id=$1`, workerID).Scan(&deleted))
	require.True(t, deleted)
	aggregateTurnFixture(t, repo)

	calls, err := repo.TurnCalls(ctx, first.ID, 1, 20)
	require.NoError(t, err)
	require.NotNil(t, calls.Total)
	require.EqualValues(t, 2, *calls.Total)
	require.Len(t, calls.Items, 2)
	require.ElementsMatch(t, []int64{rootID, parentID}, []int64{calls.Items[0].ID, calls.Items[1].ID})
	assertParentTurnPrimary(t, repo, first.ID, rootID, *calls.Total, 0)
	after, err := repo.GetTurn(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, after.LastEventAt.Equal(before.LastEventAt))
}
