-- 自有配置说明表只保存维护备注，不参与业务配置读取，也不与 settings 建立外键。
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
