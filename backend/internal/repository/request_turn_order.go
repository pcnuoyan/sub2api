package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 两个阶段用现有关联原因持久化。崩溃重启后仍有相同的复验上限。
const (
	waitingAggregation     = "waiting_aggregation"
	waitingAggregationLast = "waiting_aggregation_last"
)

// backlogRetryStage 首次超窗或窗口内已登记相同来源时，最多再复验两次。已定案的超时或冲突不能自动复活。
func backlogRetryStage(rec *service.RequestRecord, registeredSource bool) (eligible bool, next string, delay time.Duration) {
	if rec.AssociationState != "pending" {
		return false, "", 0
	}
	if rec.AssociationReason != nil {
		switch *rec.AssociationReason {
		case waitingAggregation:
			return true, waitingAggregationLast, 10 * time.Minute
		case waitingAggregationLast:
			return true, "", 0
		case "waiting_source":
			if registeredSource {
				return true, waitingAggregation, time.Minute
			}
		}
	}
	if rec.AggregatedVersion == 0 {
		return true, waitingAggregation, time.Minute
	}
	return false, "", 0
}

// pendingIdentityRoot 处理只有完整线程和轮次、没有响应引用的续轮。
// 必须有唯一且仍在排队的有效根输入，不能为尚不存在或身份歧义的来源延长窗口。
func pendingIdentityRoot(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord) (bool, error) {
	if rec.OriginalThreadID == nil || rec.OriginalTurnID == nil {
		return false, nil
	}
	var ready bool
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*)=1 AND COALESCE(BOOL_AND(eligible),false)
		FROM (SELECT p.turn_id IS NULL AND p.association_state='pending'
			AND p.data_version>p.aggregated_version AND p.started_at<=$6
			AND p.deleted_at IS NULL AND (p.expires_at IS NULL OR p.expires_at>NOW())
			AND EXISTS(SELECT 1 FROM request_record_contents c WHERE c.record_id=p.id AND c.direction='input') AS eligible
			FROM request_records p WHERE p.user_id=$1 AND p.api_key_id=$2 AND p.protocol=$3
			AND p.original_thread_id=$4 AND p.original_turn_id=$5 AND p.call_role='root' LIMIT 2) sources`,
		rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID, rec.StartedAt.Add(24*time.Hour)).Scan(&ready)
	return ready, err
}

// wakeBacklogConsumers 只提前已登记的复验，不把普通过期引用重置为待办。
// 唤醒只改变调度时间，实际归属仍须再检查用户、密钥、协议、来源唯一性和保留期限。
func wakeBacklogConsumers(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord) error {
	// 多工具续轮等全部必需来源就绪后再提前唤醒，避免前两个工具耗尽复验名额。
	// 已经确认的父轮次本身就足以关联辅助调用，不受缺失的工具来源阻塞。
	if _, err := tx.ExecContext(ctx, `UPDATE request_record_links c SET retry_after=NOW(),updated_at=NOW()
		WHERE c.target_record_id=$1 AND c.ref_role='consumed' AND c.relation_state='pending'
		AND c.issue_code=$2 AND c.retry_after>NOW()
		AND (c.ref_kind='parent_turn' OR NOT EXISTS (
			SELECT 1 FROM request_record_links l JOIN request_records p ON p.id=l.target_record_id
			WHERE l.record_id=c.record_id AND l.ref_role='consumed' AND l.relation_state='pending'
			AND l.issue_code=$2 AND p.turn_id IS NULL AND p.association_state='pending'
			AND p.deleted_at IS NULL AND (p.expires_at IS NULL OR p.expires_at>NOW())
		))`, rec.ID, waitingAggregation); err != nil {
		return err
	}
	if rec.CallRole != "root" || rec.OriginalThreadID == nil || rec.OriginalTurnID == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE request_records SET aggregate_retry_after=NOW()
		WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND original_thread_id=$4 AND original_turn_id=$5
		AND call_role='continuation' AND association_state='pending' AND association_reason IN ($6,$7)
		AND turn_id IS NULL AND deleted_at IS NULL AND aggregate_retry_after>NOW()
		AND NOT EXISTS(SELECT 1 FROM request_record_links l WHERE l.record_id=request_records.id AND l.ref_role='consumed')`,
		rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID, waitingAggregation, waitingAggregationLast)
	return err
}
