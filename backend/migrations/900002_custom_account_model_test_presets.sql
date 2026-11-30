-- 管理员共享的测试预设；修改此表只影响之后读取的默认参数，不改写历史任务快照。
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
