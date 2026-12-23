# 内容记录按用户提问归组：实现范围与后续验收

原规划以 2026-12-09 的 `v0.2.28-custom.7` 为基线。当前说明包含迁移 900010～900013 和后台积压处理逻辑，历史版本的验收结果仅适用于当时的代码。

本文件保留原规划入口，现已按代码实现更新。前后端与追加迁移已落地，但“代码存在”“专项测试通过”“镜像构建完成”“线上已切换”是不同状态；本轮实际验证和镜像信息由最终交付记录提供。未完成的验收项在本文单独列出，不再将原始设计目标全部表述为已实现。

交付只构建镜像，由用户自行切换。不启动本地业务服务，不重启Docker或容器；未经用户确认不执行Git提交。

## 1. 已落地的模块边界

| 模块 | 当前实现 |
| --- | --- |
| 原始采集 | 继续按HTTP/WS调用保存record，新增客户端原始身份、引用、输出阶段、完成及写出证据。 |
| 用户提问 | 新 `request_turns` 引用根输入及选定最终输出，不复制正文。无根输入的续轮不构造伪提问。 |
| 关联事实 | 新 `request_record_links` 保存有范围的响应/工具标识，后台解析已落库事实。 |
| 前端 | 用户提问/未关联调用双入口、独立详情、候选来源、展开后加载调用、两类入口各自数字分页与筛选状态。 |
| 保留和删除 | 已关联内容统一按提问期限；旧单调用修改返回 `TURN_MANAGED`；删除正文并保留限期标记。 |
| 迁移 | 900007 增加归组结构，900008 重排特定旧辅助调用，900010 增加待汇总时间和局部索引，重排符合条件的超时根调用。900011 保存汇总等待起点，900012 为遗留异常登记复验或汇总，900013 保存无引用重试等待起点并修正已删除辅助来源的下游关联。 |

新页沿用已确认的局部风格。列表只显示输入预览，筛选右侧仅刷新；今天/7天/30天/全部，10/20/50/100条每页，默认20。详情直接显示输入与可确认回复，调用概况默认折叠。缺失模型/推理参数不填示例值。搜索仅支持根用户/API Key名称及根请求标识，不支持正文检索。

## 2. 支持范围与不会推断的情况

Responses/Codex的HTTP JSON、SSE和现有WebSocket native/passthrough/bridge路径接入身份与引用采集。白名单读取在转发改写前完成，包括 `client_metadata`、内嵌/请求头Codex轮次元数据、线程头、`previous_response_id` 与当前输入的工具引用。后续WS帧不复用握手中的轮次和请求类型。

Chat Completions、Anthropic Messages、Gemini generateContent/streamGenerateContent继续单调用采集；带新增用户输入时可建独立提问。存在明确线程和工具调用ID时可配对工具关系，缺少这些事实则不推测。Anthropic `end_turn` 可提供协议完成依据；Chat/Gemini须有明确正常结束、全部候选结束且无工具待办，截断或缺少结束证据不升级为完成。这些条件不代表所有客户端工具链均已完整支持。

归组遵循以下代码规则：

1. 基本身份范围为 `user_id+api_key_id+protocol`；两端有明确但不一致的线程时不匹配。缺少线程的响应引用可以在基本范围内寻找唯一来源，不将这种情况描述为已验证完整线程身份。
2. 完整原始 `thread_id+turn_id` 可命中同范围提问；第二份根输入须有相同稳定 `client_message_id` 才视为同一消息，否则保留 `identity_input_conflict`。不比较文本相似度。
3. 有新增用户输入而无已命中的稳定身份时创建新提问；前序response只当上下文，不把新问题并进上一问。
4. 无新输入的续轮通过唯一前序response/工具引用归组；多个引用须一致。工具标识需要线程、连接或响应范围，不能只匹配字符串。
5. 来源尚未落库时在 24 小时内重试。来源无法确认、身份冲突或人工期限不一致时不强制合并。积压超过窗口的处理见第 5 节。
6. 内部重试/换号沿用既有采集作用域；重复 `capture_id` 的Begin返回已存在有效记录。客户端无稳定身份的重发不去重。

适配器当前写入 `client` 命名空间的response/tool引用。仅在父线程、父轮次完整且无冲突时，通过 `parent_turn` 引用跨线程归组，仍限定同用户、同API Key、同协议。表允许的 `upstream` 命名空间不代表已实现任意上游ID映射，明确父身份支持也不代表所有客户端父子代理树均可恢复。历史 `upstream_response_id` 不用于推测新命名空间。

