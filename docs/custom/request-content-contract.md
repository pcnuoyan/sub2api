# 内容记录接口契约

本文件按当前代码描述接口。构建、数据库验证和线上切换结果应以分版本交付记录为准。运行范围和已记录验证见 `request-content.md`，实现边界及待验收项见 `request-content-turn-plan.md`。

以下 17 个接口均位于 `/api/v1/admin`，要求个人 JWT 登录的管理员已获[内容记录访问权限](admin-menu-permissions.md)（`request_records`）。所有管理 API Key 均禁止访问。成功响应使用现有 `{code,message,data}` 包装，以下结构均指 `data`。ID 使用 JSON 字符串，时间为 RFC3339；可空字段返回 `null`。响应设置 `Cache-Control: no-store` 和 `Pragma: no-cache`。

## 用户提问接口

基础路径：`/api/v1/admin/request-turns`。

| 方法与路径 | 参数及返回 |
| --- | --- |
| `GET /` | `page` 默认1，`page_size` 为10/20/50/100、默认20；可选 `snapshot,started_after,started_before,user_id,model,state,retention,search`。返回 `{items,page,page_size,total,total_pages,snapshot}`，items 为扁平 `RequestTurn`，仅含输入预览，不含输出正文。 |
| `GET /filters` | `{users:[{id,name}],models:string[]}`；从有效提问的根调用读取用户和模型，分别最多200项。 |
| `GET /:id` | 返回下述 `RequestTurnDetail`。 |
| `GET /:id/contents` | `direction=input|output`，可选 `record_id,cursor,content_version`；返回 `TurnSourceContent`。 |
| `GET /:id/output-candidates` | 可选 `cursor`；返回 `{items:TurnOutputCandidate[],next_cursor,has_more}`，每页最多20个来源元数据，不返回正文。 |
| `GET /:id/calls` | `page` 默认1，`page_size` 为10/20/50/100、默认20；按调用 `(started_at,id)` 正序返回旧 `RequestRecordList` 数字分页结构，只含元数据。前端展开调用概况时才请求。 |
| `PATCH /:id/retention` | 使用下述 `RetentionUpdate`；成功返回更新后的 `RequestTurn`，同事务更新所属调用的到期时间。 |
| `DELETE /:id` | 返回 `{deleted:true}`；删除整条提问及所属调用正文，留下限期删除标记，不影响计费。 |

`state` 为 `execution_state`，`retention` 为 `default|override|permanent`。时间参数必须带时区。搜索对根调用用户显示名、API Key 显示名做包含匹配，对 `turn_uid`、根调用 `capture_id/request_id/client_request_id` 做精确匹配；不检索输入、输出正文或任意后续调用的请求标识。

`RequestTurn` 主要字段：

- 身份：`id,turn_uid,user_id,api_key_id,protocol,external_thread_id,external_turn_id,identity_source`。
- 来源：`root_record_id,input_record_id,final_record_id`。
- 根调用显示信息：`user_name,api_key_name,requested_model,requested_reasoning_effort`；未提供模型或推理参数时不填默认值。
- 列表预览：`input_preview,input_preview_has_more`。
- 状态：`execution_state,capture_state,completion_evidence,issue_code,call_count,tool_call_count`。
- 时间：`started_at,last_event_at,completed_at,created_at,updated_at`。
- 留存和版本：`default_retention_days,retention_source,expires_at,retention_version,retention_updated_by,aggregate_version`。

```ts
interface RequestTurnDetail {
  turn: RequestTurn
  input: TurnSourceContent | null
  final_output: TurnSourceContent | null
  unconfirmed_output: TurnSourceContent | null
  output_candidates: TurnOutputCandidate[]
  output_candidates_next_cursor: string
  output_candidates_has_more: boolean
  content_version: number
}
interface TurnSourceContent {
  record_id: string
  phase: string
  evidence: 'none' | 'final_phase' | 'protocol_end' | 'single_response'
  page: ContentPage
}
interface TurnOutputCandidate {
  record_id: string
  phase: string
  evidence: 'none' | 'final_phase' | 'protocol_end' | 'single_response'
  request_state: string
  completed_at: string | null
}
```

有已确认来源时返回 `final_output`；没有确认来源但只有一个可展示来源时返回 `unconfirmed_output`。这两种情况下详情的候选数组及候选分页信息为空。多个未确认来源只返回元数据首页，由用户选一条读取；选择候选不会把它确认为最终回复。前端不按时间选择最终来源，也不把辅助调用输出当作主回复。

