package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const (
	turnAggregateBatchTimeout = 2 * time.Second
	turnAggregateItemTimeout  = time.Second
	turnAggregateReleaseTime  = 100 * time.Millisecond
)

// turnAggregationJob 保存本次领取的租约及原退避值，释放时不能覆盖其他写入。
type turnAggregationJob struct {
	id            int64
	leaseUntil    time.Time
	previousRetry sql.NullTime
}

// claimTurnAggregationSQL 默认为新增版本保留八成配额，并让旧重试共享空闲配额。
// 两组各取最多一个批次的候选；只锁最终领取的记录，锁在单条语句结束时释放。
const claimTurnAggregationSQL = `WITH fresh AS (
 SELECT r.id,0 AS lane,COALESCE(r.aggregate_retry_after,r.updated_at) AS ready_at
 FROM request_records r
 WHERE r.deleted_at IS NULL AND r.association_state<>'historical'
 AND (r.expires_at IS NULL OR r.expires_at>NOW())
 AND (r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW())
 AND r.data_version>r.aggregated_version
 ORDER BY ready_at,r.id LIMIT $1
), retries AS (
 SELECT r.id,1 AS lane,COALESCE(r.aggregate_retry_after,r.updated_at) AS ready_at
 FROM request_records r
 WHERE r.deleted_at IS NULL AND r.association_state<>'historical'
 AND (r.expires_at IS NULL OR r.expires_at>NOW())
 AND (r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW())
 AND r.data_version=r.aggregated_version
 AND ((r.request_state='in_progress' AND r.started_at<=NOW()-INTERVAL '24 hours')
 OR (r.association_state='pending' AND NOT EXISTS(SELECT 1 FROM request_record_links p WHERE p.record_id=r.id AND p.ref_role='consumed'))
 OR EXISTS(SELECT 1 FROM request_record_links l WHERE l.record_id=r.id AND l.ref_role='consumed' AND l.relation_state='pending' AND l.retry_after<=NOW()))
 ORDER BY ready_at,r.id LIMIT $1
), ranked AS (
 SELECT candidates.*,ROW_NUMBER() OVER(PARTITION BY lane ORDER BY ready_at,id) AS lane_order
 FROM (SELECT * FROM fresh UNION ALL SELECT * FROM retries) candidates
), ready AS (
 SELECT r.id,c.lane,c.lane_order,r.aggregate_retry_after AS previous_retry
 FROM request_records r JOIN ranked c ON c.id=r.id
 WHERE r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW()
 ORDER BY CASE WHEN c.lane_order<=CASE WHEN c.lane=0 THEN $2 ELSE $1-$2 END THEN 0 ELSE 1 END,c.lane_order,c.lane
 LIMIT $1 FOR UPDATE OF r SKIP LOCKED
), claimed AS (
 UPDATE request_records r SET aggregate_retry_after=NOW()+INTERVAL '5 seconds'
 FROM ready c WHERE r.id=c.id
 RETURNING r.id,r.aggregate_retry_after,c.previous_retry,c.lane,c.lane_order
)
SELECT id,aggregate_retry_after,previous_retry FROM claimed ORDER BY lane_order,lane`

// AggregateTurns 在原有两秒总预算内交错处理新增版本和重试，失败只影响当前记录。
func (r *requestContentRepository) AggregateTurns(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 50 {
		limit = 50
	}
	batch, cancel := context.WithTimeout(ctx, turnAggregateBatchTimeout)
	defer cancel()
	deadline, _ := batch.Deadline()
	work, finishWork := context.WithDeadline(batch, deadline.Add(-turnAggregateReleaseTime))
	defer finishWork()
	jobs, err := r.claimTurnAggregation(work, limit)
	if err != nil {
		failures := &service.RequestTurnAggregationError{}
		if work.Err() != nil {
			err = work.Err()
		}
		countTurnAggregationFailure(failures, err)
		if releaseErr := r.releaseTurnAggregationBudget(batch, jobs); releaseErr != nil {
			failures.LeaseRelease++
		}
		return 0, failures
	}
	return runTurnAggregationJobs(work, batch, jobs, r.aggregateTurnRecord, r.releaseTurnAggregationBudget)
}