显式request_kind或subagent标志可识别辅助调用；可证明归属时纳入调用概况，其输出不作为主最终回答，其工具待办也不阻塞主回复。没有关系证据的辅助调用保持未关联。session、时间相近、账号相同、路由哈希和文本相同均不单独作为归组依据。

## 3. 正文与状态判定

明确 `commentary/analysis/reasoning/thinking`、工具参数、工具结果不保存正文。流式阶段晚到会撤销对应暂存内容；有明确 `final_answer` 时只保存最终块，读取时也先按阶段选择再分页。没有明确阶段的可见文本保存为 `unclassified`，不能仅因文本非空就称为最终回答。

完成证据为 `none/final_phase/protocol_end/single_response`。`protocol_end` 来自受支持的Anthropic `end_turn`，或满足第2节完成条件的Chat/Gemini正常结束；普通单次成功可为 `single_response`。聚合选定最终来源还要求调用成功、网关写出、无未确认关联，并排除辅助调用；`single_response` 仅适用于一个主要调用且没有工具。多个候选需要引用图证明唯一因果末端，不按时间排序猜测；图遍历最多256层，无法消歧保持unknown。

`delivery_state` 的实际枚举为 **`written/failed/unknown`**，不包含原规划的pending/partial。它只反映网关观察到的协议终态和写出/中断，不保证客户端已接收或阅读。

执行状态 `in_progress/waiting_tool/completed/failed/interrupted/unknown` 与采集状态 `pending/complete/partial/unsupported/failed` 分开。HTTP 200、调用结束、正文完整和用户提问完成不能互相替代。空输入仍区分工具续轮、助手续写、空内容、格式不支持及解析失败；旧记录不补造原因。

## 4. 实际表结构

完整 DDL、索引和约束见 `backend/migrations/` 下的 900006、900007、900008、[900010](../../backend/migrations/900010_custom_request_turn_backlog.sql)、[900011](../../backend/migrations/900011_custom_request_turn_summary_wait.sql)、[900012](../../backend/migrations/900012_custom_request_turn_recheck.sql) 和 [900013](../../backend/migrations/900013_custom_request_turn_recovery.sql)。以下为维护摘要，无需另行执行 SQL。

### `request_turns`

| 字段组 | 实际列及职责 |
| --- | --- |
| 主键与身份 | `id BIGINT` identity主键，`turn_uid UUID`唯一；`user_id,api_key_id,protocol`，可空 `external_thread_id,external_turn_id`，`identity_source`。 |
| 正文引用 | 可空FK `root_record_id,input_record_id,final_record_id`，指向原调用；不另建回复正文副本。 |
| 状态与计数 | `execution_state,capture_state,completion_evidence,issue_code,call_count,tool_call_count`。 |
| 时间 | `started_at,last_event_at,completed_at,created_at,updated_at`。根开始时间不随续轮移动。 |
| 保留 | `default_retention_days,retention_source,expires_at,retention_version,retention_updated_by`。永久为expires_at=NULL。 |
| 汇总 | `aggregate_version` 用于校验来源和分页版本。`recompute_pending_at` 表示最早可执行时间，首次退避前将原时间保存在 `recompute_waiting_since`。成功汇总时一并清空。 |
| 删除 | `deleted_at,purge_after`。 |

完整外部线程/轮次身份在 `user_id+api_key_id+protocol` 范围内唯一；根record引用唯一。列表、用户时间、到期及删除标记建立索引。主模型/推理和名称通过根调用联表读取，未增加另一套需要同步的模型快照。

### `request_record_links`

| 字段组 | 实际列及职责 |
| --- | --- |
| 所属与范围 | `id,record_id,user_id,api_key_id,protocol`。record删除时级联删除引用事实。 |
| 引用 | `ref_kind`（response/tool_call/parent_turn），`ref_role`（produced/consumed），`ref_namespace`（client/upstream），`ref_value`。当前适配范围见第2节。 |
| 作用域 | 可空且成对的 `scope_kind,scope_value`，当前主要为thread/connection/response。 |
| 解析 | `target_record_id,relation_state,issue_code`；状态pending/resolved/conflict/expired。 |
| 调度 | 可空 `retry_after`，非空 `resolve_deadline`，以及created_at/updated_at。 |

