-- 归组与汇总分开提交。时间戳随首次变更保存，重复写入不向后挤压已等待的提问。
ALTER TABLE request_turns ADD COLUMN IF NOT EXISTS recompute_pending_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_request_turns_recompute
 ON request_turns(recompute_pending_at,id)
 WHERE deleted_at IS NULL AND recompute_pending_at IS NOT NULL;

-- 领取时只扫描对应的待办，避免在正常已完成的历史调用上反复查找引用。
CREATE INDEX IF NOT EXISTS idx_request_records_new_root
 ON request_records((COALESCE(aggregate_retry_after,updated_at)),id)
 WHERE deleted_at IS NULL AND association_state<>'historical'
 AND data_version>aggregated_version AND call_role='root' AND turn_id IS NULL;
CREATE INDEX IF NOT EXISTS idx_request_records_waiting
 ON request_records((COALESCE(aggregate_retry_after,updated_at)),id)
 WHERE deleted_at IS NULL AND association_state='pending' AND data_version=aggregated_version;
CREATE INDEX IF NOT EXISTS idx_request_records_unfinished
 ON request_records(started_at,id)
 WHERE deleted_at IS NULL AND association_state<>'historical'
 AND data_version=aggregated_version AND request_state='in_progress';

CREATE INDEX IF NOT EXISTS idx_request_record_links_tool_produced ON request_record_links(record_id)
 WHERE ref_kind='tool_call' AND ref_role='produced';
CREATE INDEX IF NOT EXISTS idx_request_record_links_unresolved ON request_record_links(record_id)
 WHERE ref_role='consumed' AND relation_state IN ('pending','conflict','expired');

-- 只把旧版本因排队超时遗漏、且确有输入块的根调用交还正常鉴权范围与身份校验。
-- 不复活已删除的身份，不重置人工留存，不从无输入的续轮推测用户提问。
UPDATE request_records r
 SET data_version=data_version+1, aggregate_retry_after=NULL,
     association_state='pending', association_reason=NULL, updated_at=NOW()
 WHERE r.schema_version=2 AND r.turn_id IS NULL AND r.call_role='root'
 AND r.association_state='unlinked' AND r.association_reason='association_timeout'
 AND COALESCE(r.capture_issue_code,'') NOT IN ('link_limit','identity_invalid','identity_conflict')
 AND r.deleted_at IS NULL AND (r.expires_at IS NULL OR r.expires_at>NOW())
 AND EXISTS (SELECT 1 FROM request_record_contents c WHERE c.record_id=r.id AND c.direction='input')
 AND NOT EXISTS (
   SELECT 1 FROM request_turns t WHERE t.user_id=r.user_id AND t.api_key_id=r.api_key_id
   AND t.protocol=r.protocol AND t.external_thread_id=r.original_thread_id
   AND t.external_turn_id=r.original_turn_id AND (t.deleted_at IS NOT NULL OR t.expires_at<=NOW())
 );
