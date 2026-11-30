-- 纯 PostgreSQL SQL：连接目标 Sub2API 数据库后，整段选中执行。
-- 适用：已完成初始化的自有 v0.2.25-custom.3；目标业务表位于 public schema。
-- 包含 900001～900005 原始迁移；已执行迁移校验后跳过，不覆盖已有配置。
-- 新建测试预设默认为 gpt-6-astra / ultra；保留已有预设参数和说明。
-- 单条 DO 为原子操作，报错不会保留本条SQL的部分修改。
-- 自动提交开启时成功后持久化；手动事务模式需由客户端提交，报错后先回滚。
-- 不需要命令行、psql指令、服务器文件路径，也不会重启容器。
DO $custom_tables_install$
DECLARE
    migration_item RECORD;
    recorded_checksum TEXT;
    applied_count INTEGER := 0;
    skipped_count INTEGER := 0;
    preset_count BIGINT;
    documentation_count BIGINT;
    undocumented_count BIGINT;
BEGIN
    PERFORM set_config('search_path', 'public', true);
    PERFORM set_config('lock_timeout', '5s', true);
    IF NOT pg_try_advisory_xact_lock(694208311321144027) THEN
        RAISE EXCEPTION '其他实例正在执行数据库迁移，请稍后重新执行整条SQL';
    END IF;
    IF to_regclass('settings') IS NULL OR to_regclass('users') IS NULL
       OR to_regclass('accounts') IS NULL OR to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION '请先完成 Sub2API 正常初始化；本SQL只补自有表，不能初始化完整业务数据库';
    END IF;

    FOR migration_item IN
        SELECT * FROM (VALUES
        (1, '900001_custom_account_model_tests.sql', '668a72677415da4b72a53370e27bd699b68eba666c1d59fb2a9ca07eb4098317', $source_migration_1$-- 自有功能使用独立高位编号，避免与上游正常递增迁移重名。
-- 本模块仅用于管理员手动测试，不创建定时任务或公开结果入口。
CREATE TABLE IF NOT EXISTS admin_account_model_test_state (
    admin_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    cleared_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS admin_account_model_test_jobs (
    id UUID PRIMARY KEY,
    admin_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    requested_at TIMESTAMPTZ NOT NULL,
    job_data JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_admin_account_model_test_jobs_admin
    ON admin_account_model_test_jobs(admin_id, requested_at DESC);

CREATE TABLE IF NOT EXISTS admin_account_model_test_results (
    admin_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    requested_at TIMESTAMPTZ NOT NULL,
    job_data JSONB NOT NULL,
    PRIMARY KEY (admin_id, account_id)
);
CREATE INDEX IF NOT EXISTS idx_admin_account_model_test_results_recent
    ON admin_account_model_test_results(admin_id, requested_at DESC);
$source_migration_1$),
        (2, '900002_custom_account_model_test_presets.sql', '0dae6afdf0b0436f4a48949ffb96146aed664b0344d003ca4ba0ab59d7aacf2b', $source_migration_2$-- 管理员共享的测试预设；修改此表只影响之后读取的默认参数，不改写历史任务快照。
CREATE TABLE IF NOT EXISTS admin_account_model_test_presets (
    preset_key VARCHAR(64) PRIMARY KEY
        CHECK (preset_key ~ '^[a-z0-9][a-z0-9_-]{0,63}$' AND preset_key <> 'custom'),
    name VARCHAR(100) NOT NULL
        CHECK (name ~ '[^[:space:]]' AND name !~ '[[:cntrl:]]'),
    prompt_key VARCHAR(16) NOT NULL CHECK (prompt_key IN ('candy', 'pelican', 'custom')),
    model_id TEXT NOT NULL DEFAULT 'gpt-6-astra'
        CHECK (octet_length(model_id) BETWEEN 1 AND 200 AND model_id !~ '[[:space:][:cntrl:]]'),
    model_options JSONB NOT NULL DEFAULT '["gpt-6-astra"]'::jsonb
        CHECK (jsonb_typeof(model_options) = 'array' AND jsonb_array_length(model_options) <= 100),
    reasoning_effort VARCHAR(16) NOT NULL DEFAULT 'ultra'
        CHECK (reasoning_effort IN ('', 'none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra')),
    reasoning_options JSONB NOT NULL DEFAULT '["", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"]'::jsonb
        CHECK (jsonb_typeof(reasoning_options) = 'array'
            AND jsonb_array_length(reasoning_options) BETWEEN 1 AND 9
            AND reasoning_options <@ '["", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"]'::jsonb
            AND reasoning_options @> jsonb_build_array(reasoning_effort)),
    prompt TEXT NOT NULL CHECK (octet_length(prompt) BETWEEN 1 AND 16384 AND prompt ~ '[^[:space:]]'),
    expected_answer TEXT NOT NULL DEFAULT '' CHECK (octet_length(expected_answer) <= 4096),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    is_default BOOLEAN NOT NULL DEFAULT FALSE CHECK (NOT is_default OR enabled),
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_admin_account_model_test_presets_default
    ON admin_account_model_test_presets(is_default) WHERE enabled AND is_default;

COMMENT ON TABLE admin_account_model_test_presets IS '全体管理员共享的账号模型测试预设；不存储账号密钥或代理凭据';
COMMENT ON COLUMN admin_account_model_test_presets.preset_key IS '预设唯一标识，custom 为前端自定义选项保留值';
COMMENT ON COLUMN admin_account_model_test_presets.name IS '页面显示名称';
COMMENT ON COLUMN admin_account_model_test_presets.prompt_key IS '题目执行类型：candy/custom 为文本，pelican 额外验证并预览 SVG';
COMMENT ON COLUMN admin_account_model_test_presets.model_id IS '选择本预设时使用的默认模型，仍可在页面临时修改';
COMMENT ON COLUMN admin_account_model_test_presets.model_options IS '模型候选字符串数组，最多 100 个；默认模型可不在数组内';
COMMENT ON COLUMN admin_account_model_test_presets.reasoning_effort IS '默认推理强度；空字符串表示使用模型默认设置';
COMMENT ON COLUMN admin_account_model_test_presets.reasoning_options IS '允许页面选择的推理强度数组，不得重复，必须包含默认推理强度';
COMMENT ON COLUMN admin_account_model_test_presets.prompt IS '实际发送给模型的测试题，最多 16 KiB';
COMMENT ON COLUMN admin_account_model_test_presets.expected_answer IS '人工核对用参考答案，不作为自动正确性判定';
COMMENT ON COLUMN admin_account_model_test_presets.is_default IS '打开页面默认使用的预设；最多一个启用预设可设为默认';
COMMENT ON COLUMN admin_account_model_test_presets.sort_order IS '升序展示；相同顺序按预设标识排序';
COMMENT ON COLUMN admin_account_model_test_presets.updated_at IS '通过 SQL 修改配置时同步设置为 CURRENT_TIMESTAMP';

-- 只初始化缺失预设；再次执行迁移不会覆盖管理员已修改的题目或参数。
INSERT INTO admin_account_model_test_presets
    (preset_key, name, prompt_key, model_id, model_options, reasoning_effort, prompt, expected_answer, is_default, sort_order)
VALUES
    ('candy', '糖果计算题', 'candy', 'gpt-6-astra', '["gpt-6-astra"]'::jsonb, 'ultra',
     '小明原来有 12 颗糖，给了小红 5 颗，又从妈妈那里得到 2 颗。小明现在有多少颗糖？只输出最终数字，不要解释。',
     '9', TRUE, 10),
    ('pelican', '鹈鹕骑自行车', 'pelican', 'gpt-6-astra', '["gpt-6-astra"]'::jsonb, 'ultra',
     '请返回一份完整、可独立打开的 HTML，包含 SVG 2D 动画：一只鹈鹕骑自行车。使用内联 SVG 和 CSS 或 SVG 动画展示车轮转动、踩踏和鹈鹕的动作。不要使用 JavaScript、外部资源、图片、链接或网络请求。直接输出 HTML 源码，不要解释。',
     '', FALSE, 20)
ON CONFLICT DO NOTHING;
$source_migration_2$),
        (3, '900003_custom_setting_docs.sql', 'dcd82db1895158c866894f2256bb79f37ea6322e5f34f4a7e5c70ef4a8b9d7f6', $source_migration_3$-- 自有配置说明表只保存维护备注，不参与业务配置读取，也不与 settings 建立外键。
CREATE TABLE IF NOT EXISTS setting_docs (
    id BIGSERIAL PRIMARY KEY,
    setting_key VARCHAR(100) NOT NULL UNIQUE,
    display_name VARCHAR(100) NOT NULL,
    remark TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

COMMENT ON TABLE setting_docs IS '自有系统配置说明，仅供维护人员查阅；备注无业务效力，后台暂不展示';
COMMENT ON COLUMN setting_docs.id IS '配置说明的自增主键';
COMMENT ON COLUMN setting_docs.setting_key IS '对应 settings.key 的非空唯一配置标识，不建立外键';
COMMENT ON COLUMN setting_docs.display_name IS '配置项中文显示名称，仅用于维护说明';
COMMENT ON COLUMN setting_docs.remark IS '配置用途与填写说明，不作为业务配置值读取';
COMMENT ON COLUMN setting_docs.updated_at IS '说明最后更新时间；人工修改说明时同步设置 CURRENT_TIMESTAMP';

-- 只补充缺失说明，保留维护人员已有的名称、备注及更新时间。
INSERT INTO setting_docs (setting_key, display_name, remark)
VALUES
    ('site_name', '站点名称', '显示在页面标题、首页及邮件中的品牌名称；未配置或为空时使用 Sub2API。实际值维护在 settings.value。'),
    ('site_logo', '站点 Logo', '页面 Logo，并复用于浏览器标签图标；可填写浏览器可访问的图片 URL、站内相对路径或完整图片 data URI；留空使用默认 Logo。实际值维护在 settings.value。'),
    ('site_subtitle', '站点副标题', '显示在登录和注册页面；未配置或为空时使用 Subscription to API Conversion Platform。实际值维护在 settings.value。'),
    ('home_content', '首页自定义内容', '支持 Markdown 或 HTML；填写 http/https URL 时作为 iframe 首页，目标页面需允许嵌入；留空使用默认首页。实际值维护在 settings.value。'),
    ('contact_info', '客服联系方式', '展示在兑换、个人资料等页面的客服联系方式，例如微信、QQ 或邮箱；留空不提供自定义联系信息。实际值维护在 settings.value。'),
    ('doc_url', '文档链接', '站点帮助文档入口的完整 http/https URL；留空隐藏文档链接。实际值维护在 settings.value。')
ON CONFLICT (setting_key) DO NOTHING;

-- 只创建缺失的配置 Key；已有值（包括空值）及其更新时间均保持不变。
-- 为新行显式提供更新时间，兼容历史实例可能缺少 SQL DEFAULT 的情况。
INSERT INTO settings (key, value, updated_at)
VALUES
    ('site_name', 'Sub2API', CURRENT_TIMESTAMP),
    ('site_logo', '', CURRENT_TIMESTAMP),
    ('site_subtitle', 'Subscription to API Conversion Platform', CURRENT_TIMESTAMP),
    ('home_content', '', CURRENT_TIMESTAMP),
    ('contact_info', '', CURRENT_TIMESTAMP),
    ('doc_url', '', CURRENT_TIMESTAMP)
ON CONFLICT (key) DO NOTHING;
$source_migration_3$),
        (4, '900004_custom_setting_docs_catalog.sql', '71cf5d7ea3e9e39d3e4053d23d2b6ee7c00d51d529a81ab063cbd9dea560a4b1', $source_migration_4$-- 补齐当前已配置 Key 的用途说明，不创建或修改 settings 配置值。
-- 已存在的说明由维护人员管理，重复执行不覆盖名称、备注或更新时间。
INSERT INTO setting_docs (setting_key, display_name, remark)
SELECT catalog.setting_key, catalog.display_name, catalog.remark
FROM (VALUES
    ('ALIPAY_FORCE_QRCODE', '支付宝强制二维码', '用途：让收银台支付宝支付优先展示二维码，避免移动端自动跳转。格式：true/false；仅严格 true 开启，缺失默认关闭。适用：支付宝可见支付方式，属于前端支付流程选项，不是停用支付宝通道；通过后台支付设置保存，重新获取收银台配置后使用。'),
    ('ALIPAY_MOBILE_PRECREATE_DEEP_LINK', '支付宝移动端预下单唤起', '用途：移动端使用支付宝当面付 precreate 返回二维码，再生成应用唤起链接。格式：true/false，缺失默认关闭；同名环境变量存在且能解析为布尔时覆盖数据库值。仅对移动端且实际选中官方 alipay 实例生效；通过后台支付设置保存后用于后续新订单，环境覆盖仍优先。'),
    ('BALANCE_PAYMENT_DISABLED', '禁止余额充值', '用途：禁止创建 balance 类型的在线充值订单，并配合订阅开关控制站点计费入口。格式：true/false；true 表示禁止，缺失默认 false（允许）。不等于禁用已有余额的 API 消费，也不禁止 subscription 订单；通过后台支付/站点计费设置保存，后续创建订单时检查。'),
    ('BALANCE_RECHARGE_MULTIPLIER', '余额充值到账倍率', '用途：把用户输入的支付金额换算为 USD 余额基数，基数=输入金额×倍率，保留两位小数，赠金另算。格式：大于0的有限小数，最多6位小数；缺失、非法或非正值运行时回退1。仅余额充值，不用于订阅汇率。通过后台支付设置保存，影响后续读取及新订单，不重算已经创建订单的金额快照。'),
    ('CANCEL_RATE_LIMIT_ENABLED', '取消订单次数限制开关', '用途：按用户统计窗口内 ORDER_CANCELLED 审计记录，达到次数后阻止继续创建新订单；不是直接限制取消按钮。格式：true/false；缺失默认关闭，最大次数<=0也不启用；统计查询失败放行。通过后台支付设置保存，后续创建订单检查。'),
    ('CANCEL_RATE_LIMIT_MAX', '取消订单次数上限', '用途：取消限流开启时，用户窗口内取消次数达到本值即拒绝新建支付订单。格式：整数次数；缺失或无法解析默认10，读取到<=0则不限制，后台正数序列化对非正值写空后回到默认。与窗口长度、单位、模式共同使用；通过后台支付设置保存，后续下单检查。'),
    ('CANCEL_RATE_LIMIT_UNIT', '取消限流窗口单位', '用途：定义取消次数统计窗口单位。格式：minute/hour/day；空值按day，非minute/day的其他值在计算中按hour处理，应只填标准值。窗口长度由 CANCEL_RATE_LIMIT_WINDOW 提供；通过后台支付设置保存，限流开关启用后的新订单检查使用。'),
    ('CANCEL_RATE_LIMIT_WINDOW', '取消限流窗口长度', '用途：设置用户取消订单记录的回看窗口长度。格式：整数，单位由 CANCEL_RATE_LIMIT_UNIT 指定；缺失或解析失败默认1，计算时<=0归为1。与 fixed/rolling 模式一起决定起始时间；通过后台支付设置保存，在后续新订单限流检查中读取。'),
    ('CANCEL_RATE_LIMIT_WINDOW_MODE', '取消限流窗口模式', '用途：选择取消次数按滚动时间还是日历边界统计。格式：fixed 或 rolling；仅 fixed 使用当前分钟/小时/本地日零点边界并向前扩展窗口，其余值及空值均按滚动窗口。day 使用服务进程本地时区日期；通过后台支付设置保存，后续限流检查使用。'),
    ('DAILY_RECHARGE_LIMIT', '用户每日支付额度上限', '用途：新订单创建时限制同用户当日累计支付订单金额数值。格式：非负金额数值，缺失/解析失败默认0，<=0不限制；以 UTC 当日开始为边界，仅累计 paid/recharging/completed 且 paid_at 在当日的订单。当前代码余额单累计 pay_amount（实付币种数值）、订阅单累计 amount（套餐数值），再加本单费用前 limitAmount，未统一换汇；不能视为严格统一 USD 限额。通过后台支付设置保存，后续下单校验，混合币种需按该实际口径设置。'),
    ('ENABLED_PAYMENT_TYPES', '启用的支付方式列表', '用途：提供收银台可见支付方式基础列表。格式：英文逗号分隔字符串，如 alipay,wxpay,stripe；逐项去空格、标准化和去重，空值默认空列表。支付宝/微信还受各自 visible_method 开关、来源及可用实例过滤，不能仅写此项就启用可收款通道。通过后台支付设置保存并重新读取收银台配置后生效。'),
    ('LOAD_BALANCE_STRATEGY', '支付实例选择策略', '用途：在可用支付实例中优先从通过金额限额筛选的候选选路。格式：round-robin（轮询）或 least-amount（优先当日订单金额较低实例）；缺失默认 round-robin。least-amount 按 created_at 所属当日累计 pay_amount，包含待支付、已支付、充值处理中和完成订单；全部候选均不满足限额时，当前实现回退全部候选，因此不是金额硬限制。通过后台支付设置保存，后续新订单选路读取，不是模型账号调度。'),
    ('MAX_PENDING_ORDERS', '用户未支付订单上限', '用途：限制同一用户同时存在的 pending 订单数，创建订单事务内检查。格式：正整数，缺失或解析失败默认3，执行时<=0也回退3，不表示无限制。通过后台支付设置保存，后续下单使用，不会自动取消已有订单。'),
    ('MAX_RECHARGE_AMOUNT', '单笔余额充值最高金额', '用途：限制用户输入的余额充值金额，校验发生在倍率、优惠和手续费计算前。格式：金额数值，缺失/解析失败默认0，<=0不设上限；使用支付输入的币种数值，不是换算后的 USD 到账余额。仅 balance 订单，订阅按套餐价格。通过后台支付设置保存，影响后续读取及新订单，不重算已经创建订单的金额快照。'),
    ('MIN_RECHARGE_AMOUNT', '单笔余额充值最低金额', '用途：设置余额充值输入金额下限，先校验输入再计算倍率、优惠与手续费。格式：正金额数值，缺失/解析失败默认1；后台保存非正值会写空，随后回退1。单位是支付输入币种数值，不是 USD 到账余额；订阅订单不使用该充值上下限。通过后台支付设置保存，影响后续读取及新订单，不重算已经创建订单的金额快照。'),
    ('ORDER_TIMEOUT_MINUTES', '支付订单待支付超时', '用途：新建支付订单时计算 expires_at，到期由订单生命周期处理。格式：正整数分钟，缺失/解析失败默认30，执行时<=0也按30。仅设置新订单截止时间，不追溯改写已有订单；通过后台支付设置保存后用于后续订单。'),
    ('PAYMENT_HELP_IMAGE_URL', '充值帮助图片地址', '用途：在充值收银台选择阶段展示可点击预览的帮助图片。格式：图片 URL 字符串，空值默认不展示；只影响帮助展示，不影响支付回调或收款地址。通过后台支付设置保存，用户重新加载收银台配置后可见。'),
    ('PAYMENT_HELP_TEXT', '充值帮助说明', '用途：在充值收银台选择阶段展示帮助说明。格式：Markdown 文本，空值不展示，与帮助图片可分别配置。通过后台支付设置保存，用户重新加载收银台配置后更新，不改变订单价格或状态。'),
    ('PRODUCT_NAME_PREFIX', '支付商品名前缀', '用途：给发往支付服务商的商品名称添加前缀，与原商品名及后缀以空格拼接并去首尾空白。格式：普通字符串，空值不附加；不修改真实产品定价或订单类型。通过后台支付设置保存，后续下单生成商品名时使用。'),
    ('PRODUCT_NAME_SUFFIX', '支付商品名后缀', '用途：给支付服务商展示的商品名称添加后缀，拼接规则为前缀+原商品名+后缀并去首尾空白。格式：普通字符串，空值不附加。通过后台支付设置保存，作用于后续订单的商品名，不改变金额和历史订单。'),
    ('RECHARGE_BONUS_MODE', '充值优惠模式', '用途：决定充值阶梯是 bonus（额外赠送 USD 余额）还是 discount（减少实付基数、到账基数不变）。格式：bonus/discount，读取空值或非法值按bonus；后台保存非法模式拒绝，discount各档百分比必须<100。仅余额充值，不用于订阅；通过后台支付设置保存，优惠在新订单中快照，旧订单不重算。'),
    ('RECHARGE_BONUS_NOTICE', '充值活动说明', '用途：在充值金额卡顶部展示优惠活动说明。格式：Markdown 文本，最多10000字符，后台保存时去首尾空白；空值不展示。仅提示文案，本身不产生优惠，需配合阶梯和模式；通过后台支付设置保存，重新读取充值页配置后展示。'),
    ('RECHARGE_BONUS_TIERS', '充值优惠阶梯', '用途：按用户输入支付金额命中不超过该金额的最大门槛，确定赠金或折扣比例。格式：JSON数组[{"min_amount":100,"bonus_percent":10}]，最多20档；门槛非负且不得重复，金额和百分比最多2位小数，比例0～1000，discount模式还须<100。门槛单位为支付输入币种数值，赠金为USD余额；空/缺失无优惠，读取非法项会忽略。通过后台支付设置保存并与模式交叉校验，只影响新订单。'),
    ('RECHARGE_FEE_RATE', '支付手续费率', '用途：在支付基数上加收手续费，收费比例按百分数处理，例如2表示2%；不会增加应到账余额或订阅权益。格式：0～100的有限小数，最多2位小数，缺失默认0。创建余额及订阅订单时均参与实付计算；手续费=支付基数×费率/100，向上取整到支付币种最小单位后加入应付金额。通过后台支付设置保存，影响后续新订单，不重算已经创建订单的金额快照。'),
    ('SUBSCRIPTION_USD_TO_CNY_RATE', '订阅美元转人民币汇率', '用途：订阅订单选用CNY通道时，将套餐price按1 USD=X CNY换算收款基数。格式：非负有限小数，0或未配置关闭换算、沿用price数值直付；大于0启用，仅影响CNY订阅，不替代余额充值倍率。通过后台支付设置保存，影响后续读取及新订单，不重算已经创建订单的金额快照。'),
    ('account_quota_notify_emails', '账号配额告警收件人', '用途：设置上游账号日/周/总配额阈值告警的管理员收件人。格式：JSON对象数组[{"email":"admin@example.invalid","disabled":false,"verified":true}]；缺失/空/非法返回无收件人，只有已验证且未禁用条目会发送并去重。兼容旧字符串数组但旧项会标为未验证。通过后台通知邮箱入口添加并完成验证，配合账号级阈值和全局开关在后续配额跨阈值时发送；不应手工伪造verified。'),
    ('account_quota_notify_enabled', '账号配额告警总开关', '用途：允许账号配额使用量跨过各账号设定阈值时给管理员发邮件。格式：true/false，缺失或读取错误默认关闭；仍需各账号启用相应日/周/总阈值、有效限额和已验证收件人、可用SMTP。通过后台通知设置保存，后续产生正费用并跨阈值时检查，不会单因打开开关立即补发全部告警。'),
    ('account_scheduling_thresholds', '各平台账号自动停调阈值', '控制已用配额达到百分比时的账号提前停调。存储为 JSON 对象，平台名映射 1～100 的整数百分比；支持 openai、anthropic、grok、kimi、zhipu、minimax、opencode_go、command_code，以后台允许的平台标识为准。默认 OpenAI/Anthropic/Grok 为 100，100 表示不启用本项提前停调；账号单独阈值优先，需有可用用量/重置窗口数据。通过后台账号调度阈值设置保存；配置有 60 秒缓存，保存会刷新本进程缓存。'),
    ('affiliate_admin_recharge_enabled', '管理员充值参与邀请返利', '用途：控制管理员给用户余额充值是否参与邀请返利。格式：true/false，缺失默认false；还需邀请返利总开关开启、存在有效邀请关系并符合有效期与上限。通过后台邀请返利设置保存，影响后续管理员充值，不追溯为历史充值补返利。'),
    ('affiliate_enabled', '邀请返利总开关', '用途：启用邀请返利功能及相关入口，关闭后新充值不再产生邀请返利。格式：true/false，仅true开启，缺失或读取错误默认false。通过后台邀请返利设置保存，后续返利入账判断读取；不会因此清空既有返利账本或改写历史交易。'),
    ('affiliate_rebate_duration_days', '邀请返利有效天数', '用途：限制被邀请人可产生返利的期限，计算基准为被邀请人affiliate记录CreatedAt，超过后新充值不再返利。格式：非负整数天，默认0表示永久有效；最大3650，超出收敛到3650，非法/负值回退0。通过后台邀请返利设置保存，每次新返利计算读取，既有用户未来充值也受新规则影响，但不回改已入账返利。'),
    ('affiliate_rebate_freeze_hours', '邀请返利冻结小时数', '用途：为新产生的邀请返利设置冻结期，交给返利仓储记录可解冻时间。格式：非负整数小时，默认0表示不冻结；最大720，超出收敛，非法/负值回退0。通过后台邀请返利设置保存，只影响后续生成的返利，不重新计算已有返利冻结截止时间。'),
    ('affiliate_rebate_per_invitee_cap', '单个被邀请人返利累计上限', '用途：限制同一被邀请人向其邀请人累计贡献的返利金额；达到上限停止新增，最后一笔截断为剩余额度。格式：非负有限USD余额金额，默认0表示无限额；非法/负数回退0。通过后台邀请返利设置保存，每次新增返利读取已有累计，因此影响现有邀请关系的未来充值，不追回历史已入账金额。'),
    ('affiliate_rebate_rate', '邀请返利全局比例', '用途：按有效充值基数计算邀请人的返利，返利=基数×比例/100并保留8位小数；邀请人专属比例优先覆盖全局值。格式：百分数0～100，默认20；缺失/解析失败/非有限值回退20，有限越界值收敛到0或100。通过后台邀请返利设置保存，影响无专属比例用户的后续返利，不重算历史账本。'),
    ('aliyun_captcha_access_key_id', '阿里云验证码 AccessKey ID', '用途：阿里云验证码2.0服务端校验请求的AccessKey标识，与单独保存的AccessKey Secret共同认证。格式：字符串，无内置有效凭证，缺失/空值不能完成启用配置；仅阿里云验证码开启时使用，后台保存时会校验必需字段及变更后的凭证。说明不保存或展示实际凭据。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('aliyun_captcha_enabled', '阿里云验证码开关', '用途：启用阿里云验证码2.0的人机校验。格式：true/false文本，只有true开启，缺失默认关闭。启用需要AccessKey ID/Secret、Scene ID和前端Prefix；与Turnstile、腾讯验证码互斥，多供应商同时开启会拒绝请求。仅作用于已接入验证码的登录/注册等流程，校验异常不自动放行。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('aliyun_captcha_prefix', '阿里云验证码前端身份标', '用途：阿里云验证码2.0前端SDK初始化使用的身份标Prefix，随公共设置下发，不是AccessKey Secret。格式：字符串，无有效默认值；启用阿里云验证码时必填并应与控制台场景匹配，仅阿里云前端验证组件使用。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('aliyun_captcha_region', '阿里云验证码地域', '用途：选择验证码SDK和服务端校验接入地域。格式：枚举cn（中国内地）/sgp（新加坡）；空值及其他值规范化为cn。cn使用上海接入点，sgp使用新加坡接入点；仅阿里云验证码启用时使用，两端地域必须一致。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('aliyun_captcha_scene_id', '阿里云验证码场景 ID', '用途：标识阿里云验证码2.0的业务场景，供前端初始化和服务端VerifyIntelligentCaptcha校验。格式：字符串，无内置有效值；阿里云验证码启用时必填，并与该应用Prefix和凭证匹配。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('allow_ungrouped_key_scheduling', '允许未分组 Key 调度', '控制没有绑定分组的 API Key 是否允许进入账号调度。存储 true/false 文本，仅 true 开启；未配置或读取失败默认 false，未分组 Key 按分组隔离规则拒绝。该项不替代其他鉴权、余额和账号可用性检查。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('allow_user_view_error_requests', '允许用户查看错误请求', '用途：允许普通用户访问自己范围的错误请求记录与对应入口，不授予管理员全量日志权限。格式：true/false，缺失或读取失败默认false。通过后台系统设置保存，后续错误请求接口直接读取，用户界面需刷新公开配置；不改变原有错误日志采集。'),
    ('antigravity_user_agent_version', 'Antigravity 出站客户端版本', '覆盖 Antigravity 上游 User-Agent 中的客户端版本。存储三段数字版本字符串，如 2.23.0；留空或无效时使用 ANTIGRAVITY_USER_AGENT_VERSION 环境变量的合法值，仍无值则采用代码内置版本（当前 2.23.0）。只影响该客户端身份声明，不安装或升级客户端。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('api_base_url', '客户端API基础地址', '用途：提供API Keys页客户端使用示例、复制地址和客户端导入的API基础URL。格式：URL字符串，默认空；空值时部分客户端示例使用当前页面origin。不修改服务监听地址或后端上游代理。通过后台站点设置保存，刷新公开配置后展示和生成导入内容。'),
    ('api_key_acl_trust_forwarded_ip', '转发请求头 IP 兼容信任开关', '用途：控制API Key IP ACL等安全调用是否使用兼容的原始转发头取IP模式；关闭则按Gin受信代理链取IP。格式：true/false文本。新初始化写true；已有Key覆盖部署配置；读取异常关闭。开启时自定义IP头优先，再沿用历史头解析，须确保入口代理清洗这些头。此开关还参与会话IP提取，不仅是展示日志。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('audit_log_retention_days', '审计日志保留天数', '用途：定期删除早于当前UTC时间减保留天数的审计日志。格式：整数天，缺失/空/非法默认180，<=0永久保留且仅手动清空。通过后台系统设置保存，在后续保留任务读取；任务启动即检查，随后每24小时检查一次，并非保存时立即删除。'),
    ('auth_source_default_dingtalk_balance', '钉钉来源发放余额', '用途：钉钉来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_dingtalk_concurrency', '钉钉来源发放并发数', '用途：钉钉来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_dingtalk_grant_on_first_bind', '钉钉首次绑定发放开关', '用途：用户首次绑定钉钉身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_dingtalk_grant_on_signup', '钉钉注册发放开关', '用途：以钉钉作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_dingtalk_platform_quotas', '钉钉注册平台额度覆盖', '用途：钉钉来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_dingtalk_subscriptions', '钉钉来源发放订阅', '用途：钉钉来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_email_balance', '邮箱来源发放余额', '用途：邮箱来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_email_concurrency', '邮箱来源发放并发数', '用途：邮箱来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_email_grant_on_first_bind', '邮箱首次绑定发放开关', '用途：用户首次绑定邮箱身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_email_grant_on_signup', '邮箱注册发放开关', '用途：以邮箱作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_email_platform_quotas', '邮箱注册平台额度覆盖', '用途：邮箱来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_email_subscriptions', '邮箱来源发放订阅', '用途：邮箱来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_github_balance', 'GitHub来源发放余额', '用途：GitHub来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_github_concurrency', 'GitHub来源发放并发数', '用途：GitHub来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_github_grant_on_first_bind', 'GitHub首次绑定发放开关', '用途：用户首次绑定GitHub身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_github_grant_on_signup', 'GitHub注册发放开关', '用途：以GitHub作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_github_platform_quotas', 'GitHub注册平台额度覆盖', '用途：GitHub来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_github_subscriptions', 'GitHub来源发放订阅', '用途：GitHub来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_google_balance', 'Google来源发放余额', '用途：Google来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_google_concurrency', 'Google来源发放并发数', '用途：Google来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_google_grant_on_first_bind', 'Google首次绑定发放开关', '用途：用户首次绑定Google身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_google_grant_on_signup', 'Google注册发放开关', '用途：以Google作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_google_platform_quotas', 'Google注册平台额度覆盖', '用途：Google来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_google_subscriptions', 'Google来源发放订阅', '用途：Google来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_linuxdo_balance', 'Linux DO来源发放余额', '用途：Linux DO来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_linuxdo_concurrency', 'Linux DO来源发放并发数', '用途：Linux DO来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_linuxdo_grant_on_first_bind', 'Linux DO首次绑定发放开关', '用途：用户首次绑定Linux DO身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_linuxdo_grant_on_signup', 'Linux DO注册发放开关', '用途：以Linux DO作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_linuxdo_platform_quotas', 'Linux DO注册平台额度覆盖', '用途：Linux DO来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_linuxdo_subscriptions', 'Linux DO来源发放订阅', '用途：Linux DO来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_oidc_balance', 'OIDC来源发放余额', '用途：OIDC来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_oidc_concurrency', 'OIDC来源发放并发数', '用途：OIDC来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_oidc_grant_on_first_bind', 'OIDC首次绑定发放开关', '用途：用户首次绑定OIDC身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_oidc_grant_on_signup', 'OIDC注册发放开关', '用途：以OIDC作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_oidc_platform_quotas', 'OIDC注册平台额度覆盖', '用途：OIDC来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_oidc_subscriptions', 'OIDC来源发放订阅', '用途：OIDC来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_wechat_balance', '微信来源发放余额', '用途：微信来源的注册或首次绑定奖励金额。格式：浮点数文本，使用站内余额金额单位，保存为最多8位小数；解析缺失/失败回退0。仅对应 grant_on_signup 或 grant_on_first_bind 开启时采用；注册时非负值覆盖全局默认余额，首次绑定时按该金额累加余额，同一用户与来源只发放一次，不追溯修改已有用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_wechat_concurrency', '微信来源发放并发数', '用途：微信来源注册或首次绑定时授予的并发数量。格式：整数字符串；解析缺失/失败回退5，合并时仅正数覆盖全局默认并发。对应发放开关开启后，注册时作为初始并发，首次绑定时累加并发（不是覆盖现有并发），同一用户与来源只发放一次。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_wechat_grant_on_first_bind', '微信首次绑定发放开关', '用途：用户首次绑定微信身份时发放该来源的余额、并发和订阅。格式：字符串 true/false，仅精确true启用；默认false。发放按用户、来源、first_bind记录幂等，解绑再绑不会反复领取；余额和并发累加，订阅分配或延长。本开关不控制平台额度覆盖。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_wechat_grant_on_signup', '微信注册发放开关', '用途：以微信作为注册来源的新用户是否采用该来源默认奖励及平台额度覆盖。格式：字符串 true/false，仅精确true启用；默认false。关闭时继续采用全局默认余额、并发、订阅与平台额度，不等于禁止注册或不给全局默认奖励；只影响之后的注册发放。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_wechat_platform_quotas', '微信注册平台额度覆盖', '用途：微信来源注册时按平台覆盖全局日/周/月额度。格式：JSON对象，平台名映射到{daily,weekly,monthly}，数值单位USD且须为有限非负数；字段缺失/null继承全局，0表示明确的零额度，该平台请求会被对应窗口的配额检查拒绝，不表示不限额，正数为上限；空/缺失/解析失败表示无覆盖。只在该来源grant_on_signup=true时按字段合并到已有全局平台配置，不用于首次绑定，也不修改已注册用户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('auth_source_default_wechat_subscriptions', '微信来源发放订阅', '用途：微信来源注册或首次绑定时分配/延长分组订阅。格式：JSON数组，例如[{"group_id":12,"validity_days":30}]，分组ID及有效天数必须为正；读取会忽略无效项并限制最大天数，后台保存核验订阅分组。默认[]；来源数组为空时保留全局默认订阅，非空时替换全局列表。仅对应发放开关开启时执行，首次绑定发放具有幂等性。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('available_channels_enabled', '可用渠道页面开关', '控制用户侧“可用渠道”汇总视图和侧边栏入口。存储 true/false 文本，仅字面 true 开启；未配置或读取失败默认关闭，关闭时用户接口返回空列表。不会据此停用账号转发。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('backend_mode_enabled', '纯后台模式', '用途：关闭普通用户自助及注册相关入口，后台管理员保留必要登录和管理能力；不等于关闭模型API网关。格式：true/false，仅true开启，缺失/读取失败默认false。通过后台系统设置保存会刷新进程内缓存；运行时缓存TTL为60秒，不能笼统认为直接SQL立即全实例生效。'),
    ('balance_low_notify_enabled', '低余额邮件提醒总开关', '用途：余额扣费从阈值以上降到阈值以下时允许发送提醒。格式：true/false，缺失/读取失败默认关闭；还需用户自身开启提醒、有正有效阈值和可用SMTP。通过后台通知设置保存，在后续扣费跨阈值时判断；不会开启后立即扫描或补发所有低余额用户。'),
    ('balance_low_notify_recharge_url', '低余额提醒充值链接', '用途：低余额通知邮件中的充值入口地址。格式：URL字符串，默认空，空值交由邮件模板按变量处理；本项不创建实际充值通道。通过后台通知设置保存，在之后发送的低余额邮件中使用；需配合通知总开关和SMTP。'),
    ('balance_low_notify_threshold', '默认低余额提醒阈值', '用途：没有个人阈值时使用的全局余额提醒阈值，固定金额模式单位USD；个人阈值优先，若用户选择百分比模式则按其累计充值额换算有效阈值。格式：非负数值，缺失默认0，<=0不发送。通过后台通知设置保存，对之后跨阈值扣费生效，不直接改用户余额或已保存个人配置。'),
    ('channel_monitor_default_interval_seconds', '渠道监控默认探测间隔', '设置后台新建渠道监控时使用的默认探测间隔，单位秒，存储整数文本；正常管理范围 15～3600，未配置或解析失败回退 60。已有监控自己的间隔不因本项直接重写；0 在底层归一化表示未提供，不建议用其代替开关。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('channel_monitor_enabled', '渠道监控总开关', '控制渠道监控功能。存储 true/false 文本；默认开启，显式 false（兼容 0/off/disabled）关闭。关闭后 V1 主动探测及 V2 被动聚合停止允许调度，用户侧监控入口数据受此开关限制；不等同于停用业务账号。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('channel_monitor_hide_throughput', '向普通用户隐藏监控吞吐量', '控制普通用户的渠道监控结果是否隐藏 RPM、TPM 等绝对吞吐指标，避免据此推测总业务量。存储 true/false；现行读取逻辑缺失时默认 true，显式 false 才显示。管理员接口保留完整指标。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('channel_monitor_hide_user_ranking', '向普通用户隐藏监控用户排行', '控制渠道监控 V2 的用户排行页签及用户排行数据对普通用户的显示。存储 true/false，默认 false；开启后普通用户隐藏排行，管理员仍保留完整访问，不影响业务计量。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('channel_monitor_mode', '渠道监控实现模式', '选择渠道监控实现。存储 v1 或 v2 字符串；缺失、空白或无效值默认 v1。v1 使用主动探测，v2 使用业务请求的被动聚合，两者按模式互斥且受 channel_monitor_enabled 控制。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('channel_monitor_show_quota', '向普通用户展示渠道配额', '控制 check_mode 为 quota/quota_probe 的渠道监控是否向普通用户展示配额或余额快照。存储 true/false，仅字面 true 开启；默认关闭，管理员始终保留完整快照。需监控本身支持并获取了配额数据。通过后台系统设置对应项保存并刷新页面；保存流程会更新运行时通知及公开页面注入缓存。'),
    ('claude_code_client_version', 'Claude Code 出站版本覆盖', '管理员指定网关向 Anthropic 声明的 Claude Code CLI 版本，用于 User-Agent 与 billing attribution 的一致身份。存储三段数字版本，可带前导 v；不接受预发布/构建后缀且不得低于代码支持基线。留空依次使用自动同步值、SUB2API_CLAUDE_CLI_VERSION/内置基线；不是入站客户端最低版本门槛。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('claude_code_client_version_synced', 'Claude Code 自动同步版本状态', '系统维护的官方 Claude Code 最新稳定版本结果，存储经校验的三段数字版本字符串；缺失/空值表示暂无有效同步结果。仅在管理员版本覆盖为空时参与出站版本选择，再为空则回退环境变量/内置基线。由版本同步任务写入并使缓存失效，后台只读展示；人工固定版本应使用 claude_code_client_version，不应直接编辑本状态项。'),
    ('claude_code_version_auto_sync_enabled', 'Claude Code 版本自动同步', '控制后台任务是否从官方发布信息同步 Claude Code 稳定版本。存储 true/false；缺失或空值默认 true，关闭后不再拉取新结果，但已有 synced 值仍可作为出站回退。任务默认每小时检查，启动时会判断已有结果是否仍在同步周期内；管理员版本覆盖始终优先。通过后台系统设置保存，由后续同步轮次读取，不会安装客户端。'),
    ('claude_oauth_system_prompt', 'Claude OAuth 扩展系统提示词', '用于 Claude OAuth mimic 转发路径的通用扩展 system prompt，存储纯文本；留空使用内置 Claude Code 扩展提示词。需开启对应系统提示词注入；配置 blocks 时可用 {claude_code_expansion_prompt} 引用。Fable 模型采用专用默认块，不使用通用扩展块。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('claude_oauth_system_prompt_blocks', 'Claude OAuth 系统提示词块', '定制 Claude OAuth mimic 注入的 system blocks。存储 JSON 数组或 {blocks:[...]}；条目包括 enabled、type（仅 text）、text、cache_control（布尔/null/对象），支持 {billing_header}、{cc_version}、{fp}、{claude_code_system_prompt}、{claude_code_expansion_prompt} 占位符。空配置/空数组用内置块；Fable 模型固定使用专用块。通过后台系统提示词块编辑器保存校验；受注入开关控制并使用 60 秒网关配置缓存。'),
    ('codex_cli_only_allow_app_server_clients', 'Codex 允许未列名 App Server 客户端', '在账号启用 codex_cli_only 时，允许未列入内置名单的 App Server 客户端继续接受校验。存储 true/false，仅显式 true 开启，默认 false；开启仍受引擎指纹、黑名单约束；版本上下限只检查官方身份候选，App Server 候选跳过版本检查，并非无条件放行。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('codex_cli_only_blacklist', 'Codex 客户端黑名单', '对启用 codex_cli_only 的账号追加客户端拒绝规则。存储 JSON 数组，条目含 originator 与 ua_contains 字符串数组；任一已声明 originator 精确匹配或任一 UA 片段命中即拒绝（OR），支持仅 originator 条目。缺失/空值/非法 JSON 运行时视为空名单；通过后台 Codex 客户端限制配置保存校验，策略缓存 60 秒。'),
    ('codex_cli_only_engine_fingerprint_signals', 'Codex 引擎指纹校验信号', '配置 codex_cli_only 的引擎指纹门。存储 JSON 数组，每项为 {type,match:[字符串],required:布尔}；type 支持 header_exact/header_prefix/body_path。required 项之间 AND、同项 match 之间 OR；全无 required 则此门通过。缺失/空值/非法时采用内置种子，默认仅强制 x-codex- 头前缀。通过后台指纹信号列表保存校验，策略缓存 60 秒。'),
    ('codex_cli_only_whitelist', 'Codex 客户端白名单', '对启用 codex_cli_only 的账号追加允许的非官方客户端签名。存储 JSON 数组，条目含 originator、非空 ua_contains 数组及可选 skip_engine_fingerprint；originator 必须匹配且全部 UA 片段命中（AND），后者默认 false，仅显式开启才跳过引擎指纹门。缺失/空值/非法 JSON 为无额外白名单。通过后台 Codex 客户端限制配置保存校验，策略缓存 60 秒。'),
    ('compact_home_enabled', '启用简洁首页', '用途：切换到内置简洁首页展示，保留自定义首页内容优先级。格式：true/false，仅true启用，缺失默认false。通过后台站点设置保存，访客重新读取公开配置后切换；只影响首页界面，不更改API或账户计费。'),
    ('custom_endpoints', '自定义API端点列表', '用途：在用户API Keys页展示额外可复制的API入口，不创建监听或转发路由。格式：JSON数组[{"name":"名称","endpoint":"https://example.invalid","description":"说明"}]，最多10项；名称必填<=50字节、URL为绝对http(s)<=2048字节、描述<=200字节。默认[]。通过后台站点设置保存校验，用户刷新公开配置后展示。'),
    ('custom_menu_items', '自定义导航菜单', '用途：增加侧边导航外部页面或Markdown页面入口。格式：JSON数组，每项含id、label、icon_svg、url、visibility、sort_order，可带page_slug/hide_open_button；visibility为user/admin，URL为绝对http(s)或md:slug。最多20项，ID唯一<=32字节，名称<=50字节，URL<=2048字节，图标<=10KiB；默认[]。通过后台站点设置保存并生成/校验ID，公开响应仅给用户可见项；刷新配置后显示，不是服务端权限授权配置。'),
    ('cyber_policy_user_allowlist', '风控仅记录用户白名单', '用途：对白名单内的平台用户保留风控审计证据，但采用仅记录处理；历史Key名含cyber，当前也覆盖普通内容审核。格式：正整数用户ID，逗号或空白分隔，最多16384字节；空串表示无人豁免，任一非法项会拒绝整份名单。命中记录不参与后续自动封禁计数；运行时约60秒缓存，读取异常可沿用上次有效名单。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('cyber_session_block_enabled', 'Cyber 命中后会话屏蔽开关', '用途：控制Cyber策略命中后的会话级自动屏蔽。格式：true/false文本，去空白后仅true启用；缺失或读取失败默认false。需结合风控处理路径、用户白名单及会话标识生效，屏蔽时长由cyber_session_block_ttl_seconds决定；该组运行时配置约60秒缓存，关闭后该会话拦截检查直接放行。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('cyber_session_block_ttl_seconds', 'Cyber 会话屏蔽时长', '用途：控制Cyber自动会话屏蔽记录的有效时长。格式：正整数秒；默认3600秒，缺失、解析失败或非正数读取时回退1小时，后台保存要求大于0。仅自动会话屏蔽开关启用且发生命中时使用，修改主要影响后续创建的屏蔽期限；运行时与开关/白名单共同缓存约60秒。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('default_balance', '新用户默认余额', '用途：新用户创建时使用的全局初始USD余额；注册来源专用赠送设置开启时可覆盖，管理员创建用户明确填写余额也优先。格式：非负小数，读取缺失/非法/负值回退部署配置default.user_balance（程序默认0）。通过后台默认用户设置保存，仅影响后续创建/授权赠送，不给已有用户统一加款或覆盖余额。'),
    ('default_concurrency', '新注册用户默认并发', '用途：注册流程的全局初始并发数，来源专用默认赠送开启时可以覆盖；管理员创建用户使用请求中的并发字段。格式：正整数，缺失/无法解析/非正回退部署配置default.user_concurrency（程序默认5）。通过后台默认用户设置保存，用于后续新建用户，不批量修改已有用户并发。'),
    ('default_platform_quotas', '新用户各平台默认额度', '用途：新用户初始化时将平台日/周/月USD消费上限快照写入用户配额，不是所有存量用户动态共享上限。格式：JSON对象如{"openai":{"daily":10,"weekly":50,"monthly":100}}，平台须在已登记具体平台白名单；非null值为非负有限USD数，null/缺省继承上层，系统层未设置最终不限，0是明确零额度（会阻止消费），不是不限。缺失/非法JSON读取按不限容错；来源默认可覆盖。通过后台默认用户设置保存，只作用后续初始化，已有用户需单独配额管理。'),
    ('default_subscriptions', '新用户默认订阅', '用途：新建用户自动分配或延长指定订阅分组；注册来源专用赠送设置可覆盖全局列表，管理员创建也会分配。格式：JSON数组[{"group_id":1,"validity_days":30}]，group_id及天数必须>0，天数上限36500，后台校验分组；空/非法JSON默认无订阅。通过后台默认用户设置保存，只影响后续新建/赠送，不替已有用户追加或移除订阅。'),
    ('default_user_rpm_limit', '新注册用户默认RPM限制', '用途：注册创建用户时初始化每分钟请求数限制。格式：非负整数，单位请求/分钟，0表示不限制，缺失/非法/负值返回0。通过后台默认用户设置保存，只影响后续注册初始化；已有用户及管理员显式创建的RPM需在用户管理中单独设置，不随全局值变化。'),
    ('dingtalk_connect_bypass_registration', '钉钉企业内部注册豁免', '用途：允许企业内部钉钉身份按专门流程创建账号，即使普通开放注册关闭。格式：true/false文本（去空白、忽略大小写判true）；缺失回退部署配置，默认false。仅corp_restriction_policy=internal_only时有效，其他策略强制false；关闭且注册关闭时只能绑定已有账户。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_client_id', '钉钉应用 Client ID', '用途：钉钉OAuth授权和换取用户身份使用的应用标识。格式：字符串；DB非空值覆盖部署配置，空/缺失回退部署配置，代码默认空。钉钉登录启用时必须有效且与Client Secret及应用类型匹配。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_corp_restriction_policy', '钉钉企业限制策略', '用途：确定钉钉登录是否采用企业内部模式。格式：none（不加企业限制）/internal_only（企业内部应用策略）；部署默认none，DB非空覆盖配置。旧whitelist值兼容转换为none并提示重新保存；internal_only要求内部应用类型且启用内部人员同步/注册豁免语义，企业隔离由钉钉内部应用本身保证。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_enabled', '钉钉登录开关', '用途：开放钉钉OAuth登录与身份绑定。格式：true/false文本，仅true启用；Key存在时覆盖部署配置，缺失沿用部署配置，配置默认false。启用仍需有效Client ID/Secret、授权端点和回调配置，并通过应用类型及企业策略校验。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_internal_corp_id', '钉钉企业 ID 兼容字段', '用途：保留企业ID配置供兼容/展示，当前internal_only安全模型不再用它做二次corpID准入比对。格式：可空字符串；DB非空值覆盖部署配置，默认空。不能把填写此字段视作启用企业白名单或企业隔离；实际边界是钉钉内部应用类型。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_redirect_url', '钉钉后端授权回调地址', '用途：接收钉钉授权码的服务端OAuth回调地址，不是登录完成后前端跳转地址。格式：绝对http(s) URL；DB非空值覆盖部署配置，空/缺失回退部署配置，代码默认空。启用钉钉登录时必填并与钉钉控制台登记回调一致。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_corp_email', '钉钉企业邮箱同步开关', '用途：钉钉登录时把企业员工邮箱写入指定用户自定义属性，不是直接替换平台登录邮箱。格式：true/false文本，缺失回退部署配置，默认false；仅internal_only且取得员工信息时生效。使用sync_corp_email_attr_key指定属性；同步失败只记日志、不阻断登录。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_corp_email_attr_key', '钉钉邮箱同步目标属性 Key', '用途：指定企业邮箱写入哪个用户自定义属性。格式：属性Key字符串；DB空/缺失回退部署配置，再回退dingtalk_email。仅internal_only且企业邮箱同步开关开启时使用；后台保存会补建email类型属性定义，已有定义类型不强制更改。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_corp_email_attr_name', '钉钉邮箱属性显示名称', '用途：维护企业邮箱目标自定义属性在管理界面显示的名称。格式：可编辑文本；DB空/缺失回退部署配置，再回退“钉钉企业邮箱”。仅internal_only且邮箱同步开启时，后台保存会补建属性或更新已有属性名称，不改已有属性类型/选项/必填性；单改SQL不会执行该属性定义同步副作用。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_dept', '钉钉部门同步开关', '用途：把员工主部门解析为完整部门路径并写入指定自定义属性。格式：true/false文本，默认false，缺失回退部署配置；仅internal_only时有效。优先选择首个非根部门，直属根部门可写空串覆盖旧值；同步异常只记录日志，不中断登录。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_dept_attr_key', '钉钉部门同步目标属性 Key', '用途：指定完整部门路径写入哪个用户自定义属性。格式：属性Key字符串；DB空/缺失回退部署配置，再回退dingtalk_department。仅internal_only且部门同步开关开启时使用；后台保存会补建text类型属性定义，改Key不会自动迁移旧属性中的历史值。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_dept_attr_name', '钉钉部门属性显示名称', '用途：维护部门路径目标自定义属性的展示名称。格式：可编辑文本；DB空/缺失回退部署配置，再回退“钉钉部门”。仅internal_only且部门同步开启时，后台保存补建/更名属性定义，不改已有类型/选项/必填性；单改SQL不会执行属性定义同步。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_display_name', '钉钉姓名同步开关', '用途：把企业姓名同步到指定用户自定义属性；首次注册时还可用钉钉昵称（无则姓名）初始化users.username，后续登录不覆盖用户自行修改的用户名。格式：true/false文本，默认false，缺失回退部署配置；仅internal_only及员工信息可用时生效，失败不阻断登录。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_display_name_attr_key', '钉钉姓名同步目标属性 Key', '用途：指定钉钉企业姓名写入哪个用户自定义属性。格式：属性Key字符串；DB空/缺失回退部署配置，再回退dingtalk_name。仅internal_only且姓名同步开关开启时使用；后台保存会补建text类型属性定义，不是users.username的字段名。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('dingtalk_connect_sync_display_name_attr_name', '钉钉姓名属性显示名称', '用途：维护姓名目标自定义属性的展示名称，不是用户本人姓名。格式：可编辑文本；DB空/缺失回退部署配置，再回退“钉钉姓名”。仅internal_only且姓名同步开启时，后台保存补建/更名属性定义，已有属性类型/选项/必填性保持；单改SQL不会同步属性定义。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('email_verify_enabled', '注册邮件验证开关', '用途：控制注册相关流程是否要求邮箱验证码，同时是开启密码重置的前置条件。格式：true/false文本，仅true启用；初始化false，Key缺失/读取错误也按关闭处理。启用后需要可用邮件发送配置；不等于第三方OAuth提供方的email_verified检查。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('enable_anthropic_cache_ttl_1h_injection', 'Anthropic 一小时缓存 TTL 注入', '控制向 Anthropic OAuth/SetupToken 请求体注入 cache_control 的 1h TTL。存储 true/false，仅 true 开启，默认 false；只影响对应凭据路径的请求缓存标记，不是本地数据库缓存时间。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('enable_cch_signing', '旧 CCH 签名兼容开关', '已废弃、无运行效果的兼容配置。存储 true/false 文本，缺失时读取为 false；新版 Claude Code 已取消 cch 字段，当前网关不再注入或签名 cch，改变此值不会启用签名。保留用于读取旧设置；如管理入口仍展示，应按兼容项处理，无需为其重启服务。'),
    ('enable_claude_oauth_system_prompt_injection', 'Claude OAuth 系统提示词注入', '控制 Claude OAuth mimic 路径是否注入 Claude Code 系统提示词块。存储 true/false；缺失或空值默认 true，显式 false 关闭。具体内容由 claude_oauth_system_prompt 与 claude_oauth_system_prompt_blocks 决定，原始客户端 system 的迁移由对应转发逻辑处理。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('enable_client_dateline_normalization', 'Claude 客户端日期格式归一化', '控制 Anthropic OAuth/SetupToken 的 /v1/messages 请求中客户端日期语句格式归一化，将特定非 ASCII 撇号与斜杠日期分隔符还原为 ASCII 撇号和横线。存储 true/false；缺失或空值默认 true。API Key 账号不受本项影响；不改变实际系统日期。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('enable_fingerprint_unification', 'Claude OAuth 请求指纹统一', '控制是否统一 OAuth 账号转发使用的 X-Stainless-* 客户端指纹头，减少同一账号身份不一致。存储 true/false；缺失或空值默认 true，false 关闭。该项属于网关转发行为，不是 Codex 入站引擎指纹门。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('enable_identity_patch', 'Claude 转 Gemini 身份补丁', '控制 Claude→Gemini 转换时的 systemInstruction 身份补丁。存储 true/false；运行时 Key 缺失/读取失败默认开启，存在时仅字面 true 开启；后台解析空值视作默认开启，建议仅保存明确布尔值。部分 Antigravity Claude 路径因上游要求会强制开启，不受此软开关关闭影响。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('enable_metadata_passthrough', 'Claude 客户端 metadata 透传', '控制是否透传客户端原始 metadata.user_id。存储 true/false，仅 true 开启，默认 false；关闭时使用现有网关元数据处理方式，不承诺把请求中所有 metadata 字段无条件透传。作用于对应 Claude 网关转发路径。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('enable_model_fallback', '模型不存在时启用兜底', '控制模型不存在错误的替代模型重试。存储 true/false，仅 true 开启；默认关闭。当前已接入的实际消费点为 Antigravity 的 Gemini 原生转发，只有判定模型不存在且替代模型不同才重试一次，并非所有错误或所有协议都会切换模型。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('fallback_model_anthropic', 'Anthropic 兜底模型', '保存 Anthropic 平台的兜底模型标识，格式为模型 ID 文本；缺失或空值回退 claude-3-5-sonnet-20241022。当前源码保留该平台配置及读取分支，但尚未发现对应直连协议的自动兜底调用点，保存该项不保证该平台请求会自动切换。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('fallback_model_antigravity', 'Antigravity 兜底模型', '保存 Antigravity 平台的兜底模型标识，格式为模型 ID 文本；缺失或空值回退 gemini-2.5-pro。启用 enable_model_fallback 且 Antigravity Gemini 转发遇到模型不存在错误时使用，最多替代重试一次。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('fallback_model_gemini', 'Gemini 兜底模型', '保存 Gemini 平台的兜底模型标识，格式为模型 ID 文本；缺失或空值回退 gemini-2.5-pro。当前源码保留该平台配置及读取分支，但尚未发现对应直连协议的自动兜底调用点，保存该项不保证该平台请求会自动切换。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('fallback_model_openai', 'OpenAI 兜底模型', '保存 OpenAI 平台的兜底模型标识，格式为模型 ID 文本；缺失或空值回退 gpt-4o。当前源码保留该平台配置及读取分支，但尚未发现对应直连协议的自动兜底调用点，保存该项不保证该平台请求会自动切换。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('force_email_on_third_party_signup', '第三方注册强制补充邮箱', '用途：第三方登录创建本地新账号时强制进入邮箱补充/确认流程。格式：true/false文本，仅true启用，初始化及缺失默认false。影响Linux DO、OIDC、微信、钉钉等已接入OAuth待完成注册流程；与已绑定账号登录、各来源奖励开关独立。读取失败的具体登录处理仍由调用流程决定，不能据此推断已有账号会被解绑。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('forwarded_client_ip_headers', '自定义客户端 IP 请求头顺序', '用途：在兼容信任转发头模式中，按顺序优先从指定请求头提取客户端IP。格式：JSON字符串数组，如["X-Real-IP"]；最多16个去重后合法HTTP头名，默认来自部署配置、通常为空数组。空数组仍使用既有转发头逻辑；格式错误使兼容模式关闭。仅api_key_acl_trust_forwarded_ip开启时参与解析。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('forwarded_client_ip_mode_v2_migrated', '转发 IP 模式迁移完成标记', '用途：记录客户端IP兼容模式V2初始化迁移已经处理。格式：字符串true；由LoadForwardedClientIPSettings自动写入。未为true时会检查旧false默认值，只有未显式配置受信代理且无头配置错误时，才恢复兼容true。属于系统迁移标记，不是业务开关；不应手工删除或切false来控制IP策略，业务调整使用对应IP设置并经后台保存刷新运行时配置。'),
    ('frontend_url', '前端公开基础地址', '用途：生成密码重置等邮件中的外部前端链接，并供相关回调流程构造站点地址。格式：绝对http(s) URL字符串，允许空；数据库非空优先，空或缺失回退部署server.frontend_url（程序默认空）。通过后台系统设置保存并校验，后续生成链接时读取，不更改服务端绑定端口。'),
    ('github_oauth_client_id', 'GitHub OAuth 客户端标识', '用途：标识GitHub登录所使用的OAuth应用。格式：字符串；初始化空，非空数据库值优先于部署配置，空/缺失回退部署配置。启用时需与对应Client Secret和回调URL匹配；不是用户账号ID。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('github_oauth_enabled', 'GitHub OAuth 登录开关', '用途：开放GitHub的OAuth登录和绑定。格式：true/false文本，仅true启用；初始化false，Key缺失沿用部署配置。公开入口还要求Client ID及Client Secret非空，开启仍需合法回调及提供方端点。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('github_oauth_frontend_redirect_url', 'GitHub OAuth 前端完成地址', '用途：GitHubOAuth处理完毕后的前端回调/错误展示地址。格式：站内根路径或经校验的绝对http(s) URL；初始化及最终回退为/auth/oauth/callback，DB非空优先于部署配置。仅该OAuth流程使用，不代替redirect_url登记给提供方。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('github_oauth_redirect_url', 'GitHub OAuth 后端回调地址', '用途：接收GitHub授权码并执行换令牌的服务端回调。格式：绝对http(s) URL；初始化空，DB非空值覆盖部署配置，空/缺失回退部署配置。启用时必填，与提供方登记地址一致；不是前端最终跳转URL。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('google_oauth_client_id', 'Google OAuth 客户端标识', '用途：标识Google登录所使用的OAuth应用。格式：字符串；初始化空，非空数据库值优先于部署配置，空/缺失回退部署配置。启用时需与对应Client Secret和回调URL匹配；不是用户账号ID。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('google_oauth_enabled', 'Google OAuth 登录开关', '用途：开放Google的OAuth登录和绑定。格式：true/false文本，仅true启用；初始化false，Key缺失沿用部署配置。公开入口还要求Client ID及Client Secret非空，开启仍需合法回调及提供方端点。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('google_oauth_frontend_redirect_url', 'Google OAuth 前端完成地址', '用途：GoogleOAuth处理完毕后的前端回调/错误展示地址。格式：站内根路径或经校验的绝对http(s) URL；初始化及最终回退为/auth/oauth/callback，DB非空优先于部署配置。仅该OAuth流程使用，不代替redirect_url登记给提供方。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('google_oauth_redirect_url', 'Google OAuth 后端回调地址', '用途：接收Google授权码并执行换令牌的服务端回调。格式：绝对http(s) URL；初始化空，DB非空值覆盖部署配置，空/缺失回退部署配置。启用时必填，与提供方登记地址一致；不是前端最终跳转URL。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('grok_cross_client_model_map_enabled', 'Grok 跨客户端模型名映射', '控制默认 Grok 账号模型映射是否兼容 gpt-*、codex-*、o*、claude-* 等其他客户端模型名。存储 true/false；现行初始化与解析缺失/空值默认 true，显式 false 关闭。作用于默认映射策略，账号自定义映射另行生效。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('grok_default_base_url_mode', 'Grok 默认上游区域模式', '选择未显式设置 credentials.base_url 的 Grok 账号使用的默认文本上游。存储枚举 api/us-east-1/us-west-2/eu-west-1/cli；未配置、空值或无效值回退 cli。分别对应官方 API、指定区域 API 或 CLI 上游；账号显式 base_url 优先。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('grok_default_text_model', 'Grok 默认文本模型', '设置空请求模型和内置 Grok 别名采用的默认文本模型，存储模型 ID 文本；缺失或空白使用当前代码默认 grok-4.6。模型是否可用仍取决于上游/账号能力；该值不代表自动同步官方最新模型。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('hide_ccs_import_button', '隐藏CCS导入按钮', '用途：隐藏用户API Keys页面的“导入CCS”按钮。格式：true/false，缺失默认false（显示）。只控制界面入口，不撤销密钥或禁用网关调用；通过后台站点设置保存，刷新公开配置后展示更新。'),
    ('identity_patch_prompt', 'Claude 转 Gemini 身份补丁文本', '自定义 Claude→Gemini 身份补丁提示词，存储纯文本；缺失/空值交由转换器使用内置默认模板。供启用身份补丁的协议转换路径读取，不能视为所有模型通用系统提示词。通过后台系统设置对应项保存；后续请求按新配置处理，勿把直接 SQL 更新视为已完成运行时刷新。'),
    ('invitation_code_enabled', '邀请码注册开关', '用途：启用注册所需的邀请码校验，和推广返利邀请码不是同一开关。格式：true/false文本，仅true启用；Key缺失/读取异常默认关闭。仅新注册流程受影响，已有账号登录不因此关闭；需与开放注册状态及有效邀请码配合。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('linuxdo_connect_client_id', 'Linux DO 应用 Client ID', '用途：Linux DO Connect授权请求的客户端应用标识。格式：字符串，DB非空覆盖部署配置，空/缺失回退部署配置，未配置无可用默认应用；启用Linux DO登录时必填，需和其客户端凭据匹配。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('linuxdo_connect_enabled', 'Linux DO 登录开关', '用途：开放Linux DO Connect的OAuth登录/绑定。格式：true/false文本，存在时仅true启用；Key缺失回退部署配置，部署默认false。启用仍要求Client ID、必要凭据和授权/换令牌/用户信息/回调端点完整，不能仅设置true完成接入。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('linuxdo_connect_redirect_url', 'Linux DO 后端授权回调地址', '用途：接收Linux DO授权码的服务端OAuth回调地址，与前端登录完成跳转不同。格式：绝对http(s) URL；DB非空覆盖部署配置，空/缺失回退部署配置，未配置不能完成启用。需与提供方登记回调一致。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('login_agreement_documents', '登录条款文档列表', '用途：保存登录前展示的多份条款。格式：JSON数组，每项{id,title,content_md}，正文为Markdown；ID会规范化并去重。空值、解析失败或无有效文档时回退四份内置空正文模板（服务条款、使用政策、支持地区、服务特定条款）。配合条款开关使用，文档及更新日期一起参与修订标识。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('login_agreement_enabled', '登录条款确认开关', '用途：控制登录页面是否展示并要求确认配置的条款文档。格式：true/false文本，仅true启用，初始化false。配合login_agreement_mode/documents/updated_at生成展示与修订标识；不是管理员合规承诺确认记录，不能替代管理员确认流程。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('login_agreement_mode', '登录条款展示方式', '用途：选择登录条款的确认界面。格式：modal（弹窗）/checkbox（勾选）；大小写和首尾空白规范化，只有checkbox保留，其他/空值回退modal。仅登录条款开关启用时影响前端展示，不改变文档正文。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('login_agreement_updated_at', '登录条款展示更新日期', '用途：显示条款更新时间，并参与条款修订摘要计算，使前端区分条款版本。格式：日期文本字符串，空值回退2026-03-31；不是数据库行updated_at列，也不是自动更新时间戳。仅条款展示/确认流程使用，应随实际条款更新维护。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('max_claude_code_version', '最高入站 Claude Code 版本', '限制已识别 Claude Code 客户端的入站版本最高边界。存储三段数字版本字符串，留空不检查该方向；同时填写上下限时最大值不得低于最小值。仅作用于对应 Claude Code 请求检测，count_tokens 路径排除；不是网关向上游声明的客户端版本。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('max_codex_version', 'Codex 引擎最高版本', '为启用 codex_cli_only 的账号限制入站 Codex 引擎最高版本。存储三段数字版本字符串，留空不检查该方向，上下限必须有序；并非 openai_codex_client_version 的出站身份覆盖。版本比较仅对官方 UA/官方 originator 候选执行；白名单及 App Server 候选跳过该版本块，官方身份版本无法识别时也会拒绝。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('min_claude_code_version', '最低入站 Claude Code 版本', '限制已识别 Claude Code 客户端的入站版本最低边界。存储三段数字版本字符串，留空不检查该方向；同时填写上下限时最大值不得低于最小值。仅作用于对应 Claude Code 请求检测，count_tokens 路径排除；不是网关向上游声明的客户端版本。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('min_codex_version', 'Codex 引擎最低版本', '为启用 codex_cli_only 的账号限制入站 Codex 引擎最低版本。存储三段数字版本字符串，留空不检查该方向，上下限必须有序；并非 openai_codex_client_version 的出站身份覆盖。版本比较仅对官方 UA/官方 originator 候选执行；白名单及 App Server 候选跳过该版本块，官方身份版本无法识别时也会拒绝。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('model_plaza_description', '模型广场说明', '用途：在模型广场接口返回站点自定义说明。格式：说明文本字符串，缺失默认为空；仅在模型广场启用并通过访问条件时有意义。通过后台模型广场设置保存，下次广场接口读取新说明；不改变模型定价、分组倍率或可调用权限。'),
    ('model_plaza_enabled', '模型广场开关', '用途：启用公开分组/模型价格展示广场及页面入口，关闭时广场接口返回404。格式：true/false，缺失或读取失败默认false。通过后台模型广场设置保存，后续接口实时读取；是否登录另由model_plaza_require_auth控制，后台模式仍限制非管理员访问。'),
    ('model_plaza_require_auth', '模型广场要求登录', '用途：模型广场开启时要求访客先登录，未登录请求被拒绝。格式：true/false，默认false（允许匿名查看），不绕过分组可见性和后台模式限制。通过后台模型广场设置保存，后续广场请求读取，不授予额外模型调用权限。'),
    ('oidc_connect_allowed_signing_algs', 'OIDC 允许签名算法', '用途：限制可接受的ID Token JWT签名算法。格式：逗号分隔字符串，读取时去空白、转大写、去重；初始化RS256,ES256,PS256。DB非空值优先于部署配置；validate_id_token开启时有效配置不能为空，最终算法仍需JWT库与公钥类型支持，不应填写none来跳过签名验证。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_authorize_url', 'OIDC 授权端点', '用途：用户浏览器跳转到身份提供方登录并授予授权码的端点。格式：绝对http(s) URL；初始化空，DB非空覆盖部署配置，仍为空时从发现文档authorization_endpoint补齐。启用OIDC时最终端点必须存在且合法。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_client_id', 'OIDC 客户端 ID', '用途：授权请求及ID Token受众验证使用的客户端标识。格式：字符串；初始化空，DB非空覆盖部署配置，空/缺失回退配置，启用OIDC时必须非空。需与提供方创建的应用及所选认证方式一致。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_clock_skew_seconds', 'OIDC 令牌时间容差', '用途：校验ID Token有效期等时间声明时允许的时钟误差。格式：0至600的整数秒，初始化120；解析不了时沿用部署配置，管理读取无有效配置时回退120。仅ID Token验证路径使用，0表示不增加容差，不是会话有效期。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_discovery_url', 'OIDC 自动发现地址', '用途：读取OIDC提供方元数据以补齐授权、令牌、用户信息和JWKS端点。格式：可空绝对http(s) URL；DB非空覆盖部署配置；最终空值按issuer去尾斜杠后加/.well-known/openid-configuration生成。仅缺少授权/令牌端点或校验ID Token但缺JWKS时触发发现请求。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_enabled', 'OIDC 单点登录开关', '用途：开放通用OIDC提供方的登录与绑定。格式：true/false文本，仅true启用；初始化false，Key缺失回退部署配置。启用须Client ID、Issuer、回调地址、含openid的Scopes及有效授权/令牌端点完整；校验ID Token时还需JWKS和签名算法。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_frontend_redirect_url', 'OIDC 前端完成地址', '用途：后端完成OIDC身份处理后，浏览器进入的前端回调页面。格式：站内根路径或合法绝对http(s) URL；初始化/auth/oidc/callback，DB非空优先于部署配置。启用时最终不能为空并通过前端重定向校验。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_issuer_url', 'OIDC 签发者地址', '用途：标识OIDC提供方issuer，作为ID Token issuer验证和默认发现地址的基础。格式：绝对http(s) URL；初始化空，DB非空优先、空/缺失回退部署配置，启用必填。开启ID Token校验时令牌iss必须匹配，不应填写单个授权端点代替issuer。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_jwks_url', 'OIDC 签名公钥集合地址', '用途：获取校验ID Token签名的JWKS公钥集合。格式：绝对http(s) URL；初始化空，DB非空覆盖部署配置，仍缺时可由发现文档jwks_uri补齐。validate_id_token=true时最终必填；即使关闭校验，非空值也会做URL格式检查。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_provider_name', 'OIDC 提供方展示名称', '用途：登录页面展示自建OIDC身份提供方的名称。格式：文本字符串，DB非空优先，空/缺失回退部署配置，再回退OIDC。仅展示标签，不决定issuer或信任哪个身份提供方。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_redirect_url', 'OIDC 后端授权回调地址', '用途：身份提供方授权后携带code/state返回的后端地址。格式：绝对http(s) URL；初始化空，DB非空覆盖部署配置，启用时最终必填并与提供方登记一致。它不是frontend_redirect_url。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_require_email_verified', 'OIDC 要求上游邮箱已验证', '用途：要求OIDC身份资料明确带email_verified=true，才继续登录/注册处理。格式：true/false文本，仅true开启；初始化false，缺失回退部署配置。开启后false或缺少该声明都会拒绝；与本地注册邮件验证码开关及强制补充邮箱设置独立。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_scopes', 'OIDC 授权范围', '用途：控制OIDC授权请求申请的scope。格式：空白分隔的scope字符串，必须包含openid；初始化为openid email profile，DB非空优先于部署配置。可按提供方能力增加范围，但不能移除openid后仍期待OIDC流程工作。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_token_auth_method', 'OIDC 令牌端点认证方式', '用途：控制授权码换令牌时如何发送客户端凭据。格式：client_secret_post（请求体）、client_secret_basic（HTTP Basic）、none（不发送客户端密钥）；空值按post路径。初始化client_secret_post，DB非空值去空白转小写后优先；post/basic要求配置Client Secret，none用于匹配的公共客户端配置。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_token_url', 'OIDC 令牌交换端点', '用途：后端提交授权码换取访问令牌及ID Token的端点。格式：绝对http(s) URL；初始化空，DB非空覆盖部署配置，仍为空时从发现文档token_endpoint补齐。启用时最终不能为空，客户端认证方式由token_auth_method控制。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_use_pkce', 'OIDC PKCE 开关', '用途：授权码流程增加PKCE校验，授权时发送挑战、换令牌时提交验证值。格式：true/false文本，仅true开启；新初始化与读取缺省为true，除非部署配置显式覆盖；已存false保持false。仅新的OIDC授权流程生效，应通过后台保存保留兼容设置，不应假定升级自动开启已有配置。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_userinfo_email_path', 'OIDC 邮箱 JSON 路径', '用途：指定userinfo响应中优先提取邮箱的GJSON路径。格式：路径字符串（如data.email），初始化空；已存空串表示不指定自定义路径，Key缺失才回退部署配置。自定义路径无值时继续尝试email、user.email、data.email、attributes.email；不修改上游email_verified声明。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_userinfo_id_path', 'OIDC 用户标识 JSON 路径', '用途：指定userinfo响应中优先提取稳定身份标识的GJSON路径。格式：路径字符串，初始化空；已存空串不指定自定义路径，缺失回退部署配置。自定义路径无值时依次尝试sub、id、user_id、uid、user.id；该值关系到账号绑定，不能把易变昵称作为稳定ID。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_userinfo_url', 'OIDC 用户信息端点', '用途：后端使用访问令牌获取用户身份、邮箱和昵称的接口。格式：可空绝对http(s) URL；初始化空，DB非空覆盖部署配置；发生自动发现时可从userinfo_endpoint补齐。是否需要此端点取决于令牌及身份提取流程，填值时必须合法；不是最终前端地址。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_userinfo_username_path', 'OIDC 用户名 JSON 路径', '用途：指定userinfo响应中优先提取用户名的GJSON路径。格式：路径字符串，初始化空；已存空串不指定自定义路径，缺失回退部署配置。自定义路径无值时尝试preferred_username、username、name、user.username、user.name；与用于身份绑定的稳定ID路径不同。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('oidc_connect_validate_id_token', 'OIDC ID Token 校验开关', '用途：验证ID Token签名、issuer、audience、时间及nonce等身份约束。格式：true/false文本，仅true开启；新初始化及读取缺省为true，显式部署覆盖或已有false会保留。开启要求提供ID Token、JWKS和允许算法；关闭不执行这套ID Token验证，不代表其他OAuth检查也关闭。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('openai_advanced_scheduler_enabled', 'OpenAI 高级调度总开关', '控制 OpenAI 账号选择是否使用高级调度器。存储 true/false 文本，默认 false；开启后启用高级评分/负载均衡及对应 Top-K、权重覆盖，关闭时不应用这些数据库覆盖值并回到原调度路径。仍受账号能力、配额、分组及并发过滤约束。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_lb_top_k', 'OpenAI 高级调度候选 Top-K', '覆盖高级调度评分后的候选池规模。存储正整数文本，空值表示使用 gateway.openai_ws.lb_top_k 配置，代码默认 7；非法或非正值运行时视为未覆盖。仅高级调度总开关开启时采用该覆盖；不是并发上限。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_sticky_weighted_enabled', 'OpenAI 会话粘性加权调度', '控制高级调度是否将 previous_response 和会话粘性作为候选加分，允许在可迁移的上下文请求中综合评分选择账号。存储 true/false，默认 false；仅高级调度总开关开启时有效。关闭时沿用粘性优先分层逻辑；不意味着所有 previous_response 请求都可跨账号迁移。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_subscription_priority_enabled', 'OpenAI 订阅账号优先', '在高级调度负载均衡阶段优先尝试 ChatGPT 订阅账号池，再按候选与并发情况回退常规池/等待方案。存储 true/false，默认 false；需高级调度总开关开启，不改变用户订阅计费方式。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_error_rate', 'OpenAI 账号错误率权重', '提高历史错误率较低账号的评分贡献。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 0.8。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_load', 'OpenAI 账号空闲负载权重', '提高并发负载率较低账号的评分贡献。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 1.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_previous_response', 'OpenAI 上次响应账号粘性权重', '为允许迁移的 previous_response_id 对应账号额外加分，需会话粘性加权开关开启。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 5.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_priority', 'OpenAI 账号优先级权重', '提高账号 priority 数值较小者的评分贡献。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 1.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_queue', 'OpenAI 账号等待队列权重', '提高等待队列较短账号的评分贡献。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 0.7。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_quota_headroom', 'OpenAI 剩余额度权重', '调整根据账号剩余额度及用量快照生成的评分贡献。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 0.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_reset', 'OpenAI 额度重置时间权重', '提高配额窗口更早重置账号的评分贡献；优先 Codex 5h 重置时间，再回退会话窗口，无有效窗口不加分。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 0.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_session_sticky', 'OpenAI 会话账号粘性权重', '为当前会话粘性账号额外加分，需会话粘性加权开关开启。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 3.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_ttft', 'OpenAI 账号首 Token 延迟权重', '提高首 Token 延迟较低账号的评分贡献；无可比较样本时使用中性因子。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 0.5。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_advanced_scheduler_weight_upstream_cost', 'OpenAI 上游成本权重', '调整按上游计费倍率比较的成本评分，较低成本更有利；仅请求启用上游 Token 成本信号时参与。存储有限非负小数文本，无单位；0 关闭本因子，空值继承 gateway.openai_ws.scheduler_score_weights 对应配置，未另配时默认 0.0。仅高级调度开启时使用数据库覆盖；各基础权重合计不能全为零。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_codex_client_version', 'Codex 出站客户端版本覆盖', '管理员指定网关向 ChatGPT/Codex 上游声明的版本，作用于规范 User-Agent 与 version 头。存储最多 64 字符的数字点分版本，可带 -alpha.4 等预发布后缀；非法值归一化为空。留空依次使用自动同步稳定版本、代码内置版本，不等于 min_codex_version 的入站版本限制。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('openai_codex_client_version_synced', 'Codex 自动同步版本状态', '系统维护的官方 Codex 最新稳定版本同步结果，存储经过版本格式校验的文本。缺失或空值表示暂无有效结果；仅在管理员 openai_codex_client_version 为空时参与出站版本回退，再无值使用内置版本。由同步任务独占写入并清理版本缓存，后台只读展示；固定版本应修改管理员覆盖项，不应手改此状态。'),
    ('openai_codex_user_agent', 'Codex 出站 User-Agent 模板', '配置 OpenAI Codex 出站完整 User-Agent 文本，供需要规范客户端身份的转发路径使用。留空按生效 Codex 客户端版本生成标准 CLI UA；当前实现会按生效版本重建版本段，因此该项主要提供客户端名及系统/架构/终端后缀，不能用来固定旧版本。应通过后台 User-Agent 设置保存，运行时有 60 秒缓存；固定版本用 openai_codex_client_version。'),
    ('openai_codex_version_auto_sync_enabled', 'Codex 版本自动同步', '控制后台任务拉取官方 Codex 最新稳定发布版本。存储 true/false；缺失或空值默认 true。默认每 6 小时检查，启动时判断已同步结果是否仍新鲜；关闭只停止新同步，不清除已有 synced 回退值，管理员版本覆盖始终优先。通过后台系统设置保存，由后续同步轮次读取；不会安装或升级本机客户端。'),
    ('openai_fast_policy_settings', 'OpenAI Fast 服务等级策略', '控制请求 service_tier 的放行、过滤、拒绝或强制 priority。存储 JSON 对象 {rules:[...]}；规则包含 service_tier（all/priority/ultrafast/flex/missing）、action（pass/filter/block/force_priority）、scope（all/oauth/apikey/bedrock），可选 user_ids、model_whitelist、fallback_action 及错误文案。缺失/空值/非法 JSON 回退空规则，保留上游语义。通过后台 OpenAI Fast 策略编辑器保存校验；只影响匹配规则的请求。'),
    ('openai_low_upstream_rate_priority_enabled', 'OpenAI 旧调度低成本优先', '控制旧 OpenAI 调度按上游 Token 参考倍率优先选择低成本账号。存储 true/false，默认 false；仅高级调度总开关关闭时生效。成本信号来源包括 API Key 上游计费快照和 OAuth 参考倍率，仍受账号可用性过滤；不是用户实际扣费倍率。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_oauth_scheduling_rate_multiplier', 'OpenAI OAuth 调度参考成本倍率', '为 OpenAI OAuth 类账号提供成本调度比较用的参考倍率，存储有限非负小数文本，无币种单位。Key 缺失默认 1；显式空值/非法值表示不覆盖，此时回退账号 BillingRateMultiplier。0 合法。影响旧调度低成本优先或高级调度成本评分，不修改用户计费价格。通过后台 OpenAI 高级调度设置保存校验；保存刷新本进程缓存，运行时读取缓存周期为 5 秒。'),
    ('openai_ttft_mode', 'OpenAI 首 Token 统计口径', '控制 Responses first_token_ms 的取值口径，存储 semantic 或 visible；缺失/非法值默认 semantic。semantic 跳过初始化元数据后将首个语义 SSE 事件计为开始；visible 等待有实际可用内容的文本、推理、工具参数、图像等事件，不仅限最终回答文字。只改变统计口径，不是响应超时上限。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('ops_alert_runtime_settings', '运维告警评估运行配置', '控制运维告警评估频率、分布式互斥与静默。存储 JSON：evaluation_interval_seconds（1～86400 秒）、distributed_lock（enabled/key/ttl_seconds）、silencing（enabled、全局/逐规则截至 RFC3339 时间和原因），并保留 thresholds 结构。缺失或坏 JSON 回退默认：60 秒评估、分布式锁开启且 TTL 30 秒、静默关闭。通过后台运维告警运行设置保存；评估器在后续周期读取，且受运维总开关控制。'),
    ('ops_email_notification_config', '运维告警与报表邮件配置', '配置运维告警和定时报表邮件。存储 JSON，含 alert/report 两部分：收件人数组、启用项、最低级别、每小时限额、秒级批处理窗口，以及日报/周报/错误摘要/账号健康报告的 cron 计划。缺失或坏 JSON 用默认：告警 enabled=true 但收件人为空，报表关闭；日报默认每日 09:00、周报每周一 09:00。实际发送还需有效 SMTP/收件人与相应任务启用。通过后台运维邮件通知设置保存，发送/调度流程后续读取。'),
    ('ops_metric_thresholds', '运维仪表盘指标标色阈值', '配置运维指标异常标色阈值，存储 JSON：sla_percent_min、ttft_p99_ms_max、request_error_rate_percent_max、upstream_error_rate_percent_max，字段可省略/null。百分比范围 0～100，TTFT 单位毫秒且非负。缺失或坏 JSON 默认分别为 99.5%、500 ms、5%、5%；这不是账号自动停调阈值，也不直接创建告警规则。通过后台运维指标阈值入口保存，后续仪表盘读取使用。'),
    ('ops_metrics_interval_seconds', '运维系统指标采集间隔', '控制运维指标采集器轮询间隔。存储整数文本，单位秒；未配置/解析失败默认 60，读取限制为 60～3600。只在运维采集启用时作用，采集器每轮重新计算间隔，不是页面自动刷新时间。通过后台系统设置的运维监控项保存，随后采集轮次采用新间隔。'),
    ('ops_monitoring_enabled', '运维监控总开关', '运维模块数据库软开关，存储 true/false；默认 true，false/0/off/disabled 可关闭。还受配置文件 ops.enabled 硬开关限制，软开关不能覆盖硬关闭。影响运维接口、采集/聚合和告警等监控流程，不等于停止代理业务。通过后台系统设置保存会发布本进程快照；运行时另有约 30 秒（±20%）跨实例刷新，直接 SQL 更新不代表所有快照即时同步。'),
    ('ops_query_mode_default', '运维仪表盘默认查询模式', '指定未显式选择模式时的运维仪表盘数据查询方式。存储 auto/raw/preagg：raw 查原始日志，preagg 用预聚合表，auto 按规则选择；缺失或无效值为 auto。显式请求参数优先；若配置禁用自动使用预聚合，auto 转为 raw，强制 preagg 仍可请求且需数据已聚合。通过后台系统设置保存，后续仪表盘查询读取。'),
    ('ops_realtime_monitoring_enabled', '运维实时监控开关', '控制运维实时信号、WebSocket/QPS 推送等功能。存储 true/false 文本；默认开启，false/0/off/disabled 关闭。只有总运维监控硬/软开关均允许时才能开启，不负责普通代理请求转发。通过后台系统设置保存，后续实时功能检查读取；已有页面连接按对应处理逻辑刷新状态。'),
    ('ops_runtime_log_config', '运行日志与保留策略', '配置当前进程日志行为，存储 JSON，含 level（debug/info/warn/error）、stacktrace_level（none/error/fatal）、caller、persist_access_logs、enable_sampling、sampling_initial/sampling_thereafter、retention_days（1～3650 天）、request_retention_days（0～3650 天）。缺失时由日志/保留配置生成默认值；无外部覆盖时 info、error 堆栈、系统日志 30 天、访问日志持久化和采样关闭。通过后台运维运行日志入口保存，执行 logger 热重配与清理任务刷新；直接 SQL 不会完成这些回调。source/updated_at/updated_by_user_id 为系统维护信息。'),
    ('passkey_enabled', 'Passkey 登录开关', '用途：允许使用WebAuthn/Passkey登录。格式：true/false文本，仅true启用；只有部署WebAuthn已有效配置时才可启用，在有效配置下Key缺失默认true，否则始终关闭。读取失败关闭并返回错误；该DB开关不能替代或放宽RP ID、Origin等部署安全配置。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('password_reset_enabled', '邮箱密码重置开关', '用途：允许通过邮件重置账号密码。格式：true/false文本，仅true启用；Key缺失或读取错误默认关闭。必须同时email_verify_enabled=true且邮件服务可用，否则即使本Key为true也不生效；不修改任何已有密码。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('payment_enabled', '在线支付总开关', '用途：控制新建在线充值/订阅支付订单，关闭时CreateOrder返回PAYMENT_DISABLED。格式：true/false，只有true启用，缺失或查询失败默认false。通过后台支付设置保存，后续新建订单读取；不等于余额消费开关，也不自动作废已存在订单。'),
    ('payment_visible_method_alipay_enabled', '支付宝入口启用', '用途：控制用户收银台支付宝可见方式。格式：true/false，缺失默认false；还须选择有效来源并存在该来源已启用且支持支付宝的实例，否则不展示。通过后台支付方式设置保存，后续收银台配置及选路读取；不应仅依赖ENABLED_PAYMENT_TYPES。'),
    ('payment_visible_method_alipay_source', '支付宝入口收款来源', '用途：决定支付宝可见方式走官方支付宝还是易支付，避免相同入口混用供应商。格式：official_alipay或easypay_alipay（兼容official/alipay/easypay等旧别名）；空/非法归为空，无可用来源。入口启用时后台要求合法来源且实际实例可用；通过后台支付方式设置保存，影响之后的选路，不替换已有订单供应商快照。'),
    ('payment_visible_method_wxpay_enabled', '微信支付入口启用', '用途：控制用户收银台微信支付可见方式。格式：true/false，缺失默认false；必须同时配置有效收款来源和支持该方式的已启用实例。通过后台支付方式设置保存，后续收银台重新读取，不能仅用支付类型字符串启用不可用通道。'),
    ('payment_visible_method_wxpay_source', '微信支付入口收款来源', '用途：指定微信支付可见入口使用官方微信或易支付。格式：official_wxpay或easypay_wxpay（兼容official/wxpay/wechat/easypay等旧别名），空/非法归为空。启用入口时需合法来源及可用实例；通过后台支付方式设置保存后用于新订单选路，已创建订单继续沿用供应商快照。'),
    ('plugin_management_enabled', '插件管理入口显示开关', '控制后台插件管理侧边栏入口是否显示。存储 true/false，仅 true 开启；默认 false。只控制管理界面的可见性，关闭不会停止、卸载或改变已加载的插件运行时。通过后台系统设置保存并刷新页面，使用公开配置及页面注入缓存刷新流程。'),
    ('promo_code_enabled', '优惠码功能开关', '用途：启用注册等流程中的优惠码权益申请。格式：true/false，默认启用；运行读取仅明确字符串false关闭，缺失或读取错误按开启处理。通过后台系统设置保存，后续优惠码处理读取，不撤回已经发放的权益，也不是邀请注册码开关。'),
    ('purchase_subscription_enabled', '外部购买订阅页面入口', '用途：展示指向指定外部URL的“购买订阅”页面入口，不是订阅计费总开关或内置在线支付开关。格式：true/false，缺失默认false；启用时purchase_subscription_url必须非空且为绝对http(s)地址。通过后台站点设置保存，刷新公开配置后显示，并将相应来源用于页面安全策略。'),
    ('purchase_subscription_url', '外部购买订阅页面地址', '用途：提供外部“购买订阅”页面所用URL。格式：绝对http(s) URL，去首尾空白；默认空，入口开启时必填，关闭时可空但非空仍校验。通过后台站点设置保存并刷新页面生效，不自动创建支付通道、套餐或订单。'),
    ('registration_email_domain_quota_enabled', '非白名单邮箱域名限量注册', '用途：邮箱后缀白名单非空时，允许不在白名单的可注册主域名最多注册一个账号。格式：true/false文本，仅true启用，初始化及缺失/错误默认false（严格白名单拒绝）。域名按公共后缀归一，子域合并计数；白名单为空时仍允许所有域名，精确邮箱黑名单优先拒绝。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('registration_email_suffix_whitelist', '注册邮箱后缀白名单', '用途：限制注册邮箱域名。格式：JSON字符串数组，精确域使用@example.com，通配域使用*.example.com（包含根域及子域）；大小写规范化、去重。初始化[]，空/无法解析时返回空名单，空名单不限制后缀；非空名单与域名限量注册开关共同决定非白名单请求是否拒绝或仅允许一个账号。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('registration_enabled', '开放注册总开关', '用途：允许创建新的本地用户账号。格式：true/false文本，仅true开放。全新初始化写true；但运行时Key缺失或数据库读取错误时安全回退false，因此初始化默认与异常回退不同。关闭通常阻止新注册，已绑定账号仍可登录；钉钉internal_only的显式注册豁免有独立规则。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('rewrite_message_cache_control', 'Claude 消息缓存断点改写', '控制旧版 messages 缓存断点重写。存储 true/false；默认 false。开启后移除 messages[*].content[*] 原有 cache_control，再在最后一条消息及消息数至少四条时的倒数第二个 user 消息上设置稳定断点；只作用于调用该处理的 Claude 网关请求，不等于清理服务端缓存。通过后台系统设置对应项保存会刷新本进程配置；相关网关热路径采用 60 秒缓存。'),
    ('risk_control_enabled', '风控中心总开关', '用途：启用风控入口及请求内容审核/审计相关链路，后续处理仍受内容审核配置、分组/模型范围与用户白名单约束。格式：true/false文本，仅true启用；迁移初始false，Key缺失或读取失败默认关闭。运行时使用配置快照，不能把关闭理解成删除历史审计或清除已有封禁。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('session_binding_enabled', '登录会话 IP 和 UA 绑定', '用途：会话与登录时客户端IP/User-Agent绑定，启用后带绑定摘要的会话任一值改变会失效并撤销。格式：true/false文本，仅true启用，缺失/读取错误默认false。移动网络或多出口场景可能频繁失效；对没有绑定摘要的旧会话不会凭空补绑定，需通过正常登录生成。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('smtp_from', '邮件发件人地址', '用途：构造SMTP信封From及邮件From头的邮箱地址。格式：合法邮箱地址字符串，读取去首尾空白；缺失为空，发送构造阶段会校验，不会自动把smtp_username当发件人。通过后台邮件设置保存并测试连接/发信，后续发送读取，与服务器账号允许的发件地址保持一致。'),
    ('smtp_from_name', '邮件发件人显示名', '用途：邮件From头显示名称，不作为SMTP登录账号。格式：普通文本字符串，默认空，发送时清理不安全邮件头字符；为空时按地址生成邮件头。通过后台邮件设置保存，之后新发邮件读取，不修改已发送邮件。'),
    ('smtp_host', 'SMTP服务器主机', '用途：验证码、重置密码及通知邮件的SMTP目标主机。格式：主机名/IP字符串，端口另用smtp_port，不填写URL协议或凭据；读取去首尾空白。缺失/空会报邮件未配置并跳过相关发送。通过后台邮件设置保存，使用测试连接验证，后续发信读取。'),
    ('smtp_port', 'SMTP服务器端口', '用途：与smtp_host组合建立SMTP连接。格式：TCP端口整数，正常范围1～65535；缺失或无法解析默认587，实际读取未自动把越界数值改为默认。通过后台邮件设置填写与服务器匹配端口并测试，后续发信使用；是否强制TLS由smtp_use_tls另行控制。'),
    ('smtp_use_tls', 'SMTP强制加密', '用途：控制邮件连接加密策略。格式：true/false，缺失默认false；true先尝试隐式TLS，遇明文问候回退为强制STARTTLS，不能建立加密则失败；false仍在服务器支持时机会式STARTTLS升级，并非强制禁止TLS。通过后台邮件设置保存及测试，发送和测试连接共用该路径。'),
    ('smtp_username', 'SMTP认证用户名', '用途：SMTP PlainAuth登录身份，与smtp_password配合；不等于发件地址。格式：服务器要求的账号字符串，读取去首尾空白，默认空；发送流程仍执行认证，空值不会自动切为匿名投递。通过后台邮件设置保存并测试，后续新发信读取，不应在说明中记录实际账号或密码。'),
    ('step_up_enabled', '敏感操作二次验证开关', '用途：对账号/代理导出、备份创建下载、S3配置、提升管理员等敏感操作要求会话完成有效期内的TOTP step-up验证。格式：true/false文本，仅true启用，缺失/读取错误默认false。仅作用于已接入该门控的路由，不等于所有请求都要求二次验证，也不代替用户TOTP绑定。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('subscription_enabled', '用户端订阅功能入口', '用途：控制用户端订阅菜单、购买页订阅标签、顶部额度提示、用量筛选及/subscriptions路由。格式：后台保存true/false，默认true；读取时false、0、off、disabled（忽略大小写及首尾空白）均关闭。此为用户界面软开关，已有订阅计费、订阅API及管理员管理不受影响；与BALANCE_PAYMENT_DISABLED组成站点计费模式。通过后台计费/系统设置保存并刷新公开配置。'),
    ('subscription_expiry_notify_enabled', '订阅到期邮件提醒', '用途：定时检查有效订阅，在剩余7、3、1天时发送到期提醒。格式：后台保存true/false，缺失默认开启；false、0、off、disabled（忽略大小写及首尾空白）均关闭；数据库读取非缺失错误时跳过该轮提醒。需SMTP可用及有效用户邮箱；通过后台通知设置保存，下次提醒扫描使用，不改变订阅到期状态处理，也不立即批量发信。'),
    ('table_default_page_size', '表格默认每页条数', '用途：为采用全局分页偏好的列表提供默认page size。格式：整数条数5～1000，缺失/解析失败/越界回退20；页面自身分页状态或专用实现可能覆盖。通过后台站点/表格设置保存，用户重新读取公开配置后作为默认值，不强制修改所有正在浏览的分页。'),
    ('table_page_size_options', '表格每页条数候选', '用途：提供全局分页组件可选择的page size。格式：JSON整数数组，值5～1000，自动去重并升序；初始化配置为[10,20,50,100]，读取空/非法或过滤后无有效项时回退[10,20,50]。通过后台站点/表格设置保存并刷新公开配置，专用固定分页页面可不使用本项。'),
    ('tencent_captcha_app_id', '腾讯验证码应用 ID', '用途：标识腾讯天御验证码应用，前端SDK与后端票据校验使用同一App ID。格式：正整数字符串，后端转uint64；无有效默认值，启用腾讯验证码时必填，需与地域和配套凭据一致。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('tencent_captcha_enabled', '腾讯验证码开关', '用途：启用腾讯天御的人机校验。格式：true/false文本，只有true启用，缺失默认false。需正整数App ID、AppSecretKey及腾讯云SecretId/SecretKey；与Turnstile和阿里云验证码互斥，校验失败或配置缺失拒绝相应登录/注册请求。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('tencent_captcha_region', '腾讯验证码站点地域', '用途：同时选择腾讯验证码前端SDK和服务端票据校验站点。格式：cn（中国站）/intl（国际站）；仅intl按国际站处理，空或其他值回退cn。必须与Captcha App ID所属站点匹配；仅腾讯验证码启用时使用。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('totp_enabled', 'TOTP 双因素认证功能开关', '用途：开放TOTP双因素认证功能供用户绑定及登录验证。格式：true/false文本，仅true启用；Key缺失/读取错误默认false。后台启用需要手动配置TOTP加密密钥；功能开关本身不会自动替用户生成或绑定验证器。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('turnstile_enabled', 'Cloudflare Turnstile 开关', '用途：控制Turnstile人机验证。格式：true/false文本，只有true开启，缺失/读取错误默认false；启用需Site Key和Secret Key。与腾讯/阿里云验证码互斥；release部署另有强制验证配置时，不能仅靠此Key=false推断请求一定免验证。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('turnstile_site_key', 'Turnstile 公开站点 Key', '用途：前端Turnstile组件初始化用的公开Site Key，随公共设置下发，不是服务端Secret Key。格式：字符串，缺失默认空，启用Turnstile时必填；应与已配置Secret Key所属站点对应，后台变更时校验配套凭据。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('web_search_emulation_config', '联网搜索模拟配置', '配置由网关代执行的联网搜索。存储 JSON {enabled,providers:[...]}，provider 包含 type（brave/tavily/exa）、api_key、quota_limit（null 表示不限）、subscribed_at/expires_at（Unix 秒）、proxy_id；type 不可重复，api_key_configured/quota_used 属只读展示。缺失/非法 JSON 默认关闭、无提供商。还需账号/渠道启用且请求符合仅搜索工具等条件，OpenAI OAuth 保留原生搜索。必须通过后台 Web Search 模拟入口保存，以校验、保留未重填的密钥、刷新 60 秒配置缓存并重建搜索 Manager；不要在备注保存密钥。'),
    ('wechat_connect_app_id', '微信兼容应用标识', '用途：保留旧版微信登录App ID，并作为未配置专属应用标识时的兼容回退。格式：微信平台分配的App ID字符串，初始化为空；运行时按本项、部署旧App ID、部署open/mp/mobile App ID顺序取首个非空值。新配置应优先使用对应open/mp/mobile专属字段；需与同一应用的App Secret配套，不同能力不能任意混用应用标识。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_enabled', '微信登录总开关', '用途：控制微信登录能力整体开放。格式：true/false文本，去空白后仅true启用；数据库初始化false，Key缺失时回退部署配置。开启后还须至少有open或mp能力已启用且App ID/App Secret齐全，当前Web登录才可用；mobile能力单独开启不满足Web登录条件。后台在三种能力均未勾选时会按mode补选一种能力，并校验其配置。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_frontend_redirect_url', '微信登录前端回跳地址', '用途：微信回调处理后跳转到前端的认证结果页面。格式：站内绝对路径或通过后端校验的绝对http(s) URL，默认/auth/wechat/callback；数据库非空值优先，其次部署配置，最后使用默认路径。该地址是前端结果页，与微信平台登记的后端OAuth回调地址不同。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_mobile_app_id', '微信移动应用标识', '用途：标识微信开放平台的移动应用。格式：App ID字符串，初始化为空；运行时按专属数据库值、部署MobileAppID、旧版App ID回退。启用mobile能力时须与对应App Secret配套；本项只是移动应用能力配置，当前Web登录接口只接受open或mp模式。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_mobile_enabled', '微信移动应用能力开关', '用途：启用移动应用能力配置及对外能力标识。格式：true/false文本，去空白后仅true启用，初始化false；需微信总开关及移动App ID/App Secret。后台禁止与mp能力同时开启；仅开启mobile不能使当前Web登录接口可用。旧数据未设置任何能力开关时，运行时会从部署能力或旧总开关+mode兼容推导。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_mode', '微信登录兼容模式', '用途：保存微信能力的兼容模式，用于旧数据推导能力、归一化作用域及后台缺省补选。格式：open、mp、mobile，初始化open；运行时无效或空值归一为open，并按实际启用能力修正，后台拒绝其他值。当前Web登录请求仅支持open/mp；未明确请求模式时按是否微信内置浏览器选择mp或open，因此本项不是强制所有请求使用某一入口的开关。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_mp_app_id', '微信公众号应用标识', '用途：标识用于微信内网页授权的公众号应用。格式：App ID字符串，初始化为空；运行时按专属数据库值、部署MPAppID、旧版App ID回退。启用mp能力时须与公众号App Secret配套；微信支付身份授权路径也复用该公众号能力和凭据。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_mp_enabled', '微信公众号网页授权开关', '用途：开放微信公众号mp网页授权能力。格式：true/false文本，去空白后仅true启用，初始化false；需微信总开关、公众号App ID/App Secret及有效回调地址。后台禁止与mobile能力同时开启；可与open并用。旧数据未设置任何能力开关时，运行时会从部署能力或旧总开关+mode兼容推导。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_open_app_id', '微信网站应用标识', '用途：标识用于PC网站扫码登录的微信开放平台网站应用。格式：App ID字符串，初始化为空；运行时按专属数据库值、部署OpenAppID、旧版App ID回退。启用open能力时须与网站应用App Secret配套，并使回调配置符合对应应用要求。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_open_enabled', '微信网站扫码登录开关', '用途：开放微信网站应用open扫码登录能力。格式：true/false文本，去空白后仅true启用，初始化false；需微信总开关、网站App ID/App Secret及有效回调地址。可与mp能力并用；旧数据未设置任何能力开关时，运行时会从部署能力或旧总开关+mode兼容推导。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_redirect_url', '微信登录后端回调地址', '用途：设置微信授权完成后返回本系统的OAuth后端回调地址。格式：绝对http(s) URL，初始化为空，数据库非空值优先于部署配置；后台启用open或mp时要求填写。运行时兼容旧数据：仍为空时优先从api_base_url推导，否则按请求协议和主机生成/api/v1/auth/oauth/wechat/callback地址；反向代理部署应明确配置外部可达地址，并与微信平台配置匹配。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。'),
    ('wechat_connect_scopes', '微信网页授权范围', '用途：控制微信授权范围并按能力模式规范化。格式：单个scope文本；open固定snsapi_login，mp仅接受snsapi_base或snsapi_userinfo且默认snsapi_userinfo，mobile规范化为空。数据库初始化snsapi_login；运行时数据库非空值优先于部署配置后再按模式校正，不能用任意scope或逗号列表替代这些限定值。维护时应经后台保存以执行校验并刷新相关应用缓存，再刷新页面；直接修改 SQL 不保证同步生效。')
) AS catalog(setting_key, display_name, remark)
JOIN settings AS s ON s.key = catalog.setting_key
ON CONFLICT (setting_key) DO NOTHING;

-- 管理员确认状态按现有 Key 匹配，不固化某个部署的管理员 ID。
INSERT INTO setting_docs (setting_key, display_name, remark)
SELECT s.key, '管理员合规承诺确认记录', '用途：记录管理员已确认的部署运营合规承诺，Key冒号后的数字为管理员ID。格式：JSON对象，含version、document_zh、document_en、admin_user_id、ip_address、user_agent、accepted_at（UTC时间）。缺失、JSON无效或version不匹配当前承诺版本时仍要求确认；记录由管理员实际确认流程生成。属于系统维护记录，不是业务开关，不应手工伪造为true或复制给其他管理员；应使用后台合规确认流程更新。'
FROM settings AS s
WHERE s.key ~ '^admin_compliance_acknowledgement:[0-9]+$'
ON CONFLICT (setting_key) DO NOTHING;
$source_migration_4$),
        (5, '900005_custom_setting_docs_align_ids.sql', '9f0d2c1c5c9f93a5ca8c74718336564cdb2cc351216e6d858668f1611c602680', $source_migration_5$-- 配置说明沿用同 Key 的 settings.id，只调整说明表，不修改业务配置表。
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
$source_migration_5$)
        ) AS packaged_migrations(ordinal, filename, checksum, sql_text)
        ORDER BY ordinal
    LOOP
        SELECT m.checksum INTO recorded_checksum
        FROM schema_migrations AS m WHERE m.filename=migration_item.filename;
        IF FOUND THEN
            IF recorded_checksum IS DISTINCT FROM migration_item.checksum THEN
                RAISE EXCEPTION '迁移 % 校验和不一致，请检查代码版本，不可覆盖迁移记录', migration_item.filename;
            END IF;
            skipped_count := skipped_count + 1;
        ELSE
            EXECUTE migration_item.sql_text;
            INSERT INTO schema_migrations(filename,checksum)
            VALUES(migration_item.filename,migration_item.checksum);
            applied_count := applied_count + 1;
        END IF;
    END LOOP;

    IF to_regclass('admin_account_model_test_state') IS NULL
       OR to_regclass('admin_account_model_test_jobs') IS NULL
       OR to_regclass('admin_account_model_test_results') IS NULL
       OR to_regclass('admin_account_model_test_presets') IS NULL
       OR to_regclass('setting_docs') IS NULL THEN
        RAISE EXCEPTION '自有表缺失；可能迁移记录存在但表被手工删除，停止并回滚';
    END IF;
    IF EXISTS(SELECT 1 FROM setting_docs d LEFT JOIN settings s ON s.key=d.setting_key
        WHERE s.id IS NULL OR d.id IS DISTINCT FROM s.id) THEN
        RAISE EXCEPTION '配置说明存在孤立Key或ID不一致，停止并回滚后核对源配置';
    END IF;
    IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='setting_docs'::regclass
        AND tgname='trg_custom_setting_docs_align_id' AND tgenabled='O' AND NOT tgisinternal) THEN
        RAISE EXCEPTION '配置说明ID维护触发器缺失或未启用';
    END IF;
    IF EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='setting_docs'::regclass AND attname='id' AND atthasdef) THEN
        RAISE EXCEPTION '配置说明ID仍有独立默认值';
    END IF;
    PERFORM preset_key,name,prompt_key,model_id,model_options,reasoning_effort,reasoning_options,
        prompt,expected_answer,enabled,is_default,sort_order,created_at,updated_at
        FROM admin_account_model_test_presets LIMIT 0;

    SELECT count(*) INTO preset_count FROM admin_account_model_test_presets;
    SELECT count(*) INTO documentation_count FROM setting_docs;
    SELECT count(*) INTO undocumented_count FROM settings s
    LEFT JOIN setting_docs d ON d.setting_key=s.key WHERE d.id IS NULL;
    RAISE NOTICE '自有表补充及核验成功：本次执行 % 个迁移，跳过 % 个；测试预设 % 条，配置说明 % 条，未收录配置 % 条。若客户端关闭自动提交，请提交当前事务。',
        applied_count,skipped_count,preset_count,documentation_count,undocumented_count;
END
$custom_tables_install$;