同调用的 `(record_id,ref_kind,ref_role,ref_namespace,ref_value)` 唯一；全局不对ref_value设唯一，保留冲突来源。引用查询与待办有索引；每调用512条/64 KiB预算，工具正文不进入此表。

### 扩展 `request_records`、`request_record_contents`

| 字段 | 当前用途 |
| --- | --- |
| `turn_id` | 所属提问，NULL为未归组调用。 |
| `original_thread_id,original_turn_id,identity_source,client_message_id` | 客户端改写前的身份白名单。 |
| `client_response_id,previous_response_id` | 客户端可见响应链；不混用历史上游字段。 |
| `request_kind,call_role` | 调用分类；call_role仅root/continuation/auxiliary。 |
| `ws_connection_id,ws_turn_sequence` | 连接内观察信息，不承担跨连接身份。 |
| `association_state,association_reason` | linked/pending/unlinked/conflict/historical及原因。 |
| `completion_evidence,protocol_stop_reason,delivery_state,observed_phases` | 有界协议事实，重启后可用于重新聚合。实际字段不是terminal_reason或client_write_state。 |
| `data_version,aggregated_version` | 已落库的调用事实版本和已处理关联的版本。两者相等时，所属提问仍可能等待汇总。 |
| `aggregate_retry_after` | 5秒领取窗口或后续重试时间，兼作短租约；没有独立lease/token列。 |
| `aggregate_waiting_since` | 没有消费引用时，领取归组重试前保存本轮就绪时间。重复领取沿用此值，本轮结束或写入新版本后清空。 |
| `deleted_at,purge_after` | 删除保护标记。 |
| `request_record_contents.output_phase` | final_answer/unclassified；输入和历史块可NULL。 |

新捕获写入schema_version=2；历史迁移默认association_state=historical。未关联历史范围按该标记查询，不将schema_version条件写成已经存在的SQL。

## 5. 后台处理、锁与恢复

转发只做有界提取和非阻塞入队。后台将调用、正文和引用放在同一事务中保存，推进 `data_version`。正常每秒归组一次，空闲每 5 秒检查一次。成功落库的通知可提前结束空闲等待，不能越过限速和错误退避。满批且单批不超过 500 毫秒时最多连续处理 3 批，批次失败后休息 2 秒。默认每批优先未归组的根调用，与其他新版本交错各取 20 条，另留 10 条给旧重试，各类可借用空位。单批最多 50 条调用，归组和汇总共用 2 秒预算，单项上限 1 秒。单条错误不阻断整批，日志只汇总固定错误分类。

到期引用沿 `idx_request_record_links_pending` 的 `(retry_after, record_id)` 顺序查找。每次调用仅取最早到期的待处理消费引用，时间相同则取引用 ID 最小的一条。逐条核对版本、租约、删除及有效期，最多取 50 个不同调用，再与超时调用、无引用待办合并去重，按调用就绪时间轮转。这样可避免每批先对所有到期引用去重并回查全部调用。若合格调用不足 50 个，仍可能读完到期范围。

领取使用 `FOR UPDATE SKIP LOCKED`，将 `aggregate_retry_after=NOW()+5 seconds`。领取结束后正式事务先取得同调用 `pg_advisory_xact_lock`，重读待办/事实版本，确定父提问后先锁父行再锁调用行。重复领取不会依靠不存在的claim_token判断；正确性来自事务咨询锁、行锁及当前版本/关系重新检查。进程中断后5秒窗口到期的未完成任务可被重新领取。

缺失来源按调用年龄退避 2/10/30/60 秒。关联窗口截止于调用开始后 24 小时。同名嵌套父调用有的已归组、有的仍排队时，暂缓关联新子调用。截止前已有的父调用跨窗才归组时，会唤醒仍待核对的引用，若各父调用分属不同提问则标记冲突。同一主轮次的续轮、压缩请求不会反复唤醒已解析的子调用。首次处理已超窗的续轮或辅助调用时，只有明确匹配且来源开始时间不晚于截止时间才能归组，缺失来源不额外等待。

调用和引用按数据库事务开始时间判断关联窗口，避免等待行锁期间跨过截止点后失去调度。窗口内发现唯一排队父调用时先登记其 ID。获取父提问行锁后，写入引用时再核对来源状态和引用行版本。等待期间若有同名来源唤醒该引用，旧判断回滚，由后续批次重新检查。

