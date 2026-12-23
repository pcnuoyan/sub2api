package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type backlogTestReader struct {
	*requestContentTestRepo
	calls int
	value RequestTurnBacklog
	err   error
}

func (r *backlogTestReader) TurnBacklog(context.Context) (RequestTurnBacklog, error) {
	r.calls++
	return r.value, r.err
}

// TestRequestTurnBacklogStats 验证定时采样、并发读取不查库、失败保留旧值及故障恢复。
func TestRequestTurnBacklogStats(t *testing.T) {
	t.Setenv("REQUEST_CONTENT_MODULE_DISABLED", "0")
	synctest.Test(t, func(t *testing.T) {
		var output bytes.Buffer
		previous := log.Writer()
		log.SetOutput(&output)
		defer log.SetOutput(previous)
		repo := &backlogTestReader{requestContentTestRepo: &requestContentTestRepo{}, value: RequestTurnBacklog{
			PendingRoots: 11, PendingRecords: 23, PendingSummaries: 5, OldestPendingSeconds: 350,
		}}
		svc := NewRequestContentService(repo)
		defer svc.Stop()
		synctest.Wait()
		stats := svc.Stats()
		require.EqualValues(t, 11, stats["pending_roots"])
		require.EqualValues(t, 23, stats["pending_records"])
		require.EqualValues(t, 5, stats["pending_summaries"])
		require.EqualValues(t, 350, stats["oldest_pending_seconds"])
		require.EqualValues(t, 1, stats["backlog_alert"])
		require.Zero(t, stats["backlog_growing"])
		require.Zero(t, stats["backlog_stalled"])
		require.Zero(t, stats["backlog_stale"])
		require.Positive(t, stats["backlog_sampled_at"])
		for range 30 {
			go svc.Stats()
		}
		synctest.Wait()
		require.Equal(t, 1, repo.calls)
		repo.err = errors.New("private-body record_id=123")
		for range 2 {
			time.Sleep(turnSampleInterval)
			synctest.Wait()
			require.EqualValues(t, 1, svc.Stats()["backlog_stale"])
			require.Zero(t, svc.Stats()["backlog_alert"])
			require.Equal(t, stats["backlog_sampled_at"], svc.Stats()["backlog_sampled_at"])
			require.EqualValues(t, 23, svc.Stats()["pending_records"])
		}
		repo.err = nil
		repo.value = RequestTurnBacklog{}
		time.Sleep(turnSampleInterval)
		synctest.Wait()
		require.Zero(t, svc.Stats()["backlog_stale"])
		require.Zero(t, svc.Stats()["pending_records"])
		require.Zero(t, svc.Stats()["backlog_alert"])
		require.Zero(t, svc.Stats()["write_failed"])
		require.Zero(t, svc.Stats()["aggregation_failed"])
		require.Greater(t, svc.Stats()["backlog_sampled_at"], stats["backlog_sampled_at"])
		require.Equal(t, 1, strings.Count(output.String(), "归组积压告警"))
		require.Equal(t, 1, strings.Count(output.String(), "归组积压采样失败"))
		require.NotContains(t, output.String(), "private-body")
		require.NotContains(t, output.String(), "record_id")
		svc.Stop()
		time.Sleep(time.Minute)
		require.Equal(t, 4, repo.calls)
	})
}

// TestRequestTurnBacklogNotice 验证页面使用即时告警状态，日志限频不会隐藏连续增长或随后出现的汇总停滞。
func TestRequestTurnBacklogNotice(t *testing.T) {
	svc := &RequestContentService{ctx: context.Background()}
	repo := &backlogTestReader{value: RequestTurnBacklog{PendingSummaries: 1}}
	var alert turnBacklogAlert
	for i := range 5 {
		repo.value.PendingRecords = uint64(i)
		svc.sampleTurnBacklog(repo, &alert)
		stats := svc.Stats()
		require.Equal(t, i >= 3, stats["backlog_alert"] == 1)
		require.Equal(t, i >= 3, stats["backlog_growing"] == 1)
		require.Zero(t, stats["backlog_stalled"])
	}
	warning := alert.lastWarn
	for range 3 {
		svc.aggregationFailed.Add(1)
		svc.sampleTurnBacklog(repo, &alert)
	}
	stats := svc.Stats()
	require.EqualValues(t, 1, stats["backlog_alert"])
	require.EqualValues(t, 1, stats["backlog_stalled"])
	require.Zero(t, stats["backlog_growing"])
	require.Equal(t, warning, alert.lastWarn)
	svc.summariesCompleted.Add(1)
	svc.sampleTurnBacklog(repo, &alert)
	require.Zero(t, svc.Stats()["backlog_stalled"])
	require.Zero(t, svc.Stats()["backlog_alert"])
}

