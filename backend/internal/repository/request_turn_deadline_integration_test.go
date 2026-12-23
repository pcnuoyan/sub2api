package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// startBlockedAssociation 等到归组确实被指定事务阻塞后再返回，避免用固定延时猜测并发执行顺序。
func startBlockedAssociation(t *testing.T, ctx context.Context, repo *requestContentRepository, blocker *sql.Tx, id int64) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- repo.associateTurnRecord(ctx, id) }()
	require.Eventually(t, func() bool {
		var blocked bool
		err := blocker.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_locks WHERE NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid))
		)`).Scan(&blocked)
		return err == nil && blocked
	}, 2*time.Second, 10*time.Millisecond, "归组应等待测试持有的行锁")
	return done
}

// TestRequestTurnPostgresDeadlineRecovery 还原旧版跨截止点后没有可领取引用的调用。
// 迁移只能交回正常复验，不能补造登记时间或重新开放已定案的调用。
func TestRequestTurnPostgresDeadlineRecovery(t *testing.T) {
	for _, name := range []string{"registered", "late_registration", "missing_registration", "settled", "deleted", "expired"} {
		t.Run(name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			rootID := backlogTurnFixture(t, repo, orderTurnRoot(734, "old"), true)
			id := crossOrderWindow(t, repo, orderTurnReply(734, "old"), rootID)
			var savedAt time.Time
			require.NoError(t, db.QueryRow(`UPDATE request_record_links SET relation_state='expired',retry_after=NULL,
				target_record_id=CASE WHEN $2='missing_registration' THEN NULL ELSE target_record_id END,
				updated_at=CASE WHEN $2='late_registration' THEN resolve_deadline+INTERVAL '1 second' ELSE updated_at END
				WHERE record_id=$1 AND ref_role='consumed' RETURNING updated_at`, id, name).Scan(&savedAt))
			switch name {
			case "settled":
				_, err := db.Exec(`UPDATE request_records SET association_state='unlinked',association_reason='association_timeout' WHERE id=$1`, id)
				require.NoError(t, err)
			case "deleted":
				require.NoError(t, repo.Delete(ctx, id))
			case "expired":
				_, err := db.Exec(`UPDATE request_records SET expires_at=NOW()-INTERVAL '1 minute',retention_source='override' WHERE id=$1`, id)
				require.NoError(t, err)
			}
			require.NoError(t, repo.aggregateTurnRecord(ctx, rootID))
			before, err := repo.TurnBacklog(ctx)
			require.NoError(t, err)
			require.Zero(t, before.PendingRecords)
			for range 2 {
				replayTurnRecheck(t, repo)
			}
			var pending bool
			var updated time.Time
			require.NoError(t, db.QueryRow(`SELECT relation_state='pending' AND retry_after IS NOT NULL,updated_at
				FROM request_record_links WHERE record_id=$1 AND ref_role='consumed'`, id).Scan(&pending, &updated))
			if name == "settled" || name == "deleted" || name == "expired" {
				require.False(t, pending)
			} else {
				require.True(t, pending)
				require.True(t, savedAt.Equal(updated))
			}
			aggregateTurnFixture(t, repo)
			root, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, root.TurnID)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			if name == "registered" {
				require.Equal(t, &id, turn.FinalRecordID)
			} else {
				require.Equal(t, &rootID, turn.FinalRecordID)
			}
			after, err := repo.TurnBacklog(ctx)
			require.NoError(t, err)
			require.Zero(t, after.PendingRecords)
		})
	}
}

// TestRequestTurnPostgresDeadlineDuringLock 验证已登记续轮在归组事务内跨过截止点后仍可调度。
func TestRequestTurnPostgresDeadlineDuringLock(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rootID := backlogTurnFixture(t, repo, orderTurnRoot(730, "early"), true)
	reply := orderTurnReply(730, "early")
	var deadline time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT clock_timestamp()+INTERVAL '2 seconds'`).Scan(&deadline))
	reply.StartedAt = deadline.Add(-24 * time.Hour)
	expiry := reply.StartedAt.Add(30 * 24 * time.Hour)
	reply.ExpiresAt = &expiry
	id, err := repo.Begin(ctx, &reply, nil)
	require.NoError(t, err)
	finishTurnFixture(t, repo, id, reply, "截止前已登记的回复")
	require.NoError(t, repo.associateTurnRecord(ctx, id))
	advanceOrderRetry(t, db, id)

	// 归组先解析来源再锁调用。确认事务已被本行锁阻塞后，才让数据库时钟越过截止点。
	blocker, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer blocker.Rollback()
	_, err = blocker.ExecContext(ctx, `SELECT id FROM request_records WHERE id=$1 FOR UPDATE`, id)
	require.NoError(t, err)
	done := startBlockedAssociation(t, ctx, repo, blocker, id)
	var before bool
	require.NoError(t, blocker.QueryRowContext(ctx, `SELECT clock_timestamp()<$1`, deadline).Scan(&before))
	require.True(t, before, "本次归组应在截止前等待调用行锁")
	_, err = blocker.ExecContext(ctx, `SELECT pg_sleep_until($1::timestamptz)`, deadline)
	require.NoError(t, err)
	require.NoError(t, blocker.Rollback())
	require.NoError(t, <-done)

	// 不再手工唤醒续轮，确认归组队列和积压快照都能看到它。
	require.NoError(t, repo.aggregateTurnRecord(ctx, rootID))
	sample, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, sample.PendingRecords)
	aggregateTurnFixture(t, repo)
	root, err := repo.Get(ctx, rootID)
	require.NoError(t, err)
	require.NotNil(t, root.TurnID)
	turn, err := repo.GetTurn(ctx, *root.TurnID)
	require.NoError(t, err)
	require.Equal(t, &id, turn.FinalRecordID)
	require.EqualValues(t, 2, turn.CallCount)
}

