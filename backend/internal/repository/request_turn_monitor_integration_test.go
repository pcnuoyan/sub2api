package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresMonitorMixedSummary 验证同批其他提问持续成功时，失败提问的等待时间仍跨重试、重启累计。
func TestRequestTurnPostgresMonitorMixedSummary(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	_, _, slow := parentTurnFixtureRoot(t, repo, 722, "slow", "first")
	_, _, fast := parentTurnFixtureRoot(t, repo, 722, "fast", "next")
	var since time.Time
	require.NoError(t, db.QueryRow(`UPDATE request_turns SET recompute_pending_at=NOW()-INTERVAL '8 minutes'
		WHERE id=$1 RETURNING recompute_pending_at`, slow.ID).Scan(&since))
	_, err := db.Exec(`CREATE FUNCTION fail_one_summary() RETURNS TRIGGER LANGUAGE plpgsql AS $$
		BEGIN
			IF OLD.external_thread_id='slow' AND NEW.recompute_pending_at IS NULL THEN
				RAISE EXCEPTION '模拟单个提问汇总失败';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_summary BEFORE UPDATE ON request_turns FOR EACH ROW EXECUTE FUNCTION fail_one_summary()`)
	require.NoError(t, err)

	for attempt := range 2 {
		if attempt > 0 {
			// 模拟退避结束，保留真实失败路径写入的等待起点。
			_, err = db.Exec(`UPDATE request_turns SET recompute_pending_at=NOW() WHERE id=$1`, slow.ID)
			require.NoError(t, err)
		}
		_, err = db.Exec(`UPDATE request_turns SET recompute_pending_at=NOW() WHERE id=$1`, fast.ID)
		require.NoError(t, err)
		_, completed, batchErr := repo.AggregateTurnBatch(ctx, 50)
		var failures *service.RequestTurnAggregationError
		require.ErrorAs(t, batchErr, &failures)
		require.Equal(t, 1, failures.Database)
		require.Equal(t, 1, completed)

		// 等待中再次收到了同一提问的主调用和辅助调用，不能覆盖已登记的退避及起点。
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		require.NoError(t, queueTurnSummary(ctx, tx, slow.ID, false))
		require.NoError(t, queueTurnSummary(ctx, tx, slow.ID, true))
		require.NoError(t, tx.Commit())
		repo = &requestContentRepository{db: db}
		var preserved bool
		require.NoError(t, db.QueryRow(`SELECT recompute_pending_at>NOW() AND recompute_waiting_since=$2
			FROM request_turns WHERE id=$1`, slow.ID, since).Scan(&preserved))
		require.True(t, preserved)
		sample, err := repo.TurnBacklog(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 1, sample.PendingSummaries)
		require.GreaterOrEqual(t, sample.OldestPendingSeconds, uint64(480))
	}

	_, err = db.Exec(`DROP TRIGGER fail_summary ON request_turns`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_turns SET recompute_pending_at=NOW() WHERE id=$1`, slow.ID)
	require.NoError(t, err)
	_, completed, err := repo.AggregateTurnBatch(ctx, 50)
	require.NoError(t, err)
	require.Equal(t, 1, completed)
	var cleared bool
	require.NoError(t, db.QueryRow(`SELECT recompute_pending_at IS NULL AND recompute_waiting_since IS NULL
		FROM request_turns WHERE id=$1`, slow.ID).Scan(&cleared))
	require.True(t, cleared)
	sample, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.Equal(t, service.RequestTurnBacklog{}, sample)
}

// TestRequestTurnPostgresMonitor 验证过期、删除、旧版和重复引用不会虚增积压，汇总可单独消退。
func TestRequestTurnPostgresMonitor(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	empty, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.Equal(t, service.RequestTurnBacklog{}, empty)

	_, _, turn := parentTurnFixtureRoot(t, repo, 720, "stats", "turn")
	_, err = db.Exec(`UPDATE request_turns SET recompute_pending_at=NOW()-INTERVAL '3 minutes' WHERE id=$1`, turn.ID)
	require.NoError(t, err)
	queued, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, queued.PendingSummaries)
	require.Zero(t, queued.PendingRecords)
	require.InDelta(t, 180, queued.OldestPendingSeconds, 5)
	calls, summaries, err := repo.AggregateTurnBatch(ctx, 50)
	require.NoError(t, err)
	require.Zero(t, calls)
	require.Equal(t, 1, summaries)

	fresh := seedTurnSchedulerRecords(t, db, 5, true, 450)
	_, err = db.Exec(`UPDATE request_records SET
		call_role=CASE WHEN id=$1 THEN 'root' ELSE call_role END,
		aggregate_retry_after=CASE WHEN id=$1 THEN NOW()+INTERVAL '5 seconds' END,
		deleted_at=CASE WHEN id=$2 THEN NOW() END,
		purge_after=CASE WHEN id=$2 THEN NOW()+INTERVAL '7 days' END,
		retention_source=CASE WHEN id=$3 THEN 'override' ELSE retention_source END,
		expires_at=CASE WHEN id=$3 THEN NOW()-INTERVAL '1 hour' END,
		association_state=CASE WHEN id=$4 THEN 'historical' ELSE association_state END
		WHERE id BETWEEN $1 AND $4`, fresh[0], fresh[1], fresh[2], fresh[3])
	require.NoError(t, err)
	retries := seedTurnSchedulerRecords(t, db, 3, false, 5)
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NOW()+INTERVAL '2 minutes',
		association_reason=CASE WHEN id=$1 THEN 'waiting_aggregation' ELSE 'waiting_root' END
		WHERE id IN ($1,$2)`, retries[1], retries[2])
	require.NoError(t, err)
	// 同一调用有两条到期引用，并且可能同时有新版本。各调用只能统计一次。
	for _, id := range []int64{retries[0], fresh[4], fresh[1], fresh[2], fresh[3]} {
		_, err = db.Exec(`INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,
			ref_role,ref_namespace,ref_value,retry_after,resolve_deadline)
			SELECT $1,1,1,'responses','tool_call','consumed','client','ref-'||i,
				NOW()-INTERVAL '1 minute',NOW()+INTERVAL '1 hour' FROM generate_series(1,2) i`, id)
		require.NoError(t, err)
	}
	value, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, value.PendingRoots)
	require.EqualValues(t, 4, value.PendingRecords)
	require.Zero(t, value.PendingSummaries)
	require.InDelta(t, 450, value.OldestPendingSeconds, 5)
}

