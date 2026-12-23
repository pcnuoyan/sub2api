-- 首次退避前保存待汇总的起点，原有调度时间和索引继续用于领取任务。
-- 已有待办直接沿用当前可知的就绪时间，不从历史提问日期推算等待时长。
ALTER TABLE request_turns ADD COLUMN IF NOT EXISTS recompute_waiting_since TIMESTAMPTZ;
COMMENT ON COLUMN request_turns.recompute_waiting_since IS '首次汇总失败前的待办时间，后续退避不重置，汇总成功后清空';
