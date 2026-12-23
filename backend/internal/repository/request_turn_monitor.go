package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// TurnBacklog 在同一快照中统计新版本、跨天复验、到期重试和待汇总提问。
// 同一调用的多条到期引用只算一次。汇总等待从本轮首次就绪时计算，重试退避不重置等待时长。
func (r *requestContentRepository) TurnBacklog(ctx context.Context) (service.RequestTurnBacklog, error) {
	const query = `WITH retries AS (
		SELECT id,started_at+INTERVAL '24 hours' AS ready_at
		FROM request_records
		WHERE deleted_at IS NULL AND association_state<>'historical' AND data_version=aggregated_version
		  AND request_state='in_progress' AND started_at<=NOW()-INTERVAL '24 hours'
		UNION ALL
		SELECT r.id,CASE WHEN r.aggregate_waiting_since IS NOT NULL THEN r.aggregate_waiting_since
			WHEN r.association_reason IN ($1,$2)
			THEN COALESCE(r.aggregate_retry_after,(
				SELECT MIN(l.retry_after) FROM request_record_links l
				WHERE l.record_id=r.id AND l.ref_role='consumed' AND l.relation_state='pending'
			)) ELSE COALESCE(r.aggregate_retry_after,r.updated_at) END
		FROM request_records r
		WHERE r.deleted_at IS NULL AND r.association_state='pending' AND r.data_version=r.aggregated_version
		  AND (r.aggregate_waiting_since IS NOT NULL OR r.association_reason IN ($1,$2) OR (
		    (r.aggregate_retry_after IS NULL OR r.aggregate_retry_after<=NOW())
		    AND NOT EXISTS(SELECT 1 FROM request_record_links p WHERE p.record_id=r.id AND p.ref_role='consumed')))
		UNION ALL
		SELECT record_id,MIN(retry_after) FROM request_record_links
		WHERE ref_role='consumed' AND relation_state='pending' AND retry_after<=NOW()
		GROUP BY record_id
	), pending AS (
		SELECT call_role,turn_id,updated_at AS ready_at FROM request_records
		WHERE deleted_at IS NULL AND (expires_at IS NULL OR expires_at>NOW())
		  AND association_state<>'historical' AND data_version>aggregated_version
		UNION ALL
		SELECT r.call_role,r.turn_id,d.ready_at
		FROM (SELECT id,MIN(ready_at) AS ready_at FROM retries GROUP BY id) d
		JOIN request_records r ON r.id=d.id
		WHERE r.deleted_at IS NULL AND (r.expires_at IS NULL OR r.expires_at>NOW())
		  AND r.association_state<>'historical' AND r.data_version=r.aggregated_version
	), calls AS (
		SELECT COUNT(*) FILTER(WHERE call_role='root' AND turn_id IS NULL) AS roots,
		       COUNT(*) AS total, MIN(ready_at) AS oldest FROM pending
	), summaries AS (
		SELECT COUNT(*) AS total, MIN(COALESCE(recompute_waiting_since,recompute_pending_at)) AS oldest FROM request_turns
		WHERE deleted_at IS NULL AND (expires_at IS NULL OR expires_at>NOW()) AND recompute_pending_at IS NOT NULL
	)
	SELECT c.roots,c.total,s.total,
	       GREATEST(0,FLOOR(EXTRACT(EPOCH FROM NOW()-LEAST(c.oldest,s.oldest))))::bigint
	FROM calls c CROSS JOIN summaries s`
	var out service.RequestTurnBacklog
	err := r.db.QueryRowContext(ctx, query, waitingAggregation, waitingAggregationLast).Scan(
		&out.PendingRoots, &out.PendingRecords, &out.PendingSummaries, &out.OldestPendingSeconds)
	return out, err
}