// TestRequestTurnPostgresMonitorDeferred 验证跨天复验退避期间不产生虚假的最长等待告警。
func TestRequestTurnPostgresMonitorDeferred(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	rootID := backlogTurnFixture(t, repo, orderTurnRoot(721, "waiting"), true)
	replyID := backlogTurnFixture(t, repo, orderTurnReply(721, "waiting"), false)
	require.NoError(t, repo.associateTurnRecord(ctx, replyID))
	advanceOrderRetry(t, db, replyID)
	require.NoError(t, repo.associateTurnRecord(ctx, replyID))
	_, err := db.Exec(`UPDATE request_records SET updated_at=NOW()-INTERVAL '6 minutes' WHERE id=$1`, replyID)
	require.NoError(t, err)
	v, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, v.PendingRecords)
	require.Less(t, v.OldestPendingSeconds, uint64(10))
	require.NoError(t, repo.associateTurnRecord(ctx, rootID))
	aggregateTurnFixture(t, repo)
	v, err = repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.Equal(t, service.RequestTurnBacklog{}, v)
}

// TestRequestTurnPostgresMonitorRetryLease 验证仅靠轮次身份关联的续轮失败后，领取租约和重启都不重置等待起点。
func TestRequestTurnPostgresMonitorRetryLease(t *testing.T) {
	for _, reason := range []string{"waiting_root", waitingAggregation} {
		t.Run(reason, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			root := parentTurnFixtureRecord(723, "root", "main", "first")
			child := turnFixtureRecord(723, "tool_continuation")
			child.CallRole = "continuation"
			child.OriginalThreadID, child.OriginalTurnID = root.OriginalThreadID, root.OriginalTurnID
			if reason == "waiting_root" {
				// 积压夹具统一回拨 26 小时，本场景保持在正常关联窗口内。
				root.StartedAt = root.StartedAt.Add(25 * time.Hour)
				child.StartedAt = child.StartedAt.Add(25 * time.Hour)
			}
			rootID := backlogTurnFixture(t, repo, root, true)
			childID := backlogTurnFixture(t, repo, child, false)
			require.NoError(t, repo.associateTurnRecord(ctx, childID))
			pending, err := repo.Get(ctx, childID)
			require.NoError(t, err)
			require.Equal(t, turnStringPointer(reason), pending.AssociationReason)
			require.NoError(t, repo.aggregateTurnRecord(ctx, rootID))

			// 正常退避尚未到期时，不能把调用上次更新的时间当作积压起点。
			_, err = db.Exec(`UPDATE request_records SET updated_at=NOW()-INTERVAL '9 minutes',
				aggregate_retry_after=NOW()+INTERVAL '1 minute' WHERE id=$1`, childID)
			require.NoError(t, err)
			deferred, err := repo.TurnBacklog(ctx)
			require.NoError(t, err)
			require.Zero(t, deferred.OldestPendingSeconds)
			_, err = db.Exec(`CREATE FUNCTION fail_retry() RETURNS TRIGGER LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION '模拟续轮归组失败'; END $$;
				CREATE TRIGGER fail_retry BEFORE UPDATE OF association_state ON request_records
				FOR EACH ROW WHEN (OLD.call_role='continuation') EXECUTE FUNCTION fail_retry()`)
			require.NoError(t, err)
			var since time.Time
			require.NoError(t, db.QueryRow(`UPDATE request_records SET aggregate_retry_after=NOW()-INTERVAL '8 minutes'
				WHERE id=$1 RETURNING aggregate_retry_after`, childID).Scan(&since))
			for range 2 {
				_, _, batchErr := repo.AggregateTurnBatch(ctx, 50)
				var failures *service.RequestTurnAggregationError
				require.ErrorAs(t, batchErr, &failures)
				require.Equal(t, 1, failures.Database)
				repo = &requestContentRepository{db: db}
				var preserved bool
				require.NoError(t, db.QueryRow(`SELECT aggregate_retry_after>NOW() AND aggregate_waiting_since=$2
					FROM request_records WHERE id=$1`, childID, since).Scan(&preserved))
				require.True(t, preserved)
				sample, err := repo.TurnBacklog(ctx)
				require.NoError(t, err)
				require.EqualValues(t, 1, sample.PendingRecords)
				require.GreaterOrEqual(t, sample.OldestPendingSeconds, uint64(480))
				advanceOrderRetry(t, db, childID)
			}
			_, err = db.Exec(`DROP TRIGGER fail_retry ON request_records`)
			require.NoError(t, err)
			aggregateTurnFixture(t, repo)
			var cleared bool
			require.NoError(t, db.QueryRow(`SELECT association_state='linked' AND aggregate_retry_after IS NULL
				AND aggregate_waiting_since IS NULL FROM request_records WHERE id=$1`, childID).Scan(&cleared))
			require.True(t, cleared)
			sample, err := repo.TurnBacklog(ctx)
			require.NoError(t, err)
			require.Equal(t, service.RequestTurnBacklog{}, sample)
		})
	}
}
