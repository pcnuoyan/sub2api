-- 适用于已执行 900002_custom_account_model_test_presets.sql 的 PostgreSQL 数据库。
-- 本文件为配置修改示例，不属于自动迁移；默认回滚，不保存演示内容。
-- 请替换模型与题面后执行，核对修改前后记录；正式保存时将末尾 ROLLBACK 改成 COMMIT。
-- 只更新 candy 预设，不修改任务、历史结果或生产账号。

BEGIN;

SELECT preset_key, name, model_id, model_options, reasoning_effort,
       reasoning_options, prompt_key, prompt, expected_answer,
       enabled, is_default, sort_order, updated_at
FROM admin_account_model_test_presets
WHERE preset_key = 'candy'
FOR UPDATE;

UPDATE admin_account_model_test_presets
SET name = '糖果计算题',
    model_id = 'gpt-6-astra',
    model_options = '["gpt-6-astra"]'::jsonb,
    reasoning_effort = 'ultra',
    reasoning_options = '["", "low", "medium", "high", "ultra"]'::jsonb,
    prompt_key = 'candy',
    prompt = '小明原来有 20 颗糖，给了小红 7 颗，又从妈妈那里得到 3 颗。小明现在有多少颗糖？只输出最终数字，不要解释。',
    expected_answer = '16',
    updated_at = CURRENT_TIMESTAMP
WHERE preset_key = 'candy'
RETURNING preset_key, name, model_id, reasoning_effort, prompt, expected_answer, updated_at;

-- 演练不会持久化；确认需保存上述内容时，改为 COMMIT 后重新执行整个事务。
ROLLBACK;
