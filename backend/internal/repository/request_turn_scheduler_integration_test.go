package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// seedTurnSchedulerRecords 直接创建合成调度待办，避开真实正文与外部模型请求。
func seedTurnSchedulerRecords(t *testing.T, db *sql.DB, count int, fresh bool, ageSeconds int) []int64 {
	t.Helper()
	version := 1
	if fresh {
		version = 2
	}
	rows, err := db.Query(`INSERT INTO request_records(capture_id,user_id,api_key_id,user_name,api_key_name,protocol,endpoint,transport,stream,started_at,default_retention_days,schema_version,association_state,call_role,data_version,aggregated_version,updated_at)
 SELECT md5(random()::text||clock_timestamp()::text||n::text)::uuid,1,1,'调度测试用户','合成密钥名称','responses','/v1/responses','http',TRUE,NOW(),NULL,2,'pending','auxiliary',$2,1,NOW()-$3*INTERVAL '1 second'
 FROM generate_series(1,$1::integer) n RETURNING id`, count, version, ageSeconds)
	require.NoError(t, err)
	defer rows.Close()
	ids := make([]int64, 0, count)
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	require.Len(t, ids, count)
	return ids
}

// schedulerJobIDs 按测试创建的身份集合分类，避免用候选执行顺序假装配额验证。
func schedulerJobIDs(jobs []turnAggregationJob, ids []int64) []int64 {
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	var selected []int64
	for _, job := range jobs {
		if set[job.id] {
			selected = append(selected, job.id)
		}
	}
	return selected
}

// TestRequestTurnPostgresSchedulerFreshAndRetryFairness 验证旧重试不能挤掉新增版本且重复重试按最后处理时间轮转。
func TestRequestTurnPostgresSchedulerFreshAndRetryFairness(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	retries := seedTurnSchedulerRecords(t, db, 90, false, 300)
	fresh := seedTurnSchedulerRecords(t, db, 90, true, 10)
	jobs, err := repo.claimTurnAggregation(context.Background(), 50)
	require.NoError(t, err)
	require.Len(t, jobs, 50)
	firstFresh := schedulerJobIDs(jobs, fresh)
	firstRetries := schedulerJobIDs(jobs, retries)
	require.Len(t, firstFresh, 40)
	require.Len(t, firstRetries, 10)
	require.Contains(t, fresh, jobs[0].id, "首条应是新增版本")
	require.Contains(t, retries, jobs[1].id, "有限预算内应尽早执行旧重试")
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NULL,aggregated_version=data_version,association_state='unlinked',updated_at=NOW() WHERE id=ANY($1)`, pq.Array(firstFresh))
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NULL,updated_at=NOW() WHERE id=ANY($1)`, pq.Array(firstRetries))
	require.NoError(t, err)
	next, err := repo.claimTurnAggregation(context.Background(), 50)
	require.NoError(t, err)
	require.Len(t, schedulerJobIDs(next, fresh), 40)
	require.Len(t, schedulerJobIDs(next, retries), 10)
	require.Empty(t, schedulerJobIDs(next, firstRetries), "刚重试过的低ID不能重新压过尚未重试的记录")
}

// TestRequestTurnPostgresSchedulerBorrowsSpareQuota 验证任意一组不足时另一组可以使用空闲配额。
func TestRequestTurnPostgresSchedulerBorrowsSpareQuota(t *testing.T) {
	for _, tc := range []struct {
		name               string
		fresh, retry       int
		wantFresh, wantOld int
	}{{"新增较少", 5, 70, 5, 45}, {"重试较少", 70, 3, 47, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			old := seedTurnSchedulerRecords(t, db, tc.retry, false, 300)
			fresh := seedTurnSchedulerRecords(t, db, tc.fresh, true, 10)
			jobs, err := repo.claimTurnAggregation(context.Background(), 50)
			require.NoError(t, err)
			require.Len(t, jobs, 50)
			require.Len(t, schedulerJobIDs(jobs, fresh), tc.wantFresh)
			require.Len(t, schedulerJobIDs(jobs, old), tc.wantOld)
		})
	}
}

// TestRequestTurnPostgresSchedulerReleaseOwnership 验证租约释放不会覆盖采集写入或另一轮领取。
func TestRequestTurnPostgresSchedulerReleaseOwnership(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ids := seedTurnSchedulerRecords(t, db, 3, true, 20)
	previous := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	_, err := db.Exec(`UPDATE request_records SET aggregate_retry_after=$1 WHERE id=ANY($2)`, previous, pq.Array(ids))
	require.NoError(t, err)
	jobs, err := repo.claimTurnAggregation(context.Background(), 50)
	require.NoError(t, err)
	require.Len(t, jobs, 3)
	newLease := jobs[0].leaseUntil.Add(time.Second)
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=$2 WHERE id=$1`, jobs[0].id, newLease)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NULL,data_version=data_version+1 WHERE id=$1`, jobs[1].id)
	require.NoError(t, err)
	require.NoError(t, repo.releaseTurnAggregation(context.Background(), jobs))
	var first, second, third sql.NullTime
	require.NoError(t, db.QueryRow(`SELECT aggregate_retry_after FROM request_records WHERE id=$1`, jobs[0].id).Scan(&first))
	require.NoError(t, db.QueryRow(`SELECT aggregate_retry_after FROM request_records WHERE id=$1`, jobs[1].id).Scan(&second))
	require.NoError(t, db.QueryRow(`SELECT aggregate_retry_after FROM request_records WHERE id=$1`, jobs[2].id).Scan(&third))
	require.True(t, first.Valid)
	require.True(t, first.Time.Equal(newLease))
	require.False(t, second.Valid)
	require.True(t, third.Valid)
	require.True(t, third.Time.Equal(previous))
}
