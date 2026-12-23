-- 旧事务跨过截止点可能留下等待中的调用，但引用已过期、没有可领取的重试。
-- 保留原登记时间与来源 ID，交由后台逐项复验。已定案的超时、历史调用和删除标记不参与。
UPDATE request_record_links l
SET relation_state='pending',retry_after=NOW()
FROM request_records r
WHERE r.id=l.record_id AND r.schema_version=2 AND r.turn_id IS NULL
  AND r.association_state='pending' AND r.association_reason='waiting_source'
  AND r.deleted_at IS NULL AND (r.expires_at IS NULL OR r.expires_at>NOW())
  AND l.ref_role='consumed' AND l.relation_state='expired' AND l.resolve_deadline<=NOW()
  AND NOT EXISTS (
    SELECT 1 FROM request_record_links active WHERE active.record_id=r.id
      AND active.ref_role='consumed' AND active.relation_state='pending' AND active.retry_after IS NOT NULL
  );

-- 已经沿冲突来源关联的调用需要重新校验。只通知直接使用者，由正常归组事务处理其余下游。
UPDATE request_record_links l
SET relation_state='pending',retry_after=NOW(),updated_at=NOW()
FROM request_records p, request_records c, request_turns t
WHERE p.id=l.target_record_id AND c.id=l.record_id AND t.id=c.turn_id AND p.turn_id=t.id
  AND p.association_state='conflict' AND c.association_state='linked'
  AND p.deleted_at IS NULL AND c.deleted_at IS NULL
  AND t.deleted_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>NOW())
  AND l.ref_role='consumed' AND l.relation_state='resolved';

-- 利用尚存的删除标记定位失去辅助调用的有效提问。已有待办、退避时间及已正确汇总的提问保持不变。
UPDATE request_turns t SET recompute_pending_at=NOW()
WHERE t.recompute_pending_at IS NULL AND t.deleted_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>NOW())
  AND t.id IN (
    SELECT r.turn_id FROM request_records r
    WHERE r.deleted_at IS NOT NULL AND r.call_role='auxiliary' AND r.turn_id IS NOT NULL
  )
  AND t.call_count<>(SELECT COUNT(*) FROM request_records c WHERE c.turn_id=t.id AND c.deleted_at IS NULL);
