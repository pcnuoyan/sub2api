-- 新增版本与旧关联重试分池调度，避免长期缺来源的记录挤占新数据处理名额。
CREATE INDEX idx_request_records_fresh_ready
 ON request_records((COALESCE(aggregate_retry_after,updated_at)),id)
 WHERE deleted_at IS NULL AND association_state<>'historical' AND data_version>aggregated_version;
CREATE INDEX idx_request_records_retry_ready
 ON request_records((COALESCE(aggregate_retry_after,updated_at)),id)
 WHERE deleted_at IS NULL AND association_state<>'historical' AND data_version=aggregated_version;

-- 旧版把带有历史输入的辅助压缩调用误当成第二个主提问；仅重新调度这类确定问题。
-- 不补造缺失正文，不放宽主提问的不同 message_id 冲突，也不复活已删除或已过期记录。
UPDATE request_records
 SET data_version=data_version+1,aggregate_retry_after=NULL,updated_at=NOW()
 WHERE call_role='auxiliary' AND association_state='conflict'
 AND association_reason='identity_input_conflict'
 AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at>NOW());
