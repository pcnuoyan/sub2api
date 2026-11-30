-- 配置说明沿用同 Key 的 settings.id，只调整说明表，不修改业务配置表。
-- 由迁移执行器管理事务；正式执行时应在外层事务设置有限的 lock_timeout。
LOCK TABLE settings IN SHARE MODE;
LOCK TABLE setting_docs IN ACCESS EXCLUSIVE MODE;

DO $migration$
BEGIN
    -- 两阶段 ID 映射使用负数暂存，必须先确认原 ID 和目标 ID 均为正数。
    IF EXISTS (SELECT 1 FROM setting_docs WHERE id <= 0) THEN
        RAISE EXCEPTION 'setting_docs ID 对齐失败：现有说明 ID 必须为正数';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM setting_docs AS d
        JOIN settings AS s ON s.key = d.setting_key
        WHERE s.id <= 0
    ) THEN
        RAISE EXCEPTION 'setting_docs ID 对齐失败：对应 settings.id 必须为正数';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM setting_docs AS d
        LEFT JOIN settings AS s ON s.key = d.setting_key
        WHERE s.id IS NULL
    ) THEN
        RAISE EXCEPTION 'setting_docs ID 对齐失败：存在未对应 settings.key 的说明';
    END IF;

    -- 避免修改说明主键时影响其他表，已有引用必须由维护人员单独处理。
    IF EXISTS (
        SELECT 1
        FROM pg_catalog.pg_constraint
        WHERE contype = 'f'
          AND confrelid = 'setting_docs'::regclass
    ) THEN
        RAISE EXCEPTION 'setting_docs ID 对齐失败：存在引用说明表的外键';
    END IF;
END;
$migration$;

-- 允许在独立事务中重复验证迁移，暂时移除本迁移创建的 ID 维护触发器。
DROP TRIGGER IF EXISTS trg_custom_setting_docs_align_id ON setting_docs;

-- 先清空正数 ID 空间，再按 Key 映射，避免旧主键与目标主键交叉占用。
UPDATE setting_docs SET id = -id;

UPDATE setting_docs AS d
SET id = s.id
FROM settings AS s
WHERE s.key = d.setting_key;

-- ID 不再独立自增；保留原有闲置 sequence，避免引入额外删除操作。
ALTER TABLE setting_docs ALTER COLUMN id DROP DEFAULT;
COMMENT ON COLUMN setting_docs.id IS '沿用同 setting_key 对应的 settings.id，由说明表写入触发器赋值，不独立自增';

CREATE OR REPLACE FUNCTION custom_setting_docs_align_id()
RETURNS TRIGGER
LANGUAGE plpgsql
SECURITY INVOKER
AS $function$
DECLARE
    source_id BIGINT;
BEGIN
    -- 使用触发表所属 schema 定位配置表，避免 search_path 指向其他环境。
    -- 行锁仅保证本次事务内源主键稳定，不在 settings 表上建立同步触发器。
    EXECUTE format(
        'SELECT id FROM %I.settings WHERE key = $1 FOR KEY SHARE',
        TG_TABLE_SCHEMA
    )
    INTO source_id
    USING NEW.setting_key;

    IF source_id IS NULL THEN
        RAISE EXCEPTION 'setting_docs 写入失败：请先创建对应的 settings.key（%）', NEW.setting_key
            USING ERRCODE = '23503';
    END IF;

    NEW.id := source_id;
    RETURN NEW;
END;
$function$;

CREATE TRIGGER trg_custom_setting_docs_align_id
BEFORE INSERT OR UPDATE ON setting_docs
FOR EACH ROW
EXECUTE FUNCTION custom_setting_docs_align_id();
