import { describe, expect, it } from 'vitest'
import type { AccountListItem } from '@/types'
import type { ModelTestJob } from '@/api/admin/accountModelTest'
import { accountExpiry, firstModelTestExpiryAt, subscriptionExpiry, modelTestKind, filterAndSortTestAccounts, isTextTestModel, latestModelTests, localModelTestOptions, modelTestPlanLabel, modelTestPlanOptions, MODEL_TEST_MAX_RESPONSE_BYTES, MODEL_TEST_PAGE_SIZE, snapshotBillingRate, snapshotUsagePercent } from '../accountModelTest'
import { createModelTestArchive, MODEL_TEST_IMPORT_MAX_BYTES, parseModelTestArchive, splitModelTestImport } from '../accountModelTestArchive'
import { buildModelTestPreview, MODEL_TEST_PREVIEW_CSP } from '../accountModelTestPreview'

function account(id: number, extra: Partial<AccountListItem> = {}): AccountListItem {
  return { id, name: `账号 ${id}`, platform: 'openai', type: 'oauth', status: 'active', ...extra } as AccountListItem
}

function job(extra: Partial<ModelTestJob> = {}): ModelTestJob {
  return { id: 'job-1', account_id: 30, account_name: '账号 30', platform: 'openai', model_id: '6a', prompt: '题目', prompt_key: 'custom', reasoning_effort: '', status: 'success', response_text: '回答', error_message: '', latency_ms: 123, created_at: '2026-11-24T03:00:00Z', started_at: null, finished_at: '2026-11-24T03:00:01Z', persisted: true, ...extra }
}

