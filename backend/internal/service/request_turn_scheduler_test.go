package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	require.EqualValues(t, 1, svc.Stats()["aggregation_failed"])
	require.Zero(t, svc.Stats()["write_failed"])
	require.Contains(t, output.String(), "归组批次异常")
	require.Contains(t, output.String(), "数据库=1")
	require.NotContains(t, output.String(), "private-body-and-dsn")
	require.NotContains(t, output.String(), "98765")
}

// TestRequestTurnAggregationPace 验证批次耗时、汇总待办和失败均参与节奏控制。
func TestRequestTurnAggregationPace(t *testing.T) {
	var pace turnAggregationPace
	for _, tc := range []struct {
		name             string
		calls, summaries int
		elapsed          time.Duration
		failed           bool
		wantDelay        time.Duration
		wantIdle         bool
	}{
		{"空闲", 0, 0, 10 * time.Millisecond, false, 4990 * time.Millisecond, true},
		{"仅有汇总任务", 0, 1, 300 * time.Millisecond, false, 700 * time.Millisecond, false},
		{"调用满批", 50, 1, 30 * time.Millisecond, false, 220 * time.Millisecond, false},
		{"汇总满批", 0, 50, 400 * time.Millisecond, false, 100 * time.Millisecond, false},
		{"连续第三批恢复普通间隔", 50, 20, 400 * time.Millisecond, false, 600 * time.Millisecond, false},
		{"慢批次不加速", 50, 50, 600 * time.Millisecond, false, 400 * time.Millisecond, false},
		{"长批次保留休息时间", 50, 0, 1200 * time.Millisecond, false, 100 * time.Millisecond, false},
		{"失败从批末退避", 50, 0, 10 * time.Millisecond, true, 2 * time.Second, false},
		{"超时不能误判为空闲", 0, 0, 2 * time.Second, true, 2 * time.Second, false},
	} {
		delay, idle := pace.nextDelay(tc.calls, tc.summaries, tc.elapsed, tc.failed)
		require.Equal(t, tc.wantDelay, delay, tc.name)
		require.Equal(t, tc.wantIdle, idle, tc.name)
	}
}

// turnPaceRepo 记录虚拟时钟下的批次启动时间，同时支持写入队列和独立汇总。
type turnPaceRepo struct {
	*requestContentTestRepo
	RequestTurnRepository
	starts []time.Time
	batch  func(int) (int, int, error)
}

func (r *turnPaceRepo) AggregateTurnBatch(_ context.Context, _ int) (int, int, error) {
	r.starts = append(r.starts, time.Now())
	if r.batch != nil {
		return r.batch(len(r.starts))
	}
	return 0, 0, nil
}

// TestRequestTurnAggregatorIdleWake 验证空闲轮询和采集写入唤醒，突发写入仍按正常频率合并。
func TestRequestTurnAggregatorIdleWake(t *testing.T) {
	t.Setenv("REQUEST_CONTENT_MODULE_DISABLED", "0")
	synctest.Test(t, func(t *testing.T) {
		config := DefaultRequestContentConfig()
		config.Enabled = true
		repo := &turnPaceRepo{requestContentTestRepo: &requestContentTestRepo{config: config}}
		svc := NewRequestContentService(repo)
		defer svc.Stop()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		require.Len(t, repo.starts, 2)
		require.Equal(t, 5*time.Second, repo.starts[1].Sub(repo.starts[0]))

		record := RequestRecord{UserID: 1, APIKeyID: 1}
		h := svc.BeginCapture(record, nil)
		require.NotNil(t, h)
		for range 10 {
			require.NotNil(t, svc.BeginCapture(record, nil))
		}
		synctest.Wait()
		time.Sleep(999 * time.Millisecond)
		synctest.Wait()
		require.Len(t, repo.starts, 2)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		require.Len(t, repo.starts, 3)

		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Len(t, repo.starts, 3)
		require.True(t, svc.FinishCapture(h, record, nil))
		time.Sleep(time.Millisecond)
		synctest.Wait()
		require.Len(t, repo.starts, 4)
		require.Equal(t, 2*time.Second, repo.starts[3].Sub(repo.starts[2]))
	})
}

// TestRequestTurnAggregatorBurstAndBackoff 验证加速有界，写入通知不能绕过错误退避。
func TestRequestTurnAggregatorBurstAndBackoff(t *testing.T) {
	t.Setenv("REQUEST_CONTENT_MODULE_DISABLED", "0")
	synctest.Test(t, func(t *testing.T) {
		repo := &turnPaceRepo{requestContentTestRepo: &requestContentTestRepo{}, batch: func(n int) (int, int, error) {
			switch n {
			case 1, 2, 3:
				return 50, 1, nil
			case 4:
				return 0, 1, nil
			case 5:
				return 0, 0, context.DeadlineExceeded
			default:
				return 0, 0, nil
			}
		}}
		start := time.Now()
		svc := NewRequestContentService(repo)
		defer svc.Stop()
		time.Sleep(3500 * time.Millisecond)
		synctest.Wait()
		for range 100 {
			svc.wakeTurnAggregator()
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Len(t, repo.starts, 6)
		for i, ms := range []time.Duration{1000, 1250, 1500, 2500, 3500, 5500} {
			require.Equal(t, ms*time.Millisecond, repo.starts[i].Sub(start))
		}
		require.EqualValues(t, 1, svc.Stats()["aggregation_failed"])
		require.EqualValues(t, 4, svc.summariesCompleted.Load())
	})
}