// TestRequestTurnPostgresDeadlineQueuedParent 验证窗口内登记的唯一父调用可跨窗关联，嵌套代理也允许提前唤醒。
func TestRequestTurnPostgresDeadlineQueuedParent(t *testing.T) {
	for _, name := range []string{"root_ready", "root_queued", "nested_queued"} {
		t.Run(name, func(t *testing.T) {
			repo, _ := turnIntegrationRepo(t)
			ctx := context.Background()
			rootID := backlogTurnFixture(t, repo, parentTurnFixtureRecord(731, "root", "main", "first"), true)
			parentID, thread, step := rootID, "main", "first"
			wantCalls := int64(2)
			if name == "nested_queued" {
				agent := parentTurnFixtureRecord(731, "auxiliary", "agent", "task")
				agent.Links = []service.RequestRecordLink{parentTurnFixtureLink(thread, step)}
				parentID = backlogTurnFixture(t, repo, agent, true)
				thread, step = "agent", "task"
				wantCalls++
			}
			aux := parentTurnFixtureRecord(731, "auxiliary", "worker", "step")
			aux.Links = []service.RequestRecordLink{parentTurnFixtureLink(thread, step)}
			id := crossOrderWindow(t, repo, aux, parentID)
			if name != "root_ready" {
				require.NoError(t, repo.associateTurnRecord(ctx, id))
				waiting, err := repo.Get(ctx, id)
				require.NoError(t, err)
				require.Equal(t, turnStringPointer(waitingAggregation), waiting.AssociationReason)
			}
			require.NoError(t, repo.associateTurnRecord(ctx, rootID))
			aggregateTurnFixture(t, repo)
			root, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, root.TurnID)
			linked, err := repo.Get(ctx, id)
			require.NoError(t, err)
			require.Equal(t, "linked", linked.AssociationState)
			require.Equal(t, root.TurnID, linked.TurnID)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			require.Equal(t, &rootID, turn.FinalRecordID)
			require.Equal(t, wantCalls, turn.CallCount)
		})
	}
}

// TestRequestTurnPostgresDeadlineParentGuard 验证原身份有歧义、来源被替换或失效时不能跨窗补挂。
func TestRequestTurnPostgresDeadlineParentGuard(t *testing.T) {
	for _, name := range []string{"ambiguous", "replaced", "expired", "deleted"} {
		t.Run(name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			rootID := backlogTurnFixture(t, repo, parentTurnFixtureRecord(732, "root", "main", "first"), true)
			expected := rootID
			if name == "ambiguous" {
				backlogTurnFixture(t, repo, parentTurnFixtureRecord(732, "root", "main", "first"), true)
				expected = 0
			}
			aux := parentTurnFixtureRecord(732, "auxiliary", "worker", "step")
			aux.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first")}
			id := crossOrderWindow(t, repo, aux, expected)
			switch name {
			case "replaced":
				// 替代调用开始时间早于截止点且身份完全相同，仅调用 ID 不同。
				_, err := db.Exec(`UPDATE request_records SET original_turn_id='other' WHERE id=$1`, rootID)
				require.NoError(t, err)
				rootID = backlogTurnFixture(t, repo, parentTurnFixtureRecord(732, "root", "main", "first"), true)
			case "expired":
				_, err := db.Exec(`UPDATE request_records SET retention_source='override',
					expires_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, rootID)
				require.NoError(t, err)
			case "deleted":
				require.NoError(t, repo.Delete(ctx, rootID))
			}
			if name == "replaced" || name == "ambiguous" {
				require.NoError(t, repo.associateTurnRecord(ctx, rootID))
			}
			aggregateTurnFixture(t, repo)
			var rejected bool
			require.NoError(t, db.QueryRow(`SELECT turn_id IS NULL AND
				(deleted_at IS NOT NULL OR association_state IN ('unlinked','conflict'))
				FROM request_records WHERE id=$1`, id).Scan(&rejected))
			require.True(t, rejected)
		})
	}
}
