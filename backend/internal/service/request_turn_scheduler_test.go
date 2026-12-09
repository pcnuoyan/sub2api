package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// turnSchedulerTick 保存后台批次的公开预算，避免在工作协程内中止测试。
type turnSchedulerTick struct {
	limit     int
	remaining time.Duration
	bounded   bool
}

// turnSchedulerWorkerRepo 仅替换归组接口，其余接口不参与本测试。
type turnSchedulerWorkerRepo struct {
	*requestContentTestRepo
	RequestTurnRepository
	calls atomic.Int32
	ticks chan turnSchedulerTick
}

// AggregateTurns 首次返回带敏感样例的错误，下一次成功以验证worker仍持续处理。
func (r *turnSchedulerWorkerRepo) AggregateTurns(ctx context.Context, limit int) (int, error) {
	deadline, bounded := ctx.Deadline()
	r.ticks <- turnSchedulerTick{limit: limit, remaining: time.Until(deadline), bounded: bounded}
	if r.calls.Add(1) == 1 {
		return 0, errors.New("private-body-and-dsn record-id=98765")
	}
	return 1, nil
}

// TestRequestTurnAggregatorReportsSafeFailureAndContinues 验证批次出错后继续调度且日志只包含安全分类。
func TestRequestTurnAggregatorReportsSafeFailureAndContinues(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := &turnSchedulerWorkerRepo{requestContentTestRepo: &requestContentTestRepo{}, ticks: make(chan turnSchedulerTick, 4)}
	svc := &RequestContentService{repo: repo, ctx: ctx, stop: make(chan struct{}), aggregateDone: make(chan struct{})}
	go svc.runTurnAggregator()
	defer func() {
		cancel()
		<-svc.aggregateDone
	}()
	for range 2 {
		select {
		case tick := <-repo.ticks:
			require.Equal(t, 50, tick.limit)
			require.True(t, tick.bounded)
			require.Greater(t, tick.remaining, time.Duration(0))
			require.LessOrEqual(t, tick.remaining, 2*time.Second)
		case <-time.After(5 * time.Second):
			t.Fatal("后台归组未在错误后继续调度")
		}
	}
	cancel()
	<-svc.aggregateDone
	require.GreaterOrEqual(t, repo.calls.Load(), int32(2))
	require.EqualValues(t, 1, svc.Stats()["write_failed"])
	require.Contains(t, output.String(), "归组批次异常")
	require.Contains(t, output.String(), "数据库=1")
	require.NotContains(t, output.String(), "private-body-and-dsn")
	require.NotContains(t, output.String(), "98765")
}