// claimTurnAggregation 为两组保留配额，数量不足时由另一组借用剩余位置。
func (r *requestContentRepository) claimTurnAggregation(ctx context.Context, limit int) ([]turnAggregationJob, error) {
	freshQuota := limit - max(1, limit/5)
	if limit == 1 {
		freshQuota = 1
	}
	rows, err := r.db.QueryContext(ctx, claimTurnAggregationSQL, limit, freshQuota)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]turnAggregationJob, 0, limit)
	for rows.Next() {
		var job turnAggregationJob
		if err = rows.Scan(&job.id, &job.leaseUntil, &job.previousRetry); err != nil {
			return jobs, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// runTurnAggregationJobs 保留单条超时上限，遇到失败后继续，未执行项统一释放租约。
func runTurnAggregationJobs(work, batch context.Context, jobs []turnAggregationJob, process func(context.Context, int64) error, release func(context.Context, []turnAggregationJob) error) (int, error) {
	done, next := 0, 0
	failures := &service.RequestTurnAggregationError{}
	for next < len(jobs) {
		if err := work.Err(); err != nil {
			if !errors.Is(failures, err) {
				countTurnAggregationFailure(failures, err)
			}
			break
		}
		job := jobs[next]
		next++
		one, cancel := context.WithTimeout(work, turnAggregateItemTimeout)
		err := process(one, job.id)
		// PostgreSQL驱动可能返回取消查询错误，分类以实际调用预算为准。
		if err != nil && one.Err() != nil {
			err = one.Err()
		}
		cancel()
		if err != nil {
			countTurnAggregationFailure(failures, err)
			continue
		}
		done++
	}
	if err := release(batch, jobs[next:]); err != nil {
		failures.LeaseRelease++
	}
	if failures.Failed != 0 || failures.LeaseRelease != 0 {
		return done, failures
	}
	return done, nil
}

// countTurnAggregationFailure 只保存固定错误分类，不保留可能含正文或标识的原始错误。
func countTurnAggregationFailure(failures *service.RequestTurnAggregationError, err error) {
	failures.Failed++
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		failures.Timeout++
	case errors.Is(err, context.Canceled):
		failures.Canceled++
	default:
		failures.Database++
	}
}

// releaseTurnAggregationBudget 在预留预算内释放未执行项；停机取消不阻止短暂清理。
func (r *requestContentRepository) releaseTurnAggregationBudget(batch context.Context, jobs []turnAggregationJob) error {
	if len(jobs) == 0 {
		return nil
	}
	deadline, ok := batch.Deadline()
	if !ok || deadline.After(time.Now().Add(turnAggregateReleaseTime)) {
		deadline = time.Now().Add(turnAggregateReleaseTime)
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(batch), deadline)
	defer cancel()
	return r.releaseTurnAggregation(ctx, jobs)
}

// releaseTurnAggregation 使用租约值比较后恢复原退避，采集写入或其他领取已改变值时不处理。
func (r *requestContentRepository) releaseTurnAggregation(ctx context.Context, jobs []turnAggregationJob) error {
	if len(jobs) == 0 {
		return nil
	}
	args := make([]any, 0, 3*len(jobs))
	values := make([]string, 0, len(jobs))
	for _, job := range jobs {
		n := len(args)
		values = append(values, fmt.Sprintf("($%d::bigint,$%d::timestamptz,$%d::timestamptz)", n+1, n+2, n+3))
		args = append(args, job.id, job.leaseUntil, job.previousRetry)
	}
	_, err := r.db.ExecContext(ctx, `UPDATE request_records r SET aggregate_retry_after=j.previous_retry FROM (VALUES `+strings.Join(values, ",")+`) AS j(id,lease_until,previous_retry) WHERE r.id=j.id AND r.aggregate_retry_after=j.lease_until`, args...)
	return err
}
