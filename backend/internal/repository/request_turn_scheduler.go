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
	turnAggregateBatchTimeout   = 2 * time.Second
	turnAggregateItemTimeout    = time.Second
	turnAggregateReleaseTime    = 100 * time.Millisecond
	turnAggregateMinStartBudget = 100 * time.Millisecond
)

// turnAggregationJob 保存本次领取的租约及原退避值，释放时不能覆盖其他写入。
type turnAggregationJob struct {
	id            int64
	leaseUntil    time.Time
	previousRetry sql.NullTime
}

// claimTurnAggregationSQL 在新增版本配额内交错领取未归组的根调用和其余更新，首条优先根调用。
// 旧重试从超时调用、无来源引用的待处理调用及到期引用分别取候选，避免逐条检查全部已完成记录。
// 各类候选按就绪时间轮转，配额空闲时相互借用；同一记录即使满足多种重试条件也只领取一次。
const claimTurnAggregationSQL = `WITH fresh AS NOT MATERIALIZED (
 SELECT r.id,r.call_role,r.turn_id,COALESCE(r.aggregate_retry_after,r.updated_at) AS ready_at
 FROM request_records r
 WHERE r.deleted_at IS NULL AND r.association_state<>'historical'
 AND (r.expires_at IS NULL OR r.expires_at>NOW())
 AND (r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW())
 AND r.data_version>r.aggregated_version
), retryable AS NOT MATERIALIZED (
 SELECT r.id,r.request_state,r.started_at,r.association_state,COALESCE(r.aggregate_retry_after,r.updated_at) AS ready_at
 FROM request_records r
 WHERE r.deleted_at IS NULL AND r.association_state<>'historical'
 AND (r.expires_at IS NULL OR r.expires_at>NOW())
 AND (r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW())
 AND r.data_version=r.aggregated_version
), due_links AS (
 -- 沿到期索引逐条检查调用资格。每个调用只计最早的待处理引用，同时到期时选 ID 最小的一条。
 -- 在 LIMIT 前排除租约、失效调用及重复引用，避免挤占后续调用的名额。
 SELECT l.record_id AS id,r.ready_at FROM request_record_links l
 CROSS JOIN LATERAL (
  SELECT ready_at FROM retryable t WHERE t.id=l.record_id
  AND NOT EXISTS (SELECT 1 FROM request_record_links p
                  WHERE p.record_id=t.id AND p.ref_role='consumed' AND p.relation_state='pending'
                  AND (p.retry_after,p.id)<(l.retry_after,l.id))
  LIMIT 1
 ) r
 WHERE l.ref_role='consumed' AND l.relation_state='pending' AND l.retry_after<=NOW()
 -- 明确单批最大候选数，防止通用执行计划高估参数化 LIMIT 的回查成本。最终领取仍受 $1 限制。
 ORDER BY l.retry_after,l.record_id LIMIT 50
), retries AS (
 (SELECT id,ready_at FROM retryable
  WHERE request_state='in_progress' AND started_at<=NOW()-INTERVAL '24 hours'
  ORDER BY ready_at,id LIMIT $1)
 UNION
 (SELECT r.id,r.ready_at FROM retryable r
  WHERE r.association_state='pending'
  AND NOT EXISTS(SELECT 1 FROM request_record_links p WHERE p.record_id=r.id AND p.ref_role='consumed')
  ORDER BY r.ready_at,r.id LIMIT $1)
 UNION
 SELECT id,ready_at FROM due_links
), candidates AS (
 (SELECT id,0 AS lane,ready_at FROM fresh WHERE call_role='root' AND turn_id IS NULL
  ORDER BY ready_at,id LIMIT $1)
 UNION ALL
 (SELECT id,1 AS lane,ready_at FROM fresh WHERE call_role<>'root' OR turn_id IS NOT NULL
  ORDER BY ready_at,id LIMIT $1)
 UNION ALL
 (SELECT id,2 AS lane,ready_at FROM retries ORDER BY ready_at,id LIMIT $1)
), ranked AS (
 SELECT id,lane,ROW_NUMBER() OVER(PARTITION BY lane ORDER BY ready_at,id) AS lane_order
 FROM candidates
), quotas AS (
 SELECT ranked.*,ROW_NUMBER() OVER(PARTITION BY (lane=2) ORDER BY lane_order,lane) AS quota_order
 FROM ranked
), ready AS (
 SELECT r.id,c.lane,c.lane_order,r.aggregate_retry_after AS previous_retry
 FROM request_records r JOIN quotas c ON c.id=r.id
 WHERE r.deleted_at IS NULL AND r.association_state<>'historical'
 AND (r.expires_at IS NULL OR r.expires_at>NOW())
 AND (r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW())
 ORDER BY CASE WHEN c.quota_order<=CASE WHEN c.lane=2 THEN $1-$2 ELSE $2 END THEN 0 ELSE 1 END,c.lane_order,c.lane
 LIMIT $1 FOR UPDATE OF r SKIP LOCKED
), claimed AS (
 -- 有引用的任务由引用行保存就绪时间。无引用任务领取前先保留原时间，失败或重启后仍可计时。
 UPDATE request_records r SET aggregate_retry_after=NOW()+INTERVAL '5 seconds',
   aggregate_waiting_since=CASE WHEN c.lane=2 AND r.association_state='pending'
     AND NOT EXISTS (SELECT 1 FROM request_record_links p WHERE p.record_id=r.id AND p.ref_role='consumed')
     THEN COALESCE(r.aggregate_waiting_since,c.previous_retry,r.updated_at) END
 FROM ready c WHERE r.id=c.id
 RETURNING r.id,r.aggregate_retry_after,c.previous_retry,c.lane,c.lane_order
)
SELECT id,aggregate_retry_after,previous_retry FROM claimed ORDER BY lane_order,lane`

// AggregateTurns 保留原接口的调用计数，汇总数单独提供给后台调度。
func (r *requestContentRepository) AggregateTurns(ctx context.Context, limit int) (int, error) {
	done, _, err := r.AggregateTurnBatch(ctx, limit)
	return done, err
}

// AggregateTurnBatch 在两秒总预算内处理调用和待汇总提问，重启后只有汇总也算有效工作。
func (r *requestContentRepository) AggregateTurnBatch(ctx context.Context, limit int) (int, int, error) {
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
		return 0, 0, failures
	}
	return r.runClaimedTurnJobs(work, batch, jobs)
}

// claimTurnAggregation 为新增版本保留八成名额，其余用于已处理版本的重试。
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
	deadline, bounded := work.Deadline()
	for next < len(jobs) {
		if err := work.Err(); err != nil {
			if !errors.Is(failures, err) {
				countTurnAggregationFailure(failures, err)
			}
			break
		}
		// 余量过小时不要再开启归组事务。保留未执行项的原退避，下一批可以立即接手。
		if bounded && time.Until(deadline) < turnAggregateMinStartBudget {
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