describe('账号模型测试数据', () => {
  it('先全局按最新结果排序，再进行默认分页，且筛选账号 ID', () => {
    const accounts = Array.from({ length: 40 }, (_, index) => account(index + 1))
    const latest = latestModelTests([job()])
    const filters = { search: '', platform: '', type: '', status: '', plan: '' }
    expect(filterAndSortTestAccounts(accounts, latest, filters).slice(0, MODEL_TEST_PAGE_SIZE)[0].id).toBe(30)
    expect(filterAndSortTestAccounts(accounts, latest, { ...filters, search: '30' }).map(item => item.id)).toEqual([30])
    expect(filterAndSortTestAccounts(accounts, latest, { ...filters, status: 'inactive' })).toEqual([])
  })

  it('同一账号仅保留最近一次结果，并屏蔽水位之前的活跃任务', () => {
    expect(latestModelTests([job(), job({ id: 'old', created_at: '2026-11-23T00:00:00Z' })]).get(30)?.id).toBe('job-1')
    expect(latestModelTests([job({ status: 'running' })], '2026-11-24T04:00:00Z').size).toBe(0)
  })

  it('保留清空后同一毫秒内新建的任务，最多保留 500 个终态账号', () => {
    expect(latestModelTests([job({ created_at: '2026-11-24T03:00:00.123900Z' })], '2026-11-24T03:00:00.123100Z').size).toBe(1)
    expect(latestModelTests(Array.from({ length: 520 }, (_, index) => job({ id: String(index), account_id: index + 1 }))).size).toBe(500)
  })

  it.each(['gpt-image-1', 'sora-2', 'dall-e-3', 'whisper-1', 'tts-1', 'gpt-realtime', 'text-embedding-3-small', 'grok-imagine', 'typesafe', 'cogview-3', 'cogvideo', 'seedream-4', 'embed-v4', 'jev-latest', 'text-*'])('拒绝非文本模型 %s', model => {
    expect(isTextTestModel(model)).toBe(false)
  })

  it('没有硬编码模型，合并预设与账号里的文本模型并去重', () => {
    expect(localModelTestOptions([])).toEqual([])
    expect(localModelTestOptions([account(1, { credentials: { model_mapping: { 'my-text': 'gpt-5', 'gpt-image-1': 'x', '*': 'y' }, allowed_models: ['6a', 'my-text', 'claude-sonnet'] } })])).toEqual(['6a', 'claude-sonnet', 'my-text'])
    expect(localModelTestOptions([account(1, { credentials: { allowed_models: ['text-b', 'text-a'] } })], ['text-b', 'custom-model', 'text-b', 'gpt-image-1'])).toEqual(['text-b', 'custom-model', 'text-a'])
  })

  it('账户有效期按账号 Unix 秒计算，而不是凭据有效期，七天边界和过期时刻精确区分', () => {
    const now = new Date(2026, 11, 17, 9, 0).getTime()
    const at = (seconds: number) => accountExpiry(account(1, { expires_at: now / 1000 + seconds }), now)
    expect(accountExpiry(account(1, { credentials: { expires_at: 1 }, expires_at: null }), now).state).toBe('unset')
    expect(at(0).state).toBe('expired')
    expect(at(1)).toMatchObject({ state: 'soon', days: 0 })
    expect(at(86400 * 7)).toMatchObject({ state: 'soon', days: 7 })
    expect(at(86400 * 7 + 1).state).toBe('valid')
  })

  it('订阅使用自身或父账号的到期日，忽略 OAuth 令牌时间，临界点按实际时区计算', () => {
    const now = Date.parse('2026-12-17T02:00:00Z')
    const parent = { parent_plan_type: 'promax', parent_subscription_expires_at: '2027-01-01T00:00:00Z' }
    const paid = (value: unknown) => account(64, { ...parent, credentials: { plan_type: 'promax', subscription_expires_at: value, expires_at: 1 } })
    const self = paid('2026-12-24T10:00:00+08:00')
    expect(subscriptionExpiry(self, now)).toMatchObject({ state: 'soon', days: 7, at: now + 7 * 86400000 })
    expect(subscriptionExpiry(self, now - 1).state).toBe('valid')
    expect(subscriptionExpiry(self, now + 7 * 86400000).state).toBe('expired')
    expect(accountExpiry(self, now).state).toBe('unset')
    for (const value of [undefined, '   ', 'bad-date', '0', 123]) {
      expect(subscriptionExpiry(paid(value), now).at).toBe(Date.parse(parent.parent_subscription_expires_at))
    }
    expect(subscriptionExpiry(account(68, parent), now).at).toBe(Date.parse(parent.parent_subscription_expires_at))
  })

  it.each(['Free', 'basic', 'X-Basic'])('%s 不因残留的订阅日期被误判为过期，仍保留独立的账户限制', plan => {
    const now = Date.parse('2026-12-17T02:00:00Z')
    const free = account(1, { credentials: { plan_type: plan, subscription_expires_at: '2026-12-01T00:00:00Z' }, parent_subscription_expires_at: '2026-11-01T00:00:00Z' })
    expect(subscriptionExpiry(free, now).state).toBe('unset')
    expect(firstModelTestExpiryAt(free)).toBeNull()
    expect(firstModelTestExpiryAt({ ...free, expires_at: now / 1000 })).toBe(now)
  })

  it('系统和订阅到期时间按较早日期排序，无效或缺失排在最后', () => {
    const credentials = { plan_type: 'plus', subscription_expires_at: '2027-01-16T12:00:00Z' }
    const accounts = [account(1, { expires_at: -1, credentials: { plan_type: 'pro', subscription_expires_at: 'bad' } }),
      account(2, { credentials, expires_at: Date.parse('2027-01-20T00:00:00Z') / 1000 }),
      account(3, { credentials, expires_at: Date.parse('2026-12-25T00:00:00Z') / 1000 }),
      account(4, { parent_plan_type: 'pro', parent_subscription_expires_at: '2027-01-01T00:00:00Z' })]
    const sorted = filterAndSortTestAccounts(accounts, new Map(), { platform: '', type: '', plan: '', search: '', status: '' }, 'expiry')
    expect(sorted.map(item => item.id)).toEqual([3, 4, 2, 1])
  })

  it('只有有效用量参与排序，0% 排在缺失和失效的用量前', () => {
    const accounts = [account(1), account(2, { extra: { codex_7d_used_percent: 0 } }), account(3, { extra: { codex_7d_used_percent: 99, codex_7d_reset_at: 1234 } }), account(4, { extra: { codex_7d_used_percent: 20 } })]
    const sorted = filterAndSortTestAccounts(accounts, new Map(), { platform: '', type: '', plan: '', search: '', status: '' }, 'usage', 1234000)
    expect(sorted.map(item => item.id)).toEqual([4, 2, 1, 3])
  })

  it('根据题面和真实内容区分关系图、动画、静态 SVG 与文本，不改变协议类型', () => {
    expect(modelTestKind(job({ prompt: '请画一张 ER 图' }))).toBe('diagram')
    expect(modelTestKind(job({ prompt: '给我一张 SVG 图' }))).toBe('svg')
    expect(modelTestKind(job({ response_text: '<svg><circle /></svg>' }))).toBe('svg')
    expect(modelTestKind(job({ response_text: '<svg><animateTransform /></svg>' }))).toBe('animation')
    expect(modelTestKind(job({ prompt_key: 'pelican' }))).toBe('animation')
    expect(modelTestKind(job())).toBe('text')
  })

  it('静态查看移除 SMIL 并停用 CSS 动画，不开放脚本或外部资源', () => {
    const source = '<svg><circle r="2"><animateTransform attributeName="transform" type="rotate"/><animateMotion path="M0,0L5,5"/><animate attributeName="r"/></circle></svg>'
    expect(buildModelTestPreview(source)).toContain('<animateTransform')
    const still = buildModelTestPreview(source, true)
    expect(still).not.toMatch(/<animate/i)
    expect(still).toContain('animation:none!important')
    expect(still).toContain(MODEL_TEST_PREVIEW_CSP)
  })

  it('区分缺失、真实零值、过期用量', () => {
    const now = Date.parse('2026-11-24T04:00:00Z')
    expect(snapshotUsagePercent(account(1), '5h', now)).toBeNull()
    expect(snapshotUsagePercent(account(1, { extra: { codex_5h_used_percent: 0 } }), '5h', now)).toBe(0)
    expect(snapshotUsagePercent(account(1, { extra: { codex_5h_used_percent: 5, codex_5h_reset_at: '2026-11-24T03:00:00Z' } }), '5h', now)).toBeNull()
    const claude = account(2, { platform: 'anthropic', extra: { session_window_utilization: 0.35, passive_usage_7d_utilization: 0, passive_usage_7d_reset: now / 1000 + 100 } })
    expect(snapshotUsagePercent(claude, '5h', now)).toBe(35)
    expect(snapshotUsagePercent(claude, '7d', now)).toBe(0)
    expect(snapshotUsagePercent(claude, '7d', now + 101000)).toBeNull()
  })

  it('倍率使用有效快照和上游时区，过期后显示缺失', () => {
    const value = account(1, { type: 'apikey', extra: { upstream_billing_probe: {
      status: 'ok', received_at: '2026-11-24T03:00:00Z', fresh_until: '2026-11-24T06:00:00Z',
      data: { billing_scope: 'token', resolved_rate_multiplier: 2, peak_rate_enabled: true, peak_rate_multiplier: 1.5, peak_start: '11:00', peak_end: '13:00', timezone: 'Asia/Shanghai' }
    } } } as unknown as Partial<AccountListItem>)
    expect(snapshotBillingRate(value, Date.parse('2026-11-24T04:00:00Z'))).toBe(3)
    expect(snapshotBillingRate(value, Date.parse('2026-11-24T05:30:00Z'))).toBe(2)
    expect(snapshotBillingRate(value, Date.parse('2026-11-24T06:00:01Z'))).toBeNull()
  })

  it('导入只接受同一管理员的终态归档', () => {
    const archive = createModelTestArchive(42, [job(), job({ id: 'active', status: 'running' })])
    expect(archive.results).toHaveLength(1)
    expect(parseModelTestArchive(JSON.stringify(archive), 42)).toHaveLength(1)
    expect(() => parseModelTestArchive(JSON.stringify(archive), 43)).toThrow('INVALID_ARCHIVE')
    expect(() => parseModelTestArchive(JSON.stringify([job()]), 42)).toThrow('INVALID_ARCHIVE')
    expect(() => parseModelTestArchive(JSON.stringify({ ...archive, results: [job({ status: 'running' })] }), 42)).toThrow('INVALID_ARCHIVE')
  })

  it('大归档按 UTF-8 字节分批，保持记录完整并限制每批请求大小', () => {
    const records = Array.from({ length: 5 }, (_, index) => job({ id: String(index), response_text: '测试回答'.repeat(100) }))
    const batches = splitModelTestImport(records, 3000)
    expect(batches.length).toBeGreaterThan(1)
    expect(batches.flat()).toEqual(records)
    for (const results of batches) expect(new TextEncoder().encode(JSON.stringify({ results })).length).toBeLessThanOrEqual(3000)
  })

  it('两 MiB 正文即使 JSON 转义膨胀，也能完整分批导入', () => {
    const response = '\u0001'.repeat(MODEL_TEST_MAX_RESPONSE_BYTES)
    const records = [job({ id: 'large-1', response_text: response }), job({ id: 'large-2', response_text: response })]
    const batches = splitModelTestImport(records)
    expect(batches).toHaveLength(2)
    expect(batches.flat()).toEqual(records)
    for (const results of batches) {
      const bytes = new TextEncoder().encode(JSON.stringify({ results })).length
      expect(bytes).toBeGreaterThan(8 * 1024 * 1024)
      expect(bytes).toBeLessThanOrEqual(MODEL_TEST_IMPORT_MAX_BYTES)
    }
    expect(parseModelTestArchive(JSON.stringify(createModelTestArchive(42, records)), 42)).toEqual(records)
  })

  it('按正文实际 UTF-8 字节拒绝超过两 MiB 的导入，边界以内保持完整', () => {
    const response = '答'.repeat(Math.floor(MODEL_TEST_MAX_RESPONSE_BYTES / 3))
    const archive = createModelTestArchive(42, [job({ response_text: response })])
    expect(parseModelTestArchive(JSON.stringify(archive), 42)[0].response_text).toBe(response)
    archive.results[0].response_text += '答'
    expect(() => parseModelTestArchive(JSON.stringify(archive), 42)).toThrow('INVALID_ARCHIVE')
  })

  it('归档兼容旧结果，并保留新结果的预设与参考答案快照', () => {
    const records = [job(), job({ id: 'new', preset_key: 'math-v2', expected_answer: '21', reasoning_effort: 'ultra' })]
    const restored = parseModelTestArchive(JSON.stringify(createModelTestArchive(42, records)), 42)
    expect(restored).toEqual(records)
    expect(restored[0].expected_answer).toBeUndefined()
    expect(restored[1].expected_answer).toBe('21')
    expect(restored[1].reasoning_effort).toBe('ultra')
  })

  it.each([
    { preset_key: 'custom' }, { preset_key: 'a'.repeat(65) }, { preset_key: '<script>' }, { preset_key: 'math\n' },
    { expected_answer: '答\u0000案' },
    { preset_key: 12 }, { expected_answer: null }, { expected_answer: 9 }, { expected_answer: '答'.repeat(1366) }
  ])('拒绝格式或长度无效的预设快照 %j', fields => {
    const archive = createModelTestArchive(42, [job(fields as Partial<ModelTestJob>)])
    expect(() => parseModelTestArchive(JSON.stringify(archive), 42)).toThrow('INVALID_ARCHIVE')
  })
})

