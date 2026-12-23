package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresSummaryTimeout 验证首项超时时仍能保存退避，下批能汇总后续提问。
func TestRequestTurnPostgresSummaryTimeout(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	_, _, slow := parentTurnFixtureRoot(t, repo, 411, "slow", "one")
	_, _, next := parentTurnFixtureRoot(t, repo, 411, "next", "two")
	_, err := db.Exec(`UPDATE request_turns SET recompute_pending_at=NOW();
		CREATE FUNCTION slow_summary() RETURNS TRIGGER LANGUAGE plpgsql AS $$
		BEGIN
			IF OLD.external_thread_id='slow' AND NEW.recompute_pending_at IS NULL THEN
				PERFORM pg_sleep(2);
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER delay_refresh BEFORE UPDATE ON request_turns FOR EACH ROW EXECUTE FUNCTION slow_summary()`)
	require.NoError(t, err)
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	failures := &service.RequestTurnAggregationError{}
	repo.flushTurnSummaries(short, failures)
	require.Equal(t, 1, failures.Timeout)
	require.Zero(t, failures.Database)
	var deferred bool
	require.NoError(t, db.QueryRow(`SELECT recompute_pending_at>NOW() FROM request_turns WHERE id=$1`, slow.ID).Scan(&deferred))
	require.True(t, deferred)
	_, err = repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	refreshed, err := repo.GetTurn(ctx, next.ID)
	require.NoError(t, err)
	require.Equal(t, next.AggregateVersion+1, refreshed.AggregateVersion)

	// 模拟退避结束，另一事务持有父行期间仍保留待办。
	_, err = db.Exec(`DROP TRIGGER delay_refresh ON request_turns`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_turns SET recompute_pending_at=NOW() WHERE id=$1`, slow.ID)
	require.NoError(t, err)
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT id FROM request_turns WHERE id=$1 FOR UPDATE`, slow.ID)
	require.NoError(t, err)
	_, err = repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
	locked, err := repo.GetTurn(ctx, slow.ID)
	require.NoError(t, err)
	require.Equal(t, slow.AggregateVersion, locked.AggregateVersion)
	_, err = repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	recovered, err := repo.GetTurn(ctx, slow.ID)
	require.NoError(t, err)
	require.Equal(t, slow.AggregateVersion+1, recovered.AggregateVersion)
}

// TestRequestTurnPostgresSummaryParentRetry 验证主续轮不重置已解父引用，辅助重试不重复汇总。
func TestRequestTurnPostgresSummaryParentRetry(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	root, _, turn := parentTurnFixtureRoot(t, repo, 412, "main", "one")
	aux := parentTurnFixtureRecord(412, "auxiliary", "nested", "two")
	aux.Links = []service.RequestRecordLink{
		parentTurnFixtureLink("main", "one"),
		{RefKind: "tool_call", RefRole: "consumed", RefNamespace: "client", RefValue: "missing",
			ScopeKind: turnStringPointer("thread"), ScopeValue: aux.OriginalThreadID},
	}
	id, err := repo.Begin(ctx, &aux, nil)
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, id))
	_, err = db.Exec(`UPDATE request_record_links SET retry_after=NOW()+INTERVAL '1 hour' WHERE record_id=$1 AND ref_kind='tool_call'`, id)
	require.NoError(t, err)
	child := turnFixtureRecord(412, "tool_continuation")
	child.CallRole = "continuation"
	child.OriginalThreadID, child.OriginalTurnID = root.OriginalThreadID, root.OriginalTurnID
	childID, err := repo.Begin(ctx, &child, nil)
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, childID))
	done, err := repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Zero(t, done)
	before, err := repo.GetTurn(ctx, turn.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_record_links SET retry_after=NOW() WHERE record_id=$1 AND ref_kind='tool_call'`, id)
	require.NoError(t, err)
	done, err = repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Equal(t, 1, done)
	after, err := repo.GetTurn(ctx, turn.ID)
	require.NoError(t, err)
	require.Equal(t, before.AggregateVersion, after.AggregateVersion)
}

// TestRequestTurnPostgresSummaryChangedParent 验证同名嵌套父身份跨提问后，原子调用仍会复验。
func TestRequestTurnPostgresSummaryChangedParent(t *testing.T) {
	repo, _ := turnIntegrationRepo(t)
	ctx := context.Background()
	parentTurnFixtureRoot(t, repo, 413, "main", "first")
	parentTurnFixtureRoot(t, repo, 413, "main", "second")
	add := func(thread, turn, parentThread, parentTurn string) int64 {
		rec := parentTurnFixtureRecord(413, "auxiliary", thread, turn)
		rec.Links = []service.RequestRecordLink{parentTurnFixtureLink(parentThread, parentTurn)}
		id, err := repo.Begin(ctx, &rec, nil)
		require.NoError(t, err)
		require.NoError(t, repo.aggregateTurnRecord(ctx, id))
		return id
	}
	add("nested", "task", "main", "first")
	consumer := add("worker", "step", "nested", "task")
	add("nested", "task", "main", "second")
	done, err := repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Equal(t, 1, done)
	current, err := repo.Get(ctx, consumer)
	require.NoError(t, err)
	require.Equal(t, "conflict", current.AssociationState)
	require.Equal(t, turnStringPointer("source_conflict"), current.AssociationReason)
}
