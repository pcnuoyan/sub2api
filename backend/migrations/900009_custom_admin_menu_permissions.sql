-- 升级时沿用 GetFirstAdmin 的选择顺序，只初始化一次，不覆盖人工维护的名单。
-- 空库还没有初始管理员，由安装流程在创建该账号时使用实际生成的 ID 写入。
WITH default_admin AS (
    SELECT ARRAY(
        SELECT id FROM users
        WHERE role = 'admin' AND status = 'active' AND deleted_at IS NULL
        ORDER BY id ASC LIMIT 1
    ) AS ids
)
INSERT INTO settings (key, value, updated_at)
SELECT 'admin_menu_permissions',
       json_build_object('request_records', ids, 'account_model_test', ids)::text,
       CURRENT_TIMESTAMP
FROM default_admin
WHERE EXISTS (SELECT 1 FROM users)
ON CONFLICT (key) DO NOTHING;

INSERT INTO setting_docs (id, setting_key, display_name, remark, updated_at)
SELECT id, key, '管理员菜单白名单',
       '默认授权首位有效管理员。request_records（内容记录）和 account_model_test（账号模型测试）分别填写管理员 users.id 正整数数组。空数组禁止访问。仅限个人 JWT，数据库修改提交后下次请求生效。',
       CURRENT_TIMESTAMP
FROM settings WHERE key = 'admin_menu_permissions'
ON CONFLICT (setting_key) DO NOTHING;