独立根调用即使排队超过 24 小时，仍可凭实际输入块补建提问。900010 只重排仍有效、有输入块、未关联且标记 `association_timeout` 的第 2 版根调用，排除同范围已删除或已到期的提问身份。归组仍执行冲突和期限检查。已处理超时的续轮与辅助调用、历史调用、丢失的正文不作推测性修复。

首次处理已超窗，或截止前已登记来源且仍为 `pending/waiting_source` 时，明确来源已就绪即可归组。后者要求每个必需引用在截止前就有 `target_record_id`，重查时仍须唯一且与原调用 ID 相同。来源仍在排队时，利用原有的 `association_reason` 和重试时间持久化两次复验，分别退避 1 分钟和 10 分钟。来源就绪时可提前唤醒，多个必需工具来源等全部就绪后再提前唤醒。只带完整线程和轮次的续轮要求存在唯一有效的根输入。复验重新检查身份、来源、删除和期限。仍无法确认时退出队列，不修改原始关联截止时间。

关联事务同时登记 `recompute_pending_at`。主调用变更立即撤销旧的最终回复并推进版本。已关联辅助调用仅重试来源且事实版本未变时跳过汇总。每批按待办时间和 ID 选择最多 50 个可见提问，各自锁定父行并在数据库内统计调用、去重工具、检查输出和因果关系。同批同一提问只计算一次，无需逐条读取完整调用 JSON 或正文。

来源失效时沿同一提问内的引用逐级将下游调用标记为冲突，保留其原归属用于管理。冲突调用不能作为新来源或备选回复。已关联辅助调用被清理时，在同一事务内为仍有效的父提问登记汇总。若受影响的调用均为辅助调用，则保留独立的主回复。

升级时，900012 仅恢复仍在等待来源但已失去调度的到期引用，保留原登记时间和来源 ID。对已关联到冲突来源的直接引用重新安排复验。对仍有辅助调用删除标记、计数不符且没有待办的有效提问安排汇总。已定案的超时和已有的汇总退避保持不变。

900013 沿同一有效提问中仍指向已删除辅助调用的引用逐级标记冲突。即使计数已正确，受影响的主回复也会立即撤销。其他引用重试时，已隔离的旧来源不会导致下游正文被清除。独立来源的删除、整轮删除与到期清理仍然生效。