只有 `association_state=linked` 的主调用可作为提问回复。来源发生冲突时，同一提问内直接或间接依赖它的已关联调用也标记为冲突。即使保留旧 `turn_id`，这些调用也不再出现在候选列表中，指定其 `record_id` 读取提问输出会被拒绝。原调用仍受原有权限和保留期限约束。

正文来源参数名称是 **`record_id`**。输入可省略，服务端使用 `input_record_id`；输出省略时要求已有 `final_record_id`，选看未确认来源时必须传相应调用 ID。服务端检查该调用属于有效提问、方向正确且允许展示。来源含明确 `final_answer` 时先按阶段过滤再分页，避免混入其他阶段。

`content_version` 是详情中的 `aggregate_version` 数值，可随正文请求提交。正文游标还绑定提问版本、来源调用、调用事实版本、方向及选定阶段；候选游标绑定提问和聚合版本。版本或来源变化返回409 `CONTENT_SOURCE_CHANGED`，前端清空旧正文并重新读取详情，不跨版本拼接。到期或删除返回404。

调用归组与提问汇总分两个事务提交。刷新后可能已看到新提问或调用，而 `call_count`、`tool_call_count`、`last_event_at` 仍待更新。主调用变更时会先推进 `aggregate_version`，清空 `final_record_id`，暂时返回 `in_progress`。清理辅助调用会登记重新汇总，若未影响主调用则保留已确认的主回复。汇总提交时版本再次推进，客户端不应假设版本号每次只增加 1。数据库内部的 `recompute_pending_at` 和 `recompute_waiting_since` 不作为接口字段返回。

## 原始调用接口

基础路径：`/api/v1/admin/request-records`，旧 ID 始终表示一次调用，不改成提问 ID。

