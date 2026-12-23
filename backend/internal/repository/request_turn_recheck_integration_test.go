package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

// replayTurnRecheck 仅在当前用例的隔离 schema 中重放升级脚本。
func replayTurnRecheck(t *testing.T, repo *requestContentRepository) {
	t.Helper()
	for _, file := range []string{"900012_custom_request_turn_recheck.sql", "900013_custom_request_turn_recovery.sql"} {
		body, err := migrations.FS.ReadFile(file)
		require.NoError(t, err)
		_, err = repo.db.Exec(string(body))
		require.NoError(t, err, file)
	}
}

// TestRequestTurnPostgresRecheckConflictMigration 验证升级时只唤醒旧冲突的直接引用，再由后台撤销多跳下游的错误回复。
func TestRequestTurnPostgresRecheckConflictMigration(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	const user = 734
	_, rootID, first := parentTurnFixtureRoot(t, repo, user, "main", "first")
	worker := parentTurnFixtureRecord(user, "auxiliary", "shared", "worker")
	worker.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first")}
	worker.ClientResponseID = turnStringPointer("worker-result")
	workerID := addTurnChainCall(t, repo, worker)
	relay := parentTurnFixtureRecord(user, "auxiliary", "shared", "relay")
	relay.PreviousResponseID = worker.ClientResponseID
	relay.ClientResponseID = turnStringPointer("relay-result")
	relayID := addTurnChainCall(t, repo, relay)
	reply := orderTurnReply(user, "relay-result")
	reply.OriginalThreadID = relay.OriginalThreadID
	replyID := addTurnChainCall(t, repo, reply)
	before, err := repo.GetTurn(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, &replyID, before.FinalRecordID)

	// 旧版只更新冲突来源，保留原 turn_id，下游引用和最终回复都未撤销。
	_, err = db.ExecContext(ctx, `UPDATE request_records SET association_state='conflict',
		association_reason='source_conflict' WHERE id=$1`, workerID)
	require.NoError(t, err)
	replayTurnRecheck(t, repo)
	var directOnly bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM request_record_links WHERE record_id=$1 AND target_record_id=$2
			AND relation_state='pending' AND retry_after<=NOW())
		AND EXISTS (SELECT 1 FROM request_record_links WHERE record_id=$3 AND target_record_id=$1
			AND relation_state='resolved' AND retry_after IS NULL)`, relayID, workerID, replyID).Scan(&directOnly))
	require.True(t, directOnly)
	aggregateTurnFixture(t, repo)
	for _, id := range []int64{relayID, replyID} {
		rec, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "conflict", rec.AssociationState)
		require.Equal(t, turnStringPointer("source_conflict"), rec.AssociationReason)
	}
	after, err := repo.GetTurn(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, &rootID, after.InputRecordID)
	require.NotEqual(t, &replyID, after.FinalRecordID)
	_, err = repo.TurnContents(ctx, first.ID, "output", replyID, "")
	require.ErrorIs(t, err, service.ErrRequestContentNotFound)
	replayTurnRecheck(t, repo)
	backlog, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.Equal(t, service.RequestTurnBacklog{}, backlog)
}

// TestRequestTurnPostgresRecheckDeletedSource 验证旧辅助来源被清理后，
// 升级会立即撤销直接或经中继采信的回复，原调用正文、其他提问及已有退避不受影响。
func TestRequestTurnPostgresRecheckDeletedSource(t *testing.T) {
	for _, name := range []string{"direct", "relay_with_backoff"} {
		t.Run(name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			const user = 736
			_, rootID, turn := parentTurnFixtureRoot(t, repo, user, "main", "first")
			_, otherRootID, other := parentTurnFixtureRoot(t, repo, user, "main", "other")
			worker := parentTurnFixtureRecord(user, "auxiliary", "shared", "worker")
			worker.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first"), orderTurnTool("consumed", "missing")}
			worker.ClientResponseID = turnStringPointer("worker-result")
			workerID := addTurnChainCall(t, repo, worker)
			previous := "worker-result"
			var consumers []int64
			deferred := name == "relay_with_backoff"
			if deferred {
				relay := parentTurnFixtureRecord(user, "auxiliary", "shared", "relay")
				relay.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first"), orderTurnTool("consumed", "relay-missing")}
				relay.PreviousResponseID = worker.ClientResponseID
				relay.ClientResponseID = turnStringPointer("relay-result")
				consumers = append(consumers, addTurnChainCall(t, repo, relay))
				previous = "relay-result"
			}
			reply := orderTurnReply(user, previous)
			reply.OriginalThreadID = worker.OriginalThreadID
			replyID := addTurnChainCall(t, repo, reply)
			consumers = append(consumers, replyID)
			before, err := repo.GetTurn(ctx, turn.ID)
			require.NoError(t, err)
			require.Equal(t, &replyID, before.FinalRecordID)

			// 旧版只清除来源本身，未撤销其下游。模拟已修正计数和正在退避的两种历史状态。
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer tx.Rollback()
			require.NoError(t, tombstoneRecords(ctx, tx, []int64{workerID}))
			var retryAt, waitingSince time.Time
			if deferred {
				require.NoError(t, tx.QueryRowContext(ctx, `UPDATE request_turns SET
					recompute_pending_at=NOW()+INTERVAL '1 hour',recompute_waiting_since=NOW()-INTERVAL '8 minutes'
					WHERE id=$1 RETURNING recompute_pending_at,recompute_waiting_since`, turn.ID).Scan(&retryAt, &waitingSince))
				_, err = tx.ExecContext(ctx, `UPDATE request_record_links SET relation_state='pending',retry_after=NOW()
					WHERE record_id=$1 AND target_record_id=$2`, consumers[0], workerID)
			} else {
				_, err = tx.ExecContext(ctx, `UPDATE request_turns SET call_count=call_count-1 WHERE id=$1`, turn.ID)
			}
			require.NoError(t, err)
			require.NoError(t, tx.Commit())
			replayTurnRecheck(t, repo)
			pending, err := repo.GetTurn(ctx, turn.ID)
			require.NoError(t, err)
			require.Nil(t, pending.FinalRecordID, "汇总退避期间也不能继续展示失效回复")
			require.Greater(t, pending.AggregateVersion, before.AggregateVersion)
			if deferred {
				var preserved bool
				require.NoError(t, db.QueryRowContext(ctx, `SELECT recompute_pending_at=$2 AND recompute_waiting_since=$3
					FROM request_turns WHERE id=$1`, turn.ID, retryAt, waitingSince).Scan(&preserved))
				require.True(t, preserved)
				_, err = db.ExecContext(ctx, `UPDATE request_turns SET recompute_pending_at=NOW() WHERE id=$1`, turn.ID)
				require.NoError(t, err)
				// 另一个工具引用重试时，不应沿已隔离的来源清除中继正文。
				advanceOrderRetry(t, db, consumers[0])
			} else {
				// 模拟迟到的完成事件产生新版本，确认再次归组也保留原始回复。
				_, err = db.ExecContext(ctx, `UPDATE request_records SET data_version=data_version+1 WHERE id=$1`, replyID)
				require.NoError(t, err)
			}
			calls, summaries, err := repo.AggregateTurnBatch(ctx, 50)
			require.NoError(t, err)
			require.Equal(t, 1, calls)
			require.Equal(t, 1, summaries)
			_, err = repo.Get(ctx, workerID)
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			for _, id := range consumers {
				rec, err := repo.Get(ctx, id)
				require.NoError(t, err)
				require.Equal(t, &turn.ID, rec.TurnID)
				require.Equal(t, "conflict", rec.AssociationState)
				require.Equal(t, turnStringPointer("source_conflict"), rec.AssociationReason)
				page, err := repo.Contents(ctx, id, "output", "")
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				require.Equal(t, turnStringPointer("链路上的回复"), page.Items[0].TextContent)
			}
			after, err := repo.TurnDetail(ctx, turn.ID)
			require.NoError(t, err)
			require.Equal(t, &rootID, after.Turn.InputRecordID)
			require.EqualValues(t, len(consumers)+1, after.Turn.CallCount)
			require.Nil(t, after.Turn.FinalRecordID)
			require.Nil(t, after.FinalOutput)
			_, err = repo.TurnContents(ctx, turn.ID, "output", replyID, "")
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)

			replayTurnRecheck(t, repo)
			backlog, err := repo.TurnBacklog(ctx)
			require.NoError(t, err)
			require.Equal(t, service.RequestTurnBacklog{}, backlog)
			again, err := repo.GetTurn(ctx, turn.ID)
			require.NoError(t, err)
			require.Equal(t, after.Turn.AggregateVersion, again.AggregateVersion)
			assertParentTurnPrimary(t, repo, other.ID, otherRootID, 1, 0)

			if deferred {
				// 隔离只保护原有失效引用。另一个独立工具来源被删除时仍要清理中继。
				source := parentTurnFixtureRecord(user, "auxiliary", "shared", "independent")
				source.Links = []service.RequestRecordLink{orderTurnTool("produced", "relay-missing")}
				sourceID, err := repo.Begin(ctx, &source, nil)
				require.NoError(t, err)
				require.NoError(t, repo.Delete(ctx, sourceID))
				aggregateTurnFixture(t, repo)
				_, err = repo.Get(ctx, consumers[0])
				require.ErrorIs(t, err, service.ErrRequestContentNotFound)
				_, err = repo.Get(ctx, replyID)
				require.NoError(t, err)
			}
		})
	}
}

// TestRequestTurnPostgresRecheckSummaryMigration 验证旧删除标记只触发缺失的汇总任务，重放时保留正确结果和已有的失败退避。
func TestRequestTurnPostgresRecheckSummaryMigration(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	const user = 735
	_, rootID, stale := parentTurnFixtureRoot(t, repo, user, "main", "stale")
	_, _, deferred := parentTurnFixtureRoot(t, repo, user, "main", "deferred")
	var removed []int64
	for _, name := range []string{"stale", "deferred"} {
		aux := parentTurnFixtureRecord(user, "auxiliary", "shared", name)
		aux.Links = []service.RequestRecordLink{
			parentTurnFixtureLink("main", name),
			orderTurnTool("produced", "tool-"+name),
		}
		removed = append(removed, addTurnChainCall(t, repo, aux))
	}
	assertParentTurnPrimary(t, repo, stale.ID, rootID, 2, 1)
	// 模拟旧版只清理正文、没有同步为父提问登记汇总任务。
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, tombstoneRecords(ctx, tx, removed))
	var retryAt, waitingSince time.Time
	require.NoError(t, tx.QueryRowContext(ctx, `UPDATE request_turns SET
		recompute_pending_at=NOW()+INTERVAL '1 hour', recompute_waiting_since=NOW()-INTERVAL '8 minutes'
		WHERE id=$1 RETURNING recompute_pending_at,recompute_waiting_since`, deferred.ID).Scan(&retryAt, &waitingSince))
	require.NoError(t, tx.Commit())

	for _, expected := range []int{1, 0} {
		replayTurnRecheck(t, repo)
		calls, summaries, err := repo.AggregateTurnBatch(ctx, 50)
		require.NoError(t, err)
		require.Zero(t, calls)
		require.Equal(t, expected, summaries)
		assertParentTurnPrimary(t, repo, stale.ID, rootID, 1, 0)
		current, err := repo.GetTurn(ctx, stale.ID)
		require.NoError(t, err)
		require.True(t, current.LastEventAt.Equal(stale.LastEventAt))
		var preserved bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT recompute_pending_at=$2 AND recompute_waiting_since=$3
			FROM request_turns WHERE id=$1`, deferred.ID, retryAt, waitingSince).Scan(&preserved))
		require.True(t, preserved, "迁移不能改写已有重试时间或最长等待起点")
	}
}
