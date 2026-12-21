# 自有系统配置说明

建表迁移：`backend/migrations/900003_custom_setting_docs.sql`。

说明补齐迁移：`backend/migrations/900004_custom_setting_docs_catalog.sql`。

主键对齐迁移：`backend/migrations/900005_custom_setting_docs_align_ids.sql`。

`settings` 保存应用实际读取的配置值；`setting_docs` 单独保存配置项的中文名称和维护备注。两表通过 `setting_docs.setting_key = settings.key` 查询关联，不建立外键。

说明表的备注没有业务效力，修改备注不会修改站点配置。当前后台页面暂不展示这张表的名称或备注。

## 表结构

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `id` | `BIGINT`，主键 | 沿用同 Key 的 `settings.id`，由说明表写入触发器赋值，不独立自增 |
| `setting_key` | `VARCHAR(100) NOT NULL UNIQUE` | 对应 `settings.key` 的非空唯一配置标识 |
| `display_name` | `VARCHAR(100) NOT NULL` | 配置项中文名称 |
| `remark` | `TEXT NOT NULL DEFAULT ''` | 用途与填写说明 |
| `updated_at` | `TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP` | 说明更新时间 |

## 初始化范围

| 配置 Key | 名称 | Key 缺失时创建的值 |
| --- | --- | --- |
| `site_name` | 站点名称 | `Sub2API` |
| `site_logo` | 站点 Logo | 空字符串 |
| `site_subtitle` | 站点副标题 | `Subscription to API Conversion Platform` |
| `home_content` | 首页自定义内容 | 空字符串 |
| `contact_info` | 客服联系方式 | 空字符串 |
| `doc_url` | 文档链接 | 空字符串 |

这六项缺省值与现有后端配置读取逻辑一致。初始化只补缺失行：说明表使用 `ON CONFLICT (setting_key) DO NOTHING`，配置表使用 `ON CONFLICT (key) DO NOTHING`。已有名称、备注、配置值（包括空字符串）和更新时间均不会被覆盖。

迁移由现有执行器管理事务，文件不包含 `BEGIN` 或 `COMMIT`。迁移只新增说明表并补齐上述 Key，不调整业务代码、Ent 模型或历史迁移。

## 其他配置的用途说明

`900004` 按现有代码核对认证、用户默认配置、支付、邮件、模型调度、监控及界面设置的用途。备注记录格式、可核实的默认行为和适用条件；内部同步状态、迁移标记及已废弃开关会明确标注，不能视为普通业务参数。

此迁移仅为 `settings` 中已存在且已核实用途的 Key 增加说明，不新增配置 Key，不修改配置值，也不覆盖维护人员已有的名称、备注和更新时间。管理员确认状态采用 `admin_compliance_acknowledgement:<管理员ID>` 模式匹配，迁移不固化某个环境的管理员 ID。

说明是当前源码行为的记录，不会自动随上游升级改变。后续新 Key、改名、参数格式或消费逻辑变化，需要再核对并补充；不要为未知 Key 自动填入猜测用途。

## 说明主键与配置主键

`900005` 将现有 `setting_docs.id` 按 Key 对齐为对应的 `settings.id`，保持名称、备注和说明更新时间不变。迁移只修改说明表及其维护函数，不修改 `settings` 的结构、配置值或更新时间，不添加外键，也不在 `settings` 上创建触发器。

迁移先持有 `settings` 的 `SHARE` 锁和 `setting_docs` 的 `ACCESS EXCLUSIVE` 锁，确认现有说明 ID 与匹配的配置 ID 均为正数、没有孤立说明、没有其他外键引用说明表，然后用负数 ID 暂存完成映射，避免主键互相占用。锁会在迁移事务中短暂阻止配置写入及说明表访问；正式执行应在外层事务设置 `lock_timeout = '5s'`，获取锁失败时回滚并择时重试。迁移文件不自行开启或提交事务。

对齐后，说明表撤销 `id` 的独立自增默认值，保留原有闲置 sequence。仅在说明表上创建 `BEFORE INSERT OR UPDATE` 触发器：每次写入按当前 `setting_key` 查询同 schema 的 `settings.id`，自动设置说明 ID；即使调用方显式填写了其他 ID，也会使用查询得到的 ID。未知 Key 会明确报错，必须先在 `settings` 中创建对应配置，再新增说明。触发器以调用方权限执行，不使用 `SECURITY DEFINER`；维护账号需具备查询并对源配置行加 `FOR KEY SHARE` 锁的权限。

触发器仅在说明表写入时执行，不会由源表推送同步。若后续重命名 `settings.key`、删除后重新创建配置或修改 `settings.id`，应再次核对说明关联及 ID，按维护方案处理差异；不要把这项机制视为源表变更的自动级联。

新增说明时省略 `id` 即可：

```sql
INSERT INTO setting_docs (setting_key, display_name, remark)
VALUES ('site_name', '站点名称', '显示在站点页面中的品牌名称，实际值维护在 settings.value。')
ON CONFLICT (setting_key) DO NOTHING;
```

下列查询应返回零行；它同时检查孤立说明与 ID 不一致，不输出配置值：

```sql
SELECT d.setting_key,
       d.id AS doc_id,
       s.id AS setting_id
FROM setting_docs AS d
LEFT JOIN settings AS s ON s.key = d.setting_key
WHERE s.id IS NULL OR d.id IS DISTINCT FROM s.id
ORDER BY d.setting_key;
```

## 查询配置说明

以下只读查询覆盖全部已配置 Key，不输出配置值，避免批量查询时展示认证信息：

```sql
SELECT d.id,
       s.key AS setting_key,
       d.display_name,
       d.remark,
       d.updated_at AS remark_updated_at
FROM settings AS s
LEFT JOIN setting_docs AS d ON d.setting_key = s.key
ORDER BY s.key;
```

人工修改说明时，应同步更新 `setting_docs.updated_at`。实际品牌信息仍需修改对应的 `settings.value`，并同步更新 `settings.updated_at`。

升级或增加配置后，可以检查尚未补充说明的 Key：

```sql
SELECT s.key
FROM settings AS s
LEFT JOIN setting_docs AS d ON d.setting_key = s.key
WHERE d.id IS NULL
   OR btrim(d.display_name) = ''
   OR btrim(d.remark) = ''
ORDER BY s.key;
```

已执行的迁移文件必须保持不变；新增说明、修订用途或调整关联规则应新建迁移，不修改 `900003`、`900004`、`900005` 或已有迁移校验和。历史迁移按执行器记录保持原有顺序，不应在 `900005` 之后手工重跑旧迁移。

## 配置生效与缓存

升级时由 `900009` 初始化[管理员菜单白名单](admin-menu-permissions.md)并补齐说明。新安装在创建管理员时写入。该项 `admin_menu_permissions` 按受控请求直接读取，数据库提交后无需重启服务或在后台重新保存设置。

直接用 SQL 修改 `settings.value` 不会触发应用设置服务的缓存失效回调；`updated_at` 的变化也不是缓存刷新通知。需要同步刷新应用配置缓存，再刷新浏览器，才能确认站点名称、Logo 等显示已更新。仅刷新浏览器不保证应用端缓存失效。

可以通过现有管理员设置保存流程触发应用缓存刷新；保存前应重新读取并核对当前配置，避免旧页面数据覆盖刚修改的值。本说明不要求重启 Docker 或容器。

维护备注不参与应用缓存，也不会改变已经保存的业务配置。此文件仅提供结构及维护说明，数据库实际执行结果应以对应环境的迁移记录和查询结果为准。
