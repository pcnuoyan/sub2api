package repository

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
)

// queueInvalidatedTurn 在持有父提问行锁时撤销失效来源的下游关联。
// 仅沿同一提问已经采信的引用传播，按调用 ID 去重，循环或并行工具路径不会重复处理。
// 下游保留原 turn_id 和正文用于管理，不能再据此认定最终回复，也不自动改挂另一提问。
func queueInvalidatedTurn(ctx context.Context, tx *sql.Tx, turnID int64, sources []int64, auxiliary bool) error {
	const invalidate = `WITH RECURSIVE affected(id) AS (
		SELECT unnest($1::bigint[])
		UNION
		SELECT child.id FROM affected a
		JOIN request_record_links l ON l.target_record_id=a.id
		JOIN request_records child ON child.id=l.record_id
		WHERE l.ref_role='consumed' AND l.relation_state IN ('resolved','pending')
		  AND child.turn_id=$2 AND child.association_state='linked' AND child.deleted_at IS NULL
	), changed AS (
		UPDATE request_records r SET association_state='conflict',association_reason='source_conflict',updated_at=NOW()
		FROM affected a WHERE r.id=a.id AND r.id<>ALL($1)
		RETURNING r.id,r.call_role
	), invalid_links AS (
		UPDATE request_record_links l SET relation_state='conflict',issue_code='source_conflict',
			retry_after=NULL,updated_at=NOW()
		FROM changed c WHERE l.record_id=c.id AND l.ref_role='consumed'
		  AND l.target_record_id IN (SELECT id FROM affected) AND l.relation_state IN ('resolved','pending')
	)
	SELECT EXISTS(SELECT 1 FROM changed WHERE call_role<>'auxiliary')`
	var affectsMain bool
	if err := tx.QueryRowContext(ctx, invalidate, pq.Array(sources), turnID).Scan(&affectsMain); err != nil {
		return err
	}
	// 只有辅助调用受影响时只更新统计，不撤销独立的主回复。
	return queueTurnSummary(ctx, tx, turnID, auxiliary && !affectsMain)
}
