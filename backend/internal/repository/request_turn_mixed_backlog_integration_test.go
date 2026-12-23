//go:build turnload

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresMixedBacklog 在隔离库复现到期引用与新增版本重叠时的领取和归组。
func TestRequestTurnPostgresMixedBacklog(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// 先排旧重试，再排新增辅助调用，最后排新根。部分旧调用有两条已过期的工具引用。
	const (
		dueRecords = 32862
		dueLinks   = 38807
		fresh      = 6844
		roots      = 96
		overlap    = 6059
		old        = dueRecords - overlap
		total      = old + fresh
		batchSize  = 50
	)
	result, err := db.ExecContext(ctx, `WITH fixture AS (
		SELECT n, n>$2 AS fresh, n>$3 AS root,
			NOW()-CASE WHEN n>$2 THEN INTERVAL '1 minute' ELSE INTERVAL '5 days' END AS started
		FROM generate_series(1,$1::integer) n
	), records AS (
		INSERT INTO request_records(capture_id,user_id,api_key_id,user_name,api_key_name,protocol,endpoint,transport,stream,
			started_at,completed_at,default_retention_days,request_state,capture_state,schema_version,association_state,
			association_reason,call_role,data_version,aggregated_version,updated_at,original_thread_id,original_turn_id,metadata)
		SELECT gen_random_uuid(),416,416,'用户','密钥','responses','/v1/responses','http',true,
			started,started+INTERVAL '1 second',NULL,'completed','complete',2,'pending',
			CASE WHEN NOT fresh THEN 'waiting_source' END,CASE WHEN root THEN 'root' ELSE 'auxiliary' END,
			2,CASE WHEN fresh THEN 0 ELSE 2 END,started,'synthetic',n::text,
			CASE WHEN root THEN '{"input_state":"captured"}'::jsonb ELSE '{}'::jsonb END
		FROM fixture RETURNING id,started_at,original_turn_id::integer AS n
	)
	INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,
		scope_kind,scope_value,relation_state,resolve_deadline,retry_after)
	SELECT id,416,416,'responses','tool_call','consumed','client','missing-'||id||'-'||j,'thread','synthetic','pending',
		started_at+INTERVAL '24 hours',LEAST(started_at+INTERVAL '24 hours',NOW())
	FROM records CROSS JOIN generate_series(1,2) j WHERE n<=$4 AND (j=1 OR n<=$5)`,
		total, old, total-roots, dueRecords, dueLinks-dueRecords)
	require.NoError(t, err)
	inserted, err := result.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, dueLinks, inserted)
	_, err = db.ExecContext(ctx, `INSERT INTO request_record_contents(record_id,direction,part_index,content_type,text_content)
		SELECT id,'input',0,'text','新提问' FROM request_records WHERE call_role='root';
		ANALYZE request_records; ANALYZE request_record_links`)
	require.NoError(t, err)
	before, err := repo.TurnBacklog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, total, before.PendingRecords)
	require.EqualValues(t, roots, before.PendingRoots)

	// 保留第一批租约，模拟另一工作进程立即领取并执行第二批。领取耗时计入正常批次预算。
	seen := make(map[int64]bool, 2*batchSize)
	for i := 1; i <= 2; i++ {
		batch, stop := context.WithTimeout(ctx, turnAggregateBatchTimeout)
		deadline, _ := batch.Deadline()
		work, finish := context.WithDeadline(batch, deadline.Add(-turnAggregateReleaseTime))
		start := time.Now()
		jobs, err := repo.claimTurnAggregation(work, batchSize)
		t.Logf("第 %d 批领取 %d 条，耗时 %v", i, len(jobs), time.Since(start))
		require.NoError(t, err)
		require.Len(t, jobs, batchSize)
		ids := make([]int64, 0, batchSize)
		for _, job := range jobs {
			require.False(t, seen[job.id], "调用 %d 被重复领取", job.id)
			seen[job.id] = true
			ids = append(ids, job.id)
		}
		var newRoots, otherFresh, retries int
		err = db.QueryRowContext(work, `SELECT
			COUNT(*) FILTER (WHERE data_version>aggregated_version AND call_role='root'),
			COUNT(*) FILTER (WHERE data_version>aggregated_version AND call_role<>'root'),
			COUNT(*) FILTER (WHERE data_version=aggregated_version)
			FROM request_records WHERE id=ANY($1)`, pq.Array(ids)).Scan(&newRoots, &otherFresh, &retries)
		require.NoError(t, err)
		require.Equal(t, 20, newRoots)
		require.Equal(t, 20, otherFresh)
		require.Equal(t, 10, retries)
		if i == 2 {
			done, summaries, err := repo.runClaimedTurnJobs(work, batch, jobs)
			t.Logf("含领取在内共用时 %v，完成调用 %d 条，汇总提问 %d 条", time.Since(start), done, summaries)
			require.NoError(t, err)
			require.Positive(t, done)
			require.Positive(t, summaries)
		}
		finish()
		stop()
	}

	var linked, expired int
	err = db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM request_records WHERE call_role='root' AND turn_id IS NOT NULL),
		(SELECT COUNT(DISTINCT r.id) FROM request_records r JOIN request_record_links l ON l.record_id=r.id
		 WHERE r.association_state='unlinked' AND r.association_reason='association_timeout'
		   AND l.relation_state='expired' AND l.retry_after IS NULL)`).Scan(&linked, &expired)
	require.NoError(t, err)
	require.Positive(t, linked, "旧调用积压时仍应归组新提问")
	require.Positive(t, expired, "新增版本积压时仍应处理旧调用的到期引用")
	t.Logf("新提问归组 %d 条，旧调用结束重试 %d 条", linked, expired)
}
