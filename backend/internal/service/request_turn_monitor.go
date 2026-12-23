package service

import (
	"context"
	"log"
	"time"
)

const (
	turnSampleInterval = 30 * time.Second
	turnAlertInterval  = 5 * time.Minute
)

// RequestTurnBacklog 是同一个数据库快照的待办统计，不包含调用身份和正文。
type RequestTurnBacklog struct {
	PendingRoots         uint64
	PendingRecords       uint64
	PendingSummaries     uint64
	OldestPendingSeconds uint64
}

type turnBacklogReader interface {
	TurnBacklog(context.Context) (RequestTurnBacklog, error)
}

type turnBacklogSample struct {
	RequestTurnBacklog
	turnBacklogFlags
	sampledAt time.Time
	stale     bool
}

// turnBacklogFlags 按一次采样生成，页面状态不随日志限频而消失。
type turnBacklogFlags struct {
	active  bool
	growing bool
	stalled bool
}

// Stats 返回本进程累计计数及最近一次成功采样。读接口不直接发起数据库统计。
func (s *RequestContentService) Stats() map[string]uint64 {
	var sample turnBacklogSample
	if v := s.backlog.Load(); v != nil {
		sample = *v
	}
	out := map[string]uint64{
		"dropped":                s.dropped.Load(),
		"write_failed":           s.failed.Load(),
		"aggregation_failed":     s.aggregationFailed.Load(),
		"pending_roots":          sample.PendingRoots,
		"pending_records":        sample.PendingRecords,
		"pending_summaries":      sample.PendingSummaries,
		"oldest_pending_seconds": sample.OldestPendingSeconds,
		"backlog_sampled_at":     0,
		"backlog_stale":          0,
		"backlog_alert":          0,
		"backlog_growing":        0,
		"backlog_stalled":        0,
	}
	if !sample.sampledAt.IsZero() {
		out["backlog_sampled_at"] = uint64(sample.sampledAt.Unix())
	}
	if sample.stale || sample.sampledAt.IsZero() || time.Since(sample.sampledAt) > 2*turnSampleInterval {
		out["backlog_stale"] = 1
		return out
	}
	if sample.active {
		out["backlog_alert"] = 1
	}
	if sample.growing {
		out["backlog_growing"] = 1
	}
	if sample.stalled {
		out["backlog_stalled"] = 1
	}
	return out
}

// turnBacklogAlert 独立跟踪各队列的连续增长，避免历史调用减少掩盖新提问积压。
type turnBacklogAlert struct {
	flags              turnBacklogFlags
	previous           [3]uint64
	growth             [3]int
	failedBatches      uint64
	completedSummaries uint64
	stalledIntervals   int
	seen               bool
	lastWarn           time.Time
	lastFailure        time.Time
}

func (a *turnBacklogAlert) shouldWarn(now time.Time, value RequestTurnBacklog, failures, completed uint64) bool {
	counts := [3]uint64{value.PendingRoots, value.PendingRecords, value.PendingSummaries}
	growing := false
	for i, n := range counts {
		if a.seen && n > a.previous[i] {
			a.growth[i]++
		} else {
			a.growth[i] = 0
		}
		growing = growing || a.growth[i] >= 3
	}
	// 整个队列连续出错且没有进展时提前告警。个别任务被其他成功汇总掩盖时仍按最早等待时间告警。
	if a.seen && a.previous[2] > 0 && value.PendingSummaries > 0 &&
		failures > a.failedBatches && completed == a.completedSummaries {
		a.stalledIntervals++
	} else {
		a.stalledIntervals = 0
	}
	a.flags = turnBacklogFlags{growing: growing, stalled: a.stalledIntervals >= 3}
	a.flags.active = value.OldestPendingSeconds >= 300 || a.flags.growing || a.flags.stalled
	a.failedBatches, a.completedSummaries = failures, completed
	a.previous, a.seen = counts, true
	if !a.flags.active || now.Sub(a.lastWarn) < turnAlertInterval {
		return false
	}
	a.lastWarn = now
	return true
}

// sampleTurnBacklog 失败时保留最后一次结果并标记过期，数据库错误详情不得进入日志。
func (s *RequestContentService) sampleTurnBacklog(reader turnBacklogReader, alert *turnBacklogAlert) {
	ctx, cancel := context.WithTimeout(s.ctx, time.Second)
	defer cancel()
	value, err := reader.TurnBacklog(ctx)
	if s.ctx.Err() != nil {
		return
	}
	now := time.Now()
	if err != nil {
		if previous := s.backlog.Load(); previous != nil && !previous.stale {
			copy := *previous
			copy.stale = true
			s.backlog.Store(&copy)
		}
		alert.seen = false
		if now.Sub(alert.lastFailure) >= turnAlertInterval {
			alert.lastFailure = now
			log.Print("[request_content] 归组积压采样失败，当前指标不可用或已过期")
		}
		return
	}
	logWarning := alert.shouldWarn(now, value, s.aggregationFailed.Load(), s.summariesCompleted.Load())
	s.backlog.Store(&turnBacklogSample{RequestTurnBacklog: value, sampledAt: now, turnBacklogFlags: alert.flags})
	if logWarning {
		log.Printf("[request_content] 归组积压告警，待处理提问=%d，待处理调用=%d，待汇总=%d，最长等待秒数=%d，批次出错且汇总无进展的连续采样间隔=%d",
			value.PendingRoots, value.PendingRecords, value.PendingSummaries, value.OldestPendingSeconds, alert.stalledIntervals)
	}
}

// monitorTurnBacklog 独立低频采样，避免统计占用采集队列或挤占归组批次预算。
func (s *RequestContentService) monitorTurnBacklog() {
	defer close(s.monitorDone)
	reader, ok := s.repo.(turnBacklogReader)
	if !ok || s.disabled {
		return
	}
	var alert turnBacklogAlert
	ticker := time.NewTicker(turnSampleInterval)
	defer ticker.Stop()
	for {
		s.sampleTurnBacklog(reader, &alert)
		select {
		case <-s.stop:
			return
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
