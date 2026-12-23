package repository

import (
	"context"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresSchedulerPrioritizesRoots 模拟旧辅助调用积压，首个名额仍留给新提问。
func TestRequestTurnPostgresSchedulerPrioritizesRoots(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	old := seedTurnSchedulerRecords(t, db, 100, false, 7200)
	ordinary := seedTurnSchedulerRecords(t, db, 100, true, 3600)
	roots := seedTurnSchedulerRecords(t, db, 60, true, 1)
	_, err := db.Exec(`UPDATE request_records SET call_role='root',metadata='{"input_state":"captured"}' WHERE id=ANY($1)`, pq.Array(roots))
	require.NoError(t, err)
	ctx := context.Background()
	jobs, err := repo.claimTurnAggregation(ctx, 50)
	require.NoError(t, err)
	require.Len(t, jobs, 50)
	require.Equal(t, roots[:20], schedulerJobIDs(jobs, roots))
	require.Equal(t, ordinary[:20], schedulerJobIDs(jobs, ordinary))
	require.Equal(t, old[:10], schedulerJobIDs(jobs, old))
	require.Equal(t, roots[0], jobs[0].id)
	require.Equal(t, ordinary[0], jobs[1].id)
	require.Equal(t, old[0], jobs[2].id)
	// 上一批仍持有租约。单条领取应从剩余根调用开始，不能重复拿到上一批记录。
	next, err := repo.claimTurnAggregation(ctx, 1)
	require.NoError(t, err)
	require.Len(t, next, 1)
	require.Equal(t, roots[20], next[0].id)
}

// TestRequestTurnPostgresSchedulerSkipsBusyRoots 验证被采集事务占用的根调用不阻塞其他任务，解锁后仍可领取。
func TestRequestTurnPostgresSchedulerSkipsBusyRoots(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ids := seedTurnSchedulerRecords(t, db, 3, true, 1)
	_, err := db.Exec(`UPDATE request_records SET call_role='root' WHERE id=$1`, ids[0])
	require.NoError(t, err)
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT id FROM request_records WHERE id=$1 FOR UPDATE`, ids[0])
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	jobs, err := repo.claimTurnAggregation(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, ids[1:], schedulerJobIDs(jobs, ids))
	require.NoError(t, tx.Rollback())
	jobs, err = repo.claimTurnAggregation(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, ids[:1], schedulerJobIDs(jobs, ids))
}

// TestRequestTurnPostgresSchedulerRetrySources 验证各类重试合并去重、到期条件及没有候选的空闲批次。
func TestRequestTurnPostgresSchedulerRetrySources(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ids := seedTurnSchedulerRecords(t, db, 9, false, 30)
	noRef, overdue, due, both := ids[0], ids[1], ids[2], ids[3]
	later, leased, expired, deleted, settled := ids[4], ids[5], ids[6], ids[7], ids[8]
	_, err := db.Exec(`UPDATE request_records SET
		request_state=CASE WHEN id IN ($1,$2) THEN 'in_progress' ELSE 'completed' END,
		completed_at=CASE WHEN id NOT IN ($1,$2) THEN NOW()-INTERVAL '24 hours' END,
		started_at=NOW()-INTERVAL '25 hours',
		association_state=CASE WHEN id IN ($1,$3,$4) THEN 'linked' ELSE 'pending' END,
		aggregate_retry_after=CASE WHEN id=$5 THEN NOW()+INTERVAL '1 hour' END,
		retention_source='override',expires_at=CASE WHEN id=$6 THEN NOW()-INTERVAL '1 hour' END,
		deleted_at=CASE WHEN id=$7 THEN NOW() END,purge_after=CASE WHEN id=$7 THEN NOW()+INTERVAL '7 days' END`,
		overdue, both, due, settled, leased, expired, deleted)
	require.NoError(t, err)
	// 同一记录可能有多条到期引用，同时还可能满足超时条件。
	for i, id := range []int64{due, due, both, later, leased, expired, deleted} {
		delay := -time.Minute
		if id == later {
			delay = time.Hour
		}
		_, err = db.Exec(`INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,retry_after,resolve_deadline)
			VALUES ($1,1,1,'responses','tool_call','consumed','client',$2::text,NOW()+$3*INTERVAL '1 second',NOW()+INTERVAL '1 day')`,
			id, i, delay.Seconds())
		require.NoError(t, err)
	}
	jobs, err := repo.claimTurnAggregation(context.Background(), 50)
	require.NoError(t, err)
	require.Len(t, jobs, 4)
	require.ElementsMatch(t, []int64{noRef, overdue, due, both}, schedulerJobIDs(jobs, ids))
	jobs, err = repo.claimTurnAggregation(context.Background(), 50)
	require.NoError(t, err)
	require.Empty(t, jobs)
}

// TestRequestTurnPostgresSchedulerDueLinkWindow 验证到期引用按可领取的不同调用计数，队首的无效任务不占名额。
func TestRequestTurnPostgresSchedulerDueLinkWindow(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	head := seedTurnSchedulerRecords(t, db, 64, false, 600)
	retries := seedTurnSchedulerRecords(t, db, 51, false, 300)
	// 队首先放 60 个有租约的调用，再放过期、删除、历史和新版本。最后到期的调用更新时间最早，仍须等下一批。
	_, err := db.Exec(`UPDATE request_records SET
		aggregate_retry_after=CASE WHEN id<=$1 THEN NOW()+INTERVAL '1 hour' END,
		retention_source='override',expires_at=CASE WHEN id=$2 THEN NOW()-INTERVAL '1 hour' END,
		deleted_at=CASE WHEN id=$3 THEN NOW() END,purge_after=CASE WHEN id=$3 THEN NOW()+INTERVAL '7 days' END,
		association_state=CASE WHEN id=$4 THEN 'historical' ELSE 'pending' END,
		data_version=CASE WHEN id=$5 THEN 2 ELSE 1 END,
		updated_at=CASE WHEN id=$6 THEN NOW()-INTERVAL '1 day' ELSE updated_at END`,
		head[59], head[60], head[61], head[62], head[63], retries[50])
	require.NoError(t, err)
	// 第一条有效调用有 512 个引用，一半同时到期，另一半分时到期。每批只能占一个名额。
	_, err = db.Exec(`INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,
		ref_namespace,ref_value,retry_after,resolve_deadline)
		SELECT id,1,1,'responses','tool_call','consumed','client','tool-'||n,
			NOW()-CASE WHEN id<$1 THEN INTERVAL '4 hours'
				WHEN id=$1 THEN INTERVAL '3 hours'-GREATEST(0,n-256)*INTERVAL '1 second'
				WHEN id=$2 THEN INTERVAL '1 hour' ELSE INTERVAL '2 hours' END,
			NOW()+INTERVAL '1 day'
		FROM request_records CROSS JOIN LATERAL generate_series(1,CASE WHEN id=$1 THEN 512 ELSE 1 END) n`,
		retries[0], retries[50])
	require.NoError(t, err)
	ctx := context.Background()
	jobs, err := repo.claimTurnAggregation(ctx, 50)
	require.NoError(t, err)
	require.Len(t, jobs, 50)
	require.Equal(t, head[63:], schedulerJobIDs(jobs, head))
	require.Equal(t, retries[:49], schedulerJobIDs(jobs, retries))

	next, err := repo.claimTurnAggregation(ctx, 50)
	require.NoError(t, err)
	require.Len(t, next, 2)
	require.ElementsMatch(t, retries[49:], schedulerJobIDs(next, retries))
}