| 方法与路径 | 参数及返回 |
| --- | --- |
| `GET /` | 原有 `page_size,page,snapshot,cursor,started_after,started_before,user_id,model,state,retention,search`，新增下述 `association,history`。 |
| `GET /filters` | `{users:[{id,name}],models:string[]}`，仅有效调用，分别最多200项。 |
| `GET /:id` | `{record:RequestRecord,input:ContentPage,output:ContentPage}`；关联调用仍可读取，但同时执行父提问期限/删除检查。 |
| `GET /:id/contents` | `direction=input|output` 和可选 `cursor`，返回 `ContentPage`。 |
| `PATCH /:id/retention` | 未关联调用使用 `RetentionUpdate`；已关联调用拒绝，返回409 `TURN_MANAGED` 和 `metadata.turn_id`。 |
| `DELETE /:id` | 未关联调用清除正文并生成删除标记；已关联调用返回409 `TURN_MANAGED`，不会自动扩为删除整条提问。 |
| `GET /config`、`PUT /config` | 内容采集配置接口继续存在，见下文。新列表顶部不提供设置按钮。 |
| `GET /stats` | 返回数字字段。进程计数为 `dropped`、`write_failed`、`aggregation_failed`。积压快照包含 `pending_roots`、`pending_records`、`pending_summaries`、`oldest_pending_seconds` 和 `backlog_sampled_at`。`backlog_stale=1` 时快照不可用或已过期。有效快照中 `backlog_alert` 表示当前告警，`backlog_growing` 和 `backlog_stalled` 分别表示持续增长和汇总停滞，均为 0 或 1。详见[积压统计](request-content.md#升级后观察积压)。 |

汇总任务和无消费引用的归组重试从本轮首次就绪起计入 `oldest_pending_seconds`，失败后的退避或重复领取不重置等待时间。内部字段 `aggregate_waiting_since` 不随调用详情返回。单条任务等待达到 300 秒即触发 `backlog_alert`，即使同时有其他汇总成功，此时 `backlog_stalled` 仍可能为 0。

`association`：

- `unlinked`：`turn_id IS NULL`，包括等待关联、无法关联、冲突和历史调用。
- `linked|pending|conflict|historical`：按 `association_state` 精确筛选。`linked` 不等价于所有 `turn_id` 非空：存在旧父关系但后续发现冲突时，应检查实际状态。
- 省略：不增加关联筛选。

`history`：

- `all` 或省略：不增加历史筛选。
- `new`：`association_state <> 'historical'`。
- `historical`：`association_state = 'historical'`。

当前实现按历史标记区分，**不是按日期或 `schema_version` 查询**；新采集事实使用 `schema_version=2`，迁移前调用标记为 `historical`。未关联页面固定 `association=unlinked`，下拉分别发送 `history=all|new|historical`。

数字分页返回：

```ts
interface RequestRecordList {
  items: RequestRecord[]
  next_cursor: string
  has_more: boolean
  page_size: number
  page: number
  total: number
  total_pages: number
  snapshot: string
}
```

传 `page` 使用数字分页，`page` 与 `cursor` 互斥；未传 `page` 时保留原游标模式。列表仅附加 `input_preview,input_preview_has_more`，不含输出正文。原调用搜索继续包含上游账号显示名等原有范围。

`RequestRecord` 以 `backend/internal/service/request_content.go` 为准。除原身份、模型、状态、时间及保留字段，增加：`turn_id,original_thread_id,original_turn_id,identity_source,client_message_id,client_response_id,previous_response_id,request_kind,call_role,ws_connection_id,ws_turn_sequence,association_state,association_reason,completion_evidence,protocol_stop_reason,delivery_state,observed_phases,data_version,aggregated_version,aggregate_retry_after,deleted_at,purge_after`。新字段为顶层字段；不要依赖所有关联字段都存在于旧 `metadata` 中。

## 正文、状态与错误

`ContentPage={items:RequestContentPart[],next_cursor:string,has_more:boolean}`，每页最多32块和32768个Unicode字符。同块按 `part_index` 合并，`text_offset` 是Unicode字符偏移，不能按UTF-16码元或字节拼接。

正文块字段：`id,record_id,direction,part_index,content_type,text_content,observed_chars,observed_bytes,stored_chars,stored_bytes,is_truncated,metadata,created_at,text_offset,text_complete,output_phase`。`content_type` 为 `text|image|audio|video|file`；媒体只有类型标记，不带原始地址。`output_phase` 为 `final_answer|unclassified|null`，输入与历史输出可为null。

| 字段 | 当前枚举与含义 |
| --- | --- |
| `request_state` | `in_progress,completed,failed,interrupted,unknown`；单次调用执行状态。 |
| `execution_state` | 上述状态另加 `waiting_tool`；整条提问状态。 |
| `capture_state` | `pending,complete,partial,unsupported,failed`；采集情况，与执行状态独立。 |
| `completion_evidence` | `none,final_phase,protocol_end,single_response`；普通单次完成不等于明确final阶段。 |
| `call_role` | `root,continuation,auxiliary`。 |
| `association_state` | `linked,pending,unlinked,conflict,historical`。 |
| `delivery_state` | **`written,failed,unknown`**；网关观察到协议终态及写出事实、已识别的中断/写入失败、证据不足。没有pending/partial枚举，也不代表客户端已经阅读。 |
| `relation_state` | `pending,resolved,conflict,expired`，用于引用关系。 |
| `retention_source` | `default,override`；是否永久以 `expires_at=null` 判断。 |

`metadata.input_state`：`captured,tool_continuation,assistant_continuation,empty,unsupported,parse_error`。`metadata.output_state`：`captured,tool_only,no_visible_output,incomplete,parse_error`。旧记录缺少原因时不从空正文猜测或补造。

可选布尔值 `metadata.question_reply=true` 表示当前工具续轮含有结构化的 Codex 异步确认回执，仅在 `metadata.input_state=tool_continuation` 时保留。新采集的回执不保存问答正文。历史记录修复只更正归属、引用和状态，保留原始内容块。提问详情仍只从 `input_record_id` 读取原提问。

`metadata.input_issue` 为可选诊断枚举：`invalid_json,invalid_input_shape,invalid_input_item,unknown_item_type,invalid_message_content,unsupported_content_part,input_reference_unavailable`。只保存固定原因，不保存原始项目类型、字段名、正文或鉴权信息。

## 采集与归组可靠性

- 工具搜索结果只保存调用标识；代理消息、压缩、配置更新和工具声明作为续轮边界，不回溯旧用户文字。明确 `compaction/memory/prewarm` 请求不保存历史输入，子代理任务文字仍可保存在辅助调用中。
- 仅有完整且无冲突的父线程、父轮次时，才使用 `parent_turn` 引用跨线程归组；同用户、同 API Key、同协议边界保持不变。辅助调用和它的工具待办不阻塞主回复，也不能替换主输入/最终回复。缺少可靠身份或主输入 message ID 冲突时仍单独保留。
- 同名嵌套父调用尚在排队时，先等待其归属明确。父调用分属不同提问时标记 `source_conflict`。后续主调用经辅助调用引用了旧回复时，旧回复也会失去最终回复资格。
- 工具结果输入引用超过 512 条或总预算 64 KiB 时，保留 `link_limit` 并阻止依据截断的引用归组。独立用户输入和仅输出引用超限不受此归组限制。
- Chat Completions、Messages、Gemini 仅在存在明确线程和工具调用 ID 时配对工具关系；Chat/Gemini 明确正常停止、全部候选结束且无工具待办时使用 `protocol_end`，截断和缺少结束证据不会升级为完成。
- 每批最多领取 50 条调用，默认未归组根调用、其他新版本、旧重试各占 20、20、10 条，可借用空位。每批最多汇总 50 个提问，同一提问合并计算。两阶段共用 2 秒预算，单项最多 1 秒。
- 缺来源重试按调用年龄退避 2/10/30/60 秒，等待窗口为 24 小时。调用与引用按同一事务开始时间判断截止点。首次处理已超窗的续轮、辅助调用仅凭截止时间内的明确来源关联。唯一且仍在排队的父调用可在截止前登记。处于 `pending/waiting_source` 的调用仅在已登记的必需来源逐项匹配时可跨窗继续归组。来源仍在排队时，两次复验的原因依次为 `waiting_aggregation`、`waiting_aggregation_last`。仍有输入块的积压根调用可单独补建，身份或期限冲突不合并。
- 删除保护沿明确父身份检查最多32层，超过上限或循环时保守拒绝读取和新增正文，但清理只依据确认的删除或到期状态，不因关联无法确认而删除正文。
- 900008 仅重排旧辅助调用的 `identity_input_conflict`。900010 仅重排符合条件的超时根调用。900011 保存首次汇总失败前的等待起点。900012 恢复丢失的复验任务、复查冲突来源的直接引用，并为仍有辅助调用删除标记且计数不符的有效提问登记汇总。900013 保留无引用重试等待起点，并撤销仍有明确引用指向已删除辅助来源的失效回复。详见[迁移说明](request-content.md#数据表与迁移)。

| HTTP | reason | 客户端处理 |
| --- | --- | --- |
| 400 | 通常无专门reason | 参数、游标或筛选组合无效。 |
| 403 | `ADMIN_MENU_FORBIDDEN` | 菜单校验未通过，检查个人 JWT 登录身份及 `request_records` 授权。 |
| 404 | 通常无专门reason | 记录不存在、已到期、已删除或来源不可读，清除已显示正文。 |
| 409 | `TURN_MANAGED` | `metadata.turn_id` 为字符串；提示查看所属提问，不自动扩大操作范围。 |
| 409 | `VERSION_CONFLICT` | 期限版本已变化；重新读取并由管理员重新确认操作。 |
| 409 | `CONTENT_SOURCE_CHANGED` | 清空旧内容、重新读取详情。 |
| 503 | 通常无专门reason | 内容模块暂时不可用。 |

## 分页和保留约定

提问/原调用主列表按 `(started_at,id)` 倒序；调用概况正序。主列表 `snapshot` 固定最大ID并绑定筛选和页大小，同次请求的count/items使用一致数据库快照。新ID在刷新后纳入；删除、到期、状态变化、未关联迁出仍会改变后续页。越界页回退到有效页，空结果 `page=1,total_pages=0`。不承诺跨时刻翻页绝不重复或遗漏，不提供实时推送。

筛选/页大小变化回第一页并清snapshot；刷新保持期望页码、清snapshot并重算时间边界；详情返回保持入口自身状态。`/calls` 数字分页没有主列表的固定最大ID快照。

```ts
interface RetentionUpdate {
  version: number
  mode: 'days' | 'date' | 'permanent' | 'default'
  days?: number
  expires_at?: string
}
```

`days` 为1..36500，从服务器当前时间起算；`date` 必须是未来且带时区；`default` 使用根提问/独立调用创建时的天数快照。不得恢复已到期内容。

配置结构为 `{version:1,enabled:boolean,retention_days:number|null,max_text_bytes:number}`。PUT 必填前三项，天数为1..36500或null；容量可省略沿用当前值，显式值为16384..16777216的整数，不得为null/0。新安装默认关闭、30天、每方向1 MiB。修改默认值仅影响之后的根请求，已关联调用统一继承提问期限。