describe('账号模型测试套餐筛选', () => {
  const filters = { search: '', platform: '', type: '', status: '', plan: '' }
  const accounts = [
    account(1, { credentials: { plan_type: ' PLUS ' }, parent_plan_type: 'pro' }),
    account(2, { credentials: { plan_type: 'pro' } }),
    account(3, { credentials: { plan_type: 'chatgptpro' } }),
    account(4, { credentials: { plan_type: 'prolite' } }),
    account(5, { credentials: { plan_type: 'promax' } }),
    account(6, { platform: 'antigravity', credentials: { plan_type: 'Pro' } }),
    account(7, { credentials: { plan_type: 42 }, parent_plan_type: 'promax', extra: { subscription_tier: 'plus' } }),
    account(8, { credentials: { plan_type: '  ' }, parent_plan_type: ' ', extra: { subscription_tier: 'plus' } }),
    account(9)
  ]

  function optionValue(label: string) {
    const matches = modelTestPlanOptions(accounts).filter(option => option.label === label)
    expect(matches).toHaveLength(1)
    return matches[0].value
  }

  it.each([
    { label: 'Plus', ids: [1, 8] },
    { label: 'Pro 100', ids: [4] },
    { label: 'Pro 200', ids: [2, 3] },
    { label: 'Pro 500', ids: [5, 7] }
  ])('选择 $label 时使用卡片所示档位，且不会混入其他平台的 Pro', ({ label, ids }) => {
    const matches = filterAndSortTestAccounts(accounts, new Map(), { ...filters, plan: optionValue(label) })
    expect(matches.map(item => item.id)).toEqual(ids)
    expect(matches.map(modelTestPlanLabel)).toEqual(ids.map(() => label))
  })

  it.each([
    { search: '200Pro', ids: [2, 3] },
    { search: 'Pro 200', ids: [2, 3] },
    { search: '500Pro', ids: [5, 7] },
    { search: 'PLUS', ids: [1, 8] }
  ])('用展示名或用户输入别名 $search 搜索套餐', ({ search, ids }) => {
    expect(filterAndSortTestAccounts(accounts, new Map(), { ...filters, search }).map(item => item.id)).toEqual(ids)
  })

  it('无套餐账号在未选套餐时保留，不会误判为某个 OpenAI 套餐', () => {
    const withoutPlan = account(9)
    expect(modelTestPlanLabel(withoutPlan)).toBe('')
    expect(filterAndSortTestAccounts([withoutPlan], new Map(), filters)).toEqual([withoutPlan])
    expect(modelTestPlanLabel(accounts[5])).not.toBe('Pro 200')
  })

  it('跨原始分页组合账号名、平台、接入类型、状态和套餐，按最近测试结果排序', () => {
    const candidates = Array.from({ length: MODEL_TEST_PAGE_SIZE }, (_, i) => account(i + 1))
    const target = { name: 'West Pool', credentials: { plan_type: 'pro' } }
    candidates.push(
      account(41, target),
      account(42, { ...target, status: 'inactive' }),
      account(43, { ...target, type: 'apikey' }),
      account(44, { ...target, platform: 'antigravity' }),
      account(45, { ...target, credentials: { plan_type: 'promax' } }),
      account(46, { ...target, name: 'East Pool' }),
      account(47, target)
    )
    const matches = filterAndSortTestAccounts(candidates, latestModelTests([job({ account_id: 47 })]), {
      plan: optionValue('Pro 200'), search: 'west', platform: 'openai', type: 'oauth', status: 'active'
    })
    expect(matches.slice(0, MODEL_TEST_PAGE_SIZE).map(item => item.id)).toEqual([47, 41])
  })
})