// TestRequestTurnBacklogAlert 验证各类积压独立判定、连续增长、告警限频与最长等待阈值。
func TestRequestTurnBacklogAlert(t *testing.T) {
	now := time.Now()
	for _, field := range []string{"roots", "records", "summaries"} {
		var alert turnBacklogAlert
		for i := range 5 {
			v := RequestTurnBacklog{PendingRecords: uint64(100 - i)}
			switch field {
			case "roots":
				v.PendingRoots = uint64(i)
			case "records":
				v.PendingRecords = uint64(i)
			case "summaries":
				v.PendingSummaries = uint64(i)
			}
			require.Equal(t, i == 3, alert.shouldWarn(now.Add(time.Duration(i)*turnSampleInterval), v, 0, 0), field)
		}
	}
	var alert turnBacklogAlert
	v := RequestTurnBacklog{PendingRecords: 1, OldestPendingSeconds: 299}
	require.False(t, alert.shouldWarn(now, v, 0, 0))
	v.OldestPendingSeconds++
	require.True(t, alert.shouldWarn(now, v, 0, 0))
	require.False(t, alert.shouldWarn(now.Add(time.Minute), v, 0, 0))
	require.True(t, alert.shouldWarn(now.Add(turnAlertInterval), v, 0, 0))
}

// TestRequestTurnBacklogStalledSummary 验证单条汇总反复退避时可告警，成功、采样中断和队列清空均打断连续计数。
func TestRequestTurnBacklogStalledSummary(t *testing.T) {
	var alert turnBacklogAlert
	now := time.Now()
	v := RequestTurnBacklog{PendingSummaries: 1}
	for i := range 4 {
		require.Equal(t, i == 3, alert.shouldWarn(now, v, uint64(i), 0))
		now = now.Add(turnSampleInterval)
	}
	require.False(t, alert.shouldWarn(now, v, 4, 0))
	require.Equal(t, 4, alert.stalledIntervals)
	now = now.Add(turnAlertInterval)
	require.False(t, alert.shouldWarn(now, v, 5, 1))
	require.Zero(t, alert.stalledIntervals)
	require.False(t, alert.shouldWarn(now, v, 6, 1))
	alert.seen = false
	require.False(t, alert.shouldWarn(now, v, 7, 1))
	require.Zero(t, alert.stalledIntervals)
	require.False(t, alert.shouldWarn(now, v, 8, 1))
	require.False(t, alert.shouldWarn(now, RequestTurnBacklog{}, 9, 1))
	require.Zero(t, alert.stalledIntervals)
	require.False(t, alert.shouldWarn(now, v, 10, 1))
	require.Zero(t, alert.stalledIntervals)
}

// TestRequestTurnBacklogMixedProgress 验证其他汇总持续成功时，单条失败任务仍按实际等待时长告警。
func TestRequestTurnBacklogMixedProgress(t *testing.T) {
	svc := &RequestContentService{ctx: context.Background()}
	repo := &backlogTestReader{value: RequestTurnBacklog{PendingSummaries: 1}}
	var alert turnBacklogAlert
	for i := range 13 {
		repo.value.OldestPendingSeconds = uint64(i * 30)
		svc.aggregationFailed.Add(1)
		svc.summariesCompleted.Add(1)
		svc.sampleTurnBacklog(repo, &alert)
		stats := svc.Stats()
		require.Zero(t, stats["backlog_growing"])
		require.Zero(t, stats["backlog_stalled"])
		require.Equal(t, i >= 10, stats["backlog_alert"] == 1)
	}
	repo.value = RequestTurnBacklog{}
	svc.summariesCompleted.Add(1)
	svc.sampleTurnBacklog(repo, &alert)
	require.Zero(t, svc.Stats()["backlog_alert"])
}

// TestRequestTurnBacklogDisabled 验证兼容回滚开关不访问数据库，也不会用零值冒充成功采样。
func TestRequestTurnBacklogDisabled(t *testing.T) {
	t.Setenv("REQUEST_CONTENT_MODULE_DISABLED", "1")
	repo := &backlogTestReader{requestContentTestRepo: &requestContentTestRepo{}}
	svc := NewRequestContentService(repo)
	svc.Stop()
	require.Zero(t, repo.calls)
	require.EqualValues(t, 1, svc.Stats()["backlog_stale"])
	require.Zero(t, svc.Stats()["backlog_sampled_at"])
}
