//go:build turnload

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresSustainedLoad 在独立测试 schema 中持续采集新提问，直至旧调用全部归组。
// 仅在显式指定 turnload 时运行。短模式供快速检查，完整场景保留实际后台节奏和长提问的汇总成本。
func TestRequestTurnPostgresSustainedLoad(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	t.Setenv("REQUEST_CONTENT_MODULE_DISABLED", "0")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	cfg := service.DefaultRequestContentConfig()
	cfg.Enabled = true
	require.NoError(t, repo.SetConfig(ctx, cfg))
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 414, "long", "main")
	const linked = 7000
	pending := 18000
	if testing.Short() {
		pending = 350
	}
	_, err := db.ExecContext(ctx, `WITH a AS (
		INSERT INTO request_records(capture_id,user_id,api_key_id,user_name,api_key_name,protocol,endpoint,transport,stream,
			started_at,completed_at,expires_at,default_retention_days,request_state,capture_state,schema_version,association_state,
			call_role,turn_id,data_version,aggregated_version,updated_at,original_thread_id,original_turn_id)
		SELECT gen_random_uuid(),414,414,'用户','密钥','responses','/v1/responses','http',true,
			NOW()-INTERVAL '6 hours',NOW()-INTERVAL '5 hours',NULL,NULL,'completed','complete',2,
			CASE WHEN n<=$2 THEN 'linked' ELSE 'pending' END,'auxiliary',CASE WHEN n<=$2 THEN $1::bigint END,
			2,CASE WHEN n<=$2 THEN 2 ELSE 0 END,NOW()-INTERVAL '5 hours','child-'||n,'child-turn'
		FROM generate_series(1,$3::integer) n RETURNING id,turn_id
	)
	INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,
		scope_kind,scope_value,relation_state,resolve_deadline,retry_after)
	SELECT id,414,414,'responses','parent_turn','consumed','client','main','thread','long',
		CASE WHEN turn_id IS NOT NULL THEN 'resolved' ELSE 'pending' END,NOW()+INTERVAL '18 hours',
		CASE WHEN turn_id IS NULL THEN NOW() END FROM a
	UNION ALL SELECT id,414,414,'responses','tool_call','produced','client','tool-'||id,'thread','long',
		'resolved',NOW()+INTERVAL '18 hours',NULL FROM a`, turn.ID, linked, pending+linked)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "ANALYZE request_records; ANALYZE request_record_links")
	require.NoError(t, err)
	before, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, pending, before.PendingRecords)

	svc := service.NewRequestContentService(repo)
	defer svc.Stop()
	start := time.Now()
	writer := time.NewTicker(200 * time.Millisecond)
	defer writer.Stop()
	probe := time.NewTicker(2 * time.Second)
	defer probe.Stop()
	written, lastRemaining, visibleBeforeDrain := 0, pending, 0
	var maxProbe time.Duration
	var drained time.Time
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("超时，剩余旧调用 %d，新增提问 %d", lastRemaining, written)
		case <-writer.C:
			rec := turnFixtureRecord(415, "captured")
			h := svc.BeginCapture(rec, turnFixtureText("持续写入", "input", ""))
			require.NotNil(t, h)
			finished := time.Now()
			rec.RequestState, rec.CaptureState, rec.DeliveryState = "completed", "complete", "written"
			rec.CompletedAt, rec.CompletionEvidence = &finished, "final_phase"
			rec.Metadata["output_state"] = "captured"
			require.True(t, svc.FinishCapture(h, rec, turnFixtureText("最终回复", "output", "final_answer")))
			written++
		case <-probe.C:
			since := time.Now()
			var remaining, visible int
			err = db.QueryRowContext(ctx, `SELECT
				(SELECT COUNT(*) FROM request_records WHERE user_id=414 AND turn_id IS NULL),
				(SELECT COUNT(*) FROM request_turns WHERE user_id=415 AND final_record_id IS NOT NULL)`).Scan(&remaining, &visible)
			require.NoError(t, err)
			maxProbe = max(maxProbe, time.Since(since))
			require.LessOrEqual(t, remaining, lastRemaining)
			if lastRemaining == pending || remaining/1000 != lastRemaining/1000 || remaining == 0 {
				t.Logf("运行 %v，旧调用剩余 %d，新增 %d，已有最终回复 %d", time.Since(start).Round(time.Millisecond), remaining, written, visible)
			}
			lastRemaining = remaining
			if remaining > 0 {
				visibleBeforeDrain = visible
			}
			if remaining == 0 && drained.IsZero() {
				drained = time.Now()
				writer.Stop()
				require.Positive(t, written)
				require.Positive(t, visibleBeforeDrain, "旧积压未清空时新提问也应有最终回复")
			}
			if drained.IsZero() || visible != written {
				continue
			}
			after, e := repo.TurnBacklog(ctx)
			require.NoError(t, e)
			if after.PendingRecords != 0 || after.PendingSummaries != 0 {
				continue
			}
			assertParentTurnPrimary(t, repo, turn.ID, rootID, int64(linked+pending+1), int64(linked+pending))
			stats := svc.Stats()
			pool := db.Stats()
			t.Logf("旧积压清空 %v，全部完成 %v，数据库检查最长 %v，连接池等待 %d 次 / %v",
				drained.Sub(start), time.Since(start), maxProbe, pool.WaitCount, pool.WaitDuration)
			for _, key := range []string{"dropped", "write_failed", "aggregation_failed", "backlog_stale"} {
				require.Zero(t, stats[key], key, key)
			}
			return
		}
	}
}