describe('模型回答隔离预览', () => {
  it('完整 HTML 保留 head 内 CSS 动画，CSP 先于样式生效', () => {
    const html = buildModelTestPreview('<!doctype html><html><head><style>@keyframes wheel { to { transform: rotate(360deg) } } .wheel { animation: wheel 1s linear infinite }</style></head><body><svg viewBox="0 0 100 100"><circle class="wheel" cx="50" cy="50" r="20" /></svg></body></html>')
    expect(html).toContain('@keyframes wheel')
    expect(html).toContain('animation: wheel')
    expect(html!.indexOf('Content-Security-Policy')).toBeLessThan(html!.indexOf('@keyframes'))
    expect(html).toContain(MODEL_TEST_PREVIEW_CSP)
  })

  it('删除脚本、导航、外部资源、事件处理、foreignObject 与危险 SMIL 目标', () => {
    const html = buildModelTestPreview('<meta http-equiv="refresh" content="0;url=https://evil.test"><script>alert(1)</script><form action="https://evil.test"><input></form><svg onload="alert(1)"><foreignObject><iframe src="https://evil.test"></iframe></foreignObject><image href="https://evil.test/img"/><a href="https://evil.test"><circle r="10" /></a><use href="https://evil.test/a.svg#x"/><animate attributeName="href" values="https://evil.test"/><circle r="10"/></svg>')
    expect(html).not.toMatch(/<script|<form|<input|<iframe|<foreignObject|<image|<a\s|onload=|http-equiv="refresh"/i)
    expect(html).not.toContain('https://evil.test')
    expect(html).not.toContain('attributeName="href"')
  })

  it('保留本地 SVG 引用和安全动画，外部 CSS 请求由 CSP 阻断', () => {
    const html = buildModelTestPreview('<svg><defs><path id="wheel" d="M0 0L10 10"/></defs><use href="#wheel"/><circle r="10"><animate attributeName="r" from="1" to="10" dur="2s" repeatCount="indefinite"/></circle></svg>')
    expect(html).toContain('href="#wheel"')
    expect(html).toContain('<animate')
    expect(html).toContain("default-src 'none'")
    expect(html).toContain("form-action 'none'")
  })

  it.each(['普通文字', '<svg></svg>', '<html><body>无法绘制</body></html>'])('无有效图形时保留源码入口，不创建预览：%s', text => {
    expect(buildModelTestPreview(text)).toBeNull()
  })
})
