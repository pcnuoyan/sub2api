package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// queueTurnSummary 在调用关联事务持有父行锁时登记待汇总状态。辅助调用只影响统计，
// 主调用则立即撤销旧的最终回复并推进游标版本，避免在两次提交之间误读旧的完成结论。
func queueTurnSummary(ctx context.Context, tx *sql.Tx, id int64, auxiliary bool) error {
	if auxiliary {
		_, err := tx.ExecContext(ctx, `UPDATE request_turns SET recompute_pending_at=NOW(),recompute_waiting_since=NULL
			WHERE id=$1 AND recompute_pending_at IS NULL`, id)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE request_turns
		SET recompute_waiting_since=CASE WHEN recompute_pending_at IS NOT NULL THEN recompute_waiting_since END,
		    recompute_pending_at=COALESCE(recompute_pending_at,NOW()),aggregate_version=aggregate_version+1,
		    execution_state='in_progress',capture_state='pending',completion_evidence='none',
		    final_record_id=NULL,completed_at=NULL,issue_code=NULL,updated_at=NOW()
		WHERE id=$1`, id)
	return err
}

// runClaimedTurnJobs 为汇总预留批次预算。即使没有新调用，也继续处理上次中断留下的提问。
func (r *requestContentRepository) runClaimedTurnJobs(work, batch context.Context, jobs []turnAggregationJob) (int, int, error) {
	deadline, _ := work.Deadline()
	// 保留至少一半剩余时间给调用关联，正常批次留出最多 500 毫秒做汇总。
	reserve := min(500*time.Millisecond, time.Until(deadline)/2)
	records, cancel := context.WithDeadline(work, deadline.Add(-reserve))
	defer cancel()
	done, err := runTurnAggregationJobs(records, batch, jobs, r.associateTurnRecord, r.releaseTurnAggregationBudget)
	var failures *service.RequestTurnAggregationError
	if !errors.As(err, &failures) {
		failures = &service.RequestTurnAggregationError{}
		if err != nil {
			countTurnAggregationFailure(failures, err)
		}
	}
	summaries := 0
	if work.Err() == nil {
		summaries = r.flushTurnSummaries(work, failures)
	}
	if failures.Failed > 0 || failures.LeaseRelease > 0 {
		return done, summaries, failures
	}
	return done, summaries, nil
}

// flushTurnSummaries 每批只取一次提问 ID，同一提问的多条调用共享一次汇总。
// 待办在汇总事务提交时才消失，失败时延后重试，避免反复阻塞其他提问。
func (r *requestContentRepository) flushTurnSummaries(ctx context.Context, failures *service.RequestTurnAggregationError) (completed int) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,recompute_pending_at FROM request_turns t
		WHERE recompute_pending_at<=NOW() AND `+turnVisible("t")+`
		ORDER BY recompute_pending_at,id LIMIT 50`)
	if err != nil {
		countTurnAggregationFailure(failures, err)
		return
	}
	type summaryJob struct {
		id        int64
		pendingAt time.Time
	}
	var jobs []summaryJob
	for rows.Next() {
		var job summaryJob
		if err = rows.Scan(&job.id, &job.pendingAt); err != nil {
			rows.Close()
			countTurnAggregationFailure(failures, err)
			return
		}
		jobs = append(jobs, job)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		countTurnAggregationFailure(failures, err)
		return
	}
	// 预留退避写入时间。余量过少时将任务原样交给下一批，避免制造额外的超时。
	deadline, bounded := ctx.Deadline()
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		budget := turnAggregateItemTimeout
		if bounded {
			budget = min(budget, time.Until(deadline)-turnAggregateReleaseTime)
			if budget < turnAggregateMinStartBudget {
				break
			}
		}
		one, cancel := context.WithTimeout(ctx, budget)
		var refreshed bool
		refreshed, err = r.refreshTurnSummary(one, job.id)
		if refreshed {
			completed++
		}
		if err != nil && one.Err() != nil {
			err = one.Err()
		}
		cancel()
		if err != nil {
			countTurnAggregationFailure(failures, err)
			if ctx.Err() == nil {
				// 首次退避保留原就绪时间，避免反复失败时积压时长归零。只推迟本次读取的待办。
				_, retryErr := r.db.ExecContext(ctx, `UPDATE request_turns
					SET recompute_waiting_since=COALESCE(recompute_waiting_since,recompute_pending_at),
					    recompute_pending_at=NOW()+INTERVAL '5 seconds'
					WHERE id=$1 AND deleted_at IS NULL AND recompute_pending_at=$2`, job.id, job.pendingAt)
				if retryErr != nil {
					countTurnAggregationFailure(failures, retryErr)
				}
			}
		}
	}
	return completed
}

// refreshTurnSummary 与归组、期限修改、删除共用父行锁。并发进程已处理或正在处理时跳过。
func (r *requestContentRepository) refreshTurnSummary(ctx context.Context, id int64) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// 优先让数据库中止过慢语句。客户端强制取消可能丢弃连接，使余下时间不足以重连写入退避。
	// 配置仅在本事务生效，同时保留数据库已有的更短上限。
	deadline, _ := ctx.Deadline()
	statementMS := max(int64(1), (time.Until(deadline) - 50*time.Millisecond).Milliseconds())
	var configured string
	err = tx.QueryRowContext(ctx, `SELECT set_config('statement_timeout',
		CASE WHEN current_setting('statement_timeout')::interval > INTERVAL '0'
		     AND current_setting('statement_timeout')::interval < $2::bigint*INTERVAL '1 millisecond'
		     THEN current_setting('statement_timeout') ELSE $2::bigint::text END, true)
		FROM request_turns t WHERE id=$1 AND recompute_pending_at<=NOW()
		AND `+turnVisible("t")+` FOR UPDATE SKIP LOCKED`, id, statementMS).Scan(&configured)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = recomputeTurn(ctx, tx, id); err != nil {
		var pgErr *pq.Error
		if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
			return false, context.DeadlineExceeded
		}
		return false, err
	}
	err = tx.Commit()
	return err == nil, err
}
