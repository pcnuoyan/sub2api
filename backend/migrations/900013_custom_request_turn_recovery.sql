-- 没有消费引用的重试只能使用调用行调度。领取时保留原就绪时间，避免五秒租约重置积压时长。
ALTER TABLE request_records ADD COLUMN IF NOT EXISTS aggregate_waiting_since TIMESTAMPTZ;
COMMENT ON COLUMN request_records.aggregate_waiting_since IS '无引用归组重试首次就绪的时间，完成本轮处理后清空';

-- 旧版本清理辅助调用时，已采用该来源的下游可能仍被当作有效回复。
-- 仅沿同一有效提问中仍有删除标记的引用传播，按调用去重。保留原始正文、归属和保留期限。
WITH RECURSIVE affected(turn_id,id) AS (
    SELECT p.turn_id,p.id
    FROM request_records p JOIN request_turns t ON t.id=p.turn_id
    WHERE p.call_role='auxiliary' AND p.deleted_at IS NOT NULL
      AND t.deleted_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>NOW())
    UNION
    SELECT a.turn_id,c.id
    FROM affected a
    JOIN request_record_links l ON l.target_record_id=a.id
    JOIN request_records c ON c.id=l.record_id AND c.turn_id=a.turn_id
    WHERE l.ref_role='consumed' AND l.relation_state IN ('resolved','pending')
      AND c.deleted_at IS NULL AND c.association_state='linked'
), changed AS (
    UPDATE request_records r
    SET association_state='conflict',association_reason='source_conflict',updated_at=NOW()
    FROM affected a
    WHERE r.id=a.id AND r.deleted_at IS NULL AND r.association_state='linked'
    RETURNING r.id,r.turn_id,r.call_role
), invalid_links AS (
    UPDATE request_record_links l
    SET relation_state='conflict',issue_code='source_conflict',retry_after=NULL,updated_at=NOW()
    FROM changed c
    WHERE l.record_id=c.id AND (c.turn_id,l.target_record_id) IN (SELECT turn_id,id FROM affected)
      AND l.ref_role='consumed'
      AND l.relation_state IN ('resolved','pending')
)
UPDATE request_turns t
SET recompute_pending_at=COALESCE(t.recompute_pending_at,NOW()),aggregate_version=t.aggregate_version+1,
    execution_state='in_progress',capture_state='pending',completion_evidence='none',
    final_record_id=NULL,completed_at=NULL,issue_code=NULL,updated_at=NOW()
WHERE t.id IN (SELECT turn_id FROM changed WHERE call_role<>'auxiliary');
