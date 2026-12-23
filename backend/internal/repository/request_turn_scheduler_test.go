package repository

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnSchedulerYieldsNearDeadline 验证批次只剩很短的时间时，不再启动新事务，未执行项归还队列。
func TestRequestTurnSchedulerYieldsNearDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		jobs := []turnAggregationJob{{id: 1}, {id: 2}, {id: 3}}
		var released []turnAggregationJob
		done, err := runTurnAggregationJobs(work, context.Background(), jobs, func(ctx context.Context, id int64) error {
			time.Sleep(190 * time.Millisecond)
			return ctx.Err()
		}, func(_ context.Context, items []turnAggregationJob) error {
			released = items
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, 1, done)
		require.Equal(t, jobs[1:], released)
	})
}

// TestRequestTurnSchedulerContinuesAfterFailure 验证单条数据库失败不会中断后续记录且错误不泄露正文。
func TestRequestTurnSchedulerContinuesAfterFailure(t *testing.T) {
	jobs := []turnAggregationJob{{id: 1}, {id: 2}, {id: 3}}
	var attempted, released []int64
	done, err := runTurnAggregationJobs(context.Background(), context.Background(), jobs, func(ctx context.Context, id int64) error {
		attempted = append(attempted, id)
		if id == 1 {
			return errors.New("private-content record-id=12345")
		}
		return nil
	}, func(ctx context.Context, remaining []turnAggregationJob) error {
		for _, job := range remaining {
			released = append(released, job.id)
		}
		return nil
	})
	require.Equal(t, []int64{1, 2, 3}, attempted)
	require.Empty(t, released)
	require.Equal(t, 2, done)
	var failures *service.RequestTurnAggregationError
	require.ErrorAs(t, err, &failures)
	require.Equal(t, 1, failures.Failed)
	require.Equal(t, 1, failures.Database)
	require.NotContains(t, err.Error(), "private-content")
	require.NotContains(t, err.Error(), "12345")
}

// TestRequestTurnSchedulerItemTimeoutLeavesBudget 验证首条耗尽单条一秒上限后仍处理后续任务。
func TestRequestTurnSchedulerItemTimeoutLeavesBudget(t *testing.T) {
	batch, cancel := context.WithTimeout(context.Background(), turnAggregateBatchTimeout)
	defer cancel()
	deadline, _ := batch.Deadline()
	work, cancelWork := context.WithDeadline(batch, deadline.Add(-turnAggregateReleaseTime))
	defer cancelWork()
	var attempted []int64
	done, err := runTurnAggregationJobs(work, batch, []turnAggregationJob{{id: 1}, {id: 2}}, func(ctx context.Context, id int64) error {
		attempted = append(attempted, id)
		if id == 1 {
			<-ctx.Done()
			return errors.New("canceling statement due to user request")
		}
		return nil
	}, func(context.Context, []turnAggregationJob) error { return nil })
	require.Equal(t, []int64{1, 2}, attempted)
	require.Equal(t, 1, done)
	var failures *service.RequestTurnAggregationError
	require.ErrorAs(t, err, &failures)
	require.Equal(t, 1, failures.Timeout)
	require.Zero(t, failures.Database)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// TestRequestTurnSchedulerReleasesUnattemptedJobs 验证工作预算取消后释放剩余租约而不重置已执行失败项。
func TestRequestTurnSchedulerReleasesUnattemptedJobs(t *testing.T) {
	work, cancel := context.WithCancel(context.Background())
	defer cancel()
	var released []int64
	done, err := runTurnAggregationJobs(work, context.Background(), []turnAggregationJob{{id: 1}, {id: 2}, {id: 3}}, func(context.Context, int64) error {
		cancel()
		return errors.New("database failed")
	}, func(ctx context.Context, remaining []turnAggregationJob) error {
		require.NoError(t, ctx.Err())
		for _, job := range remaining {
			released = append(released, job.id)
		}
		return nil
	})
	require.Zero(t, done)
	require.Equal(t, []int64{2, 3}, released)
	var failures *service.RequestTurnAggregationError
	require.ErrorAs(t, err, &failures)
	require.Zero(t, failures.Database)
	require.Equal(t, 1, failures.Canceled)
}

// TestRequestTurnSchedulerReleaseFailureReported 验证释放失败不能被误报为完整成功且不返回原始数据库错误。
func TestRequestTurnSchedulerReleaseFailureReported(t *testing.T) {
	work, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := runTurnAggregationJobs(work, context.Background(), []turnAggregationJob{{id: 1}}, func(context.Context, int64) error {
		t.Fatal("工作预算已取消时不应执行记录")
		return nil
	}, func(context.Context, []turnAggregationJob) error {
		return errors.New("private-connection-details")
	})
	var failures *service.RequestTurnAggregationError
	require.ErrorAs(t, err, &failures)
	require.Equal(t, 1, failures.LeaseRelease)
	require.NotContains(t, err.Error(), "private-connection-details")
}

// TestRequestTurnSchedulerReleaseMatchesLease 验证释放语句同时匹配本次租约并恢复原退避值。
func TestRequestTurnSchedulerReleaseMatchesLease(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &requestContentRepository{db: db}
	lease := time.Now().UTC().Truncate(time.Microsecond)
	previous := lease.Add(-time.Minute)
	jobs := []turnAggregationJob{{id: 9, leaseUntil: lease, previousRetry: sql.NullTime{Time: previous, Valid: true}}, {id: 10, leaseUntil: lease}}
	mock.ExpectExec(`UPDATE request_records r SET aggregate_retry_after=j.previous_retry .* WHERE r.id=j.id AND r.aggregate_retry_after=j.lease_until`).
		WithArgs(int64(9), lease, previous, int64(10), lease, nil).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.releaseTurnAggregation(context.Background(), jobs))
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestRequestTurnSchedulerClaimFailureSanitized 验证领取失败只向服务层传递固定分类。
func TestRequestTurnSchedulerClaimFailureSanitized(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &requestContentRepository{db: db}
	mock.ExpectQuery(`WITH fresh AS`).WithArgs(50, 40).WillReturnError(errors.New("private-dsn-and-body"))
	done, err := repo.AggregateTurns(context.Background(), 50)
	require.Zero(t, done)
	var failures *service.RequestTurnAggregationError
	require.ErrorAs(t, err, &failures)
	require.Equal(t, 1, failures.Database)
	require.NotContains(t, err.Error(), "private-dsn-and-body")
	require.NoError(t, mock.ExpectationsWereMet())
}