汇总结果与待办清除同事务提交。最终候选的完成时间早于根调用开始时间时，保留原始调用，提问状态标记为 `unknown`，原因记为 `final_time_conflict`。锁冲突跳过，失败时保留待办并尝试延后 5 秒重试。即使没有新调用，重启后的批次也会继续处理待办。尚未落库的 Begin/Finish 事件仍可能随进程退出丢失。观察方法见[升级后观察积压](request-content.md#升级后观察积压)。

## 6. 保留、清理及兼容

提问初始期限来自根请求创建时快照，默认30天；所属调用 `expires_at` 在同事务镜像父期限。已归组调用的旧来源/版本是关联前信息，不能当作独立的生效期限。未关联人工覆盖与目标不一致时保留 `retention_conflict`。

旧PATCH/DELETE对已关联调用返回409 `TURN_MANAGED` 和字符串 `metadata.turn_id`；期限版本冲突为 `VERSION_CONFLICT`。前端不会把旧单调用操作自动变成整轮操作。

读取同时检查调用和父提问期限/删除状态。自动到期先使父提问不可读，再按500条批次清正文；周期清理总预算3秒。人工整轮删除仍在一个事务内锁定并清理全部所属调用，**大提问的分批人工删除尚未实现**。

删除标记当前保存7天，关联等待窗口24小时，均为代码/SQL常量。清除正文和名称等非必要显示数据后，仍保留用于拒绝迟到事件的身份及调用元数据。无稳定身份、超出保护窗口或标记清除后的重放，不承诺永久阻止。

`REQUEST_CONTENT_MODULE_DISABLED=1` 是当前代码的进程级禁用参数，停止内容写入、归组和周期清理并拒绝相关写API；不是普通enabled开关，也不是所有读取API的撤销开关。不认识新语义的旧镜像仍可能运行旧清理逻辑，不能仅把enabled改false就直接回退。回滚使用兼容构建，保留迁移和数据，不执行删表回退。

## 7. 实际接口差异摘要

完整字段与错误码以 `request-content-contract.md` 为准：

- 新路径 `/api/v1/admin/request-turns` 提供列表、filters、详情、contents、output-candidates、calls、retention和delete。
- 详情为 `{turn,input,final_output,unconfirmed_output,output_candidates,output_candidates_next_cursor,output_candidates_has_more,content_version}`；内容来源为 `{record_id,phase,evidence,page}`。
- 正文查询使用 **`record_id`**，不是source_record_id；可带content_version。正文游标绑定来源/方向/阶段/事实及聚合版本。变化时409 `CONTENT_SOURCE_CHANGED`，前端清旧正文重读。
- 多候选每页最多20个元数据，正文仍是32块/32768字符；已确认final或唯一unconfirmed时详情不再携带多候选列表。
- 未关联页面固定 `association=unlinked`（turn_id IS NULL），历史参数 **`all|new|historical`**；new/historical按association_state判断。
- `association=linked` 按状态精确筛选；发生后续冲突但仍保有旧turn_id的记录，不能简单等同于linked。
- 提问/原始主列表数字分页固定最大ID，count/items在同请求一致；calls分页没有此固定ID快照。动态删除/到期/状态及归组变化仍可改变下一页，服务端回退越界页。
- 新详情路由 `/admin/request-records/turns/:turnId`；保留 `/admin/request-records/:id`。前端用明确路由名区分详情与列表。
- 新列表移除设置按钮，原 `/request-records/config` API仍保留。

## 8. 不应宣称已经完成的能力

1. 缺少明确线程/工具ID的Chat Completions、Anthropic、Gemini跨请求工具链，以及缺少可靠父身份的第三方客户端父子代理图；不能将已支持的明确身份场景推广为任意客户端均可完整恢复。
2. 任意上游与客户端response ID变换的通用映射；当前以实际观察的客户端命名空间为主。
3. 全量历史归组、缺失正文回填、无身份重发去重、按正文相似度归组。
4. 正文全文搜索、跨页面冻结结果集、实时推送。
5. 永久审计、每条必存、客户端阅读确认、任意文本中未标记思考的自动识别。
6. 无界规模的人工整轮删除、可配置的关联/删除保护窗口、已量化的生产性能保证。

## 9. 后续验收清单与证据

以下是验收范围，不表示每项已执行或通过。分版本历史验证见 [request-content.md](request-content.md#验证记录边界)。

| 类别 | 需要核实的场景 |
| --- | --- |
| 协议事实 | 普通单次、final_answer、commentary过滤、阶段晚到、拒绝回复、仅工具、截断、缺少终态及写入失败。 |
| 关联 | 新输入带previous仍新建、多个工具来源、先消费后产生、跨线程/用户/API Key隔离、同轮不同消息冲突、辅助调用不晋升。 |
| 并发恢复 | 多进程领取、5秒窗口后恢复、同调用Finish与归组/删除/期限竞争、依赖迟到后的重验、24小时超时。 |
| 积压 | 根调用优先且各类可借位、跨天输入补建、已登记来源跨窗复验、冲突及删除保护、同批多调用合并汇总、无新调用时恢复待汇总提问、[持续写入期间清空旧积压](request-content.md#隔离环境持续写入测试)。 |
| 生命周期 | 整轮永久保留、根默认快照、迟到调用继承、人工期限冲突、删除后迟到事件、7天标记清理及旧接口保护。 |
| 数据库 | 从900006升级、CHECK/FK/索引、幂等启动、真实PostgreSQL事务及锁验证；不是只运行SQL mock。 |
| 页面 | 数字跳页、真实总数、越界回退、各入口状态保持、320/390px和深浅色、final/unconfirmed候选、折叠调用、来源409及到期404清正文。 |
| 性能 | 采集开关离线回放对比、CPU/堆/队列峰值、数据库EXPLAIN、后台积压与恢复、大提问管理员操作耗时。 |

原规划的CPU p95≤1ms、首段额外等待p95≤2ms、吞吐下降≤3%、归组延迟p95≤3秒只是待测目标；**没有测量报告时不得写成已达标或服务保证**。验证用合成/脱敏样本和隔离环境，不读取线上正文作样本，不启动用户禁止的本地业务服务。

主要实现位于 `backend/internal/pkg/requestcontent/{identity,phase}.go`、`backend/internal/handler/request_content_identity.go`、`backend/internal/service/request_turn*.go`、`backend/internal/repository/request_turn*.go` 和 `frontend/src/features/request-records/`。迁移见第 4 节。原型位于忽略目录 `output/content-turns-prototype/preview.html`，其演示数据和交互不作为后端能力证据。
