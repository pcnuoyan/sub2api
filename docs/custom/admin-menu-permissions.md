# 管理员菜单白名单

在 `settings` 表找到 `key = 'admin_menu_permissions'` 的一行，修改 `value` 中的两个数组。填写登录管理员的 `users.id`，使用不带引号的正整数。

**首次初始化只给一位管理员开放两个菜单。** 新安装使用安装流程创建的管理员 ID。已有实例执行[迁移 900009](../../backend/migrations/900009_custom_admin_menu_permissions.sql) 时，如果尚无配置，按项目的 `GetFirstAdmin` 规则选择已启用、未删除且 ID 最小的管理员。已有用户但没有有效管理员时，两项均为空数组。

例如默认管理员 ID 为 1 时，初始配置如下。

```json
{"request_records":[1],"account_model_test":[1]}
```

已有配置和说明均保留，包括手动清空的名单。后续只按实际名单鉴权，新增管理员、停用原管理员或重启服务均不会自动转移授权。

| JSON 字段 | 菜单 | 授权范围 |
| --- | --- | --- |
| `request_records` | [内容记录](request-content.md) | 原始调用与提问的查询、正文、留存、删除、采集配置和统计 |
| `account_model_test` | [账号模型测试](account-model-test.md) | 读取共享预设、创建和取消任务、查询、导入及清空自己的结果 |

两个菜单独立授权，每项包含该模块的全部读写操作。只允许处于启用状态、使用个人 JWT 登录且列入对应名单的管理员访问。所有管理 API Key 均不能访问。其他菜单、原账号测试弹窗和定时检测沿用原有规则。

## 配置示例

先核对有效管理员及当前配置，保留原值以便恢复。

```sql
SELECT id, username FROM users
WHERE role = 'admin' AND status = 'active' AND deleted_at IS NULL
ORDER BY id;

SELECT value, updated_at FROM settings WHERE key = 'admin_menu_permissions';
```

下面的示例会替换两个名单，执行前请换成实际 ID。示例中管理员 1 可使用两个菜单，3 仅可使用内容记录，5 仅可使用账号模型测试。

```sql
UPDATE settings
SET value = '{"request_records":[1,3],"account_model_test":[1,5]}',
    updated_at = CURRENT_TIMESTAMP
WHERE key = 'admin_menu_permissions'
RETURNING value, updated_at;
```

移除某个 ID 即撤销该项授权。将对应数组设为 `[]` 可对所有人关闭该项。要恢复原授权，在上方语句中填回原值。无需删除整行或修改 `setting_docs` 中的维护备注。

缺少某个菜单字段时，该菜单拒绝访问。配置读取失败、JSON 无效、字段重复或名单类型错误时，两个菜单均拒绝访问。

## 生效与核对

数据库事务提交后，下一次受控接口请求即按新名单校验。刷新页面或等待用户信息自动刷新（正常约 60 秒）即可同步菜单。可用个人登录会话检查 `GET /api/v1/auth/me`，其中 `data.admin_menu_permissions` 仅返回当前用户获准的菜单标识，如 `["request_records"]`，不会返回其他用户的 ID。

未授权管理员看不到对应菜单，直达页面会被拦截。菜单校验拒绝请求时返回 HTTP 403，`reason` 为 `ADMIN_MENU_FORBIDDEN`，`metadata.menu_code` 标明对应菜单。
