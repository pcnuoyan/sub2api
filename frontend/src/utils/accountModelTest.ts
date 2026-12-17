import type { AccountListItem } from '@/types'
import type { ModelTestDraft, ModelTestJob } from '@/api/admin/accountModelTest'
import { normalizePlanType, platformPlanTypeLabel } from '@/utils/planType'

export const MODEL_TEST_PAGE_SIZES = [4, 8, 12, 16, 24, 50]
export const MODEL_TEST_PAGE_SIZE = MODEL_TEST_PAGE_SIZES[0]
export const MODEL_TEST_MAX_PROMPT_BYTES = 16384
export const MODEL_TEST_MAX_RESPONSE_BYTES = 2 * 1024 * 1024
export const MODEL_TEST_MAX_EXPECTED_ANSWER_BYTES = 4096
export const MODEL_TEST_REASONING = ['', 'none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra'] as const

export function isActiveModelTest(job: Pick<ModelTestJob, 'status'>): boolean {
  return job.status === 'queued' || job.status === 'running'
}

export function isTextTestModel(model: string): boolean {
  const id = model.trim()
  // 与服务端文本生成校验保持一致，排除目录中的图像、音视频及非生成类模型。
  if (!id || /[\s*\p{Cc}]/u.test(id) || new TextEncoder().encode(id).length > 200) return false
  return !/(?:typesafe|sora|dall[ -]?e|whisper|transcri|veo|image|imagine|video|audio|voice|tts|stt|realtime|embed|rerank|vision-only|cogview|seedance|seedream|stable-diffusion|flux|sdxl|speech|music|system-?one|^jev-latest$)/i.test(id)
}

export function compareModelTestTime(left: string, right: string): number {
  const milliseconds = Date.parse(left) - Date.parse(right)
  if (milliseconds !== 0) return milliseconds
  const remainder = (value: string) => Number((/\.(\d+)(?:Z|[+-]\d{2}:\d{2})$/i.exec(value)?.[1] ?? '').padEnd(9, '0').slice(3, 9))
  return remainder(left) - remainder(right)
}

export function latestModelTests(jobs: readonly ModelTestJob[], clearedAt: string | null = null): Map<number, ModelTestJob> {
  const latest = new Map<number, ModelTestJob>()
  for (const job of jobs) {
    const time = Date.parse(job.created_at)
    if (!Number.isFinite(time) || (clearedAt && compareModelTestTime(job.created_at, clearedAt) <= 0)) continue
    const previous = latest.get(job.account_id)
    if (!previous || compareModelTestTime(job.created_at, previous.created_at) > 0 || (job.created_at === previous.created_at && job.id === previous.id)) {
      latest.set(job.account_id, job)
    }
  }
  let completed = 0
  return new Map([...latest.entries()].sort(([, a], [, b]) => compareModelTestTime(b.created_at, a.created_at)).filter(([, job]) => isActiveModelTest(job) || ++completed <= 500))
}

// preset_key 区分同种执行协议下的不同题目，旧记录只有 prompt_key。
export function modelTestTopic(job: Pick<ModelTestDraft, 'preset_key' | 'prompt_key'>) {
  return job.preset_key || job.prompt_key
}

export function modelTestKind(question: Pick<ModelTestDraft, 'prompt_key' | 'prompt'> & { response_text?: string }) {
  if (question.prompt_key === 'pelican') return 'animation'
  if (question.prompt_key === 'candy') return 'text'
  // 仅用于选择展示方式，不改变提交的执行类型；非 SVG 回答仍可查看原文。
  if (/\bER(?:D|Diagram)?\b|E-R\s*图|实体[\s-]*关系图/i.test(question.prompt)) return 'diagram'
  if (/\bsvg\b/i.test(question.prompt) || /<svg\b/i.test(question.response_text ?? '')) {
    return /动画|\banimat(?:e|ion|ed)\b/i.test(question.prompt) || /<animate|@keyframes/i.test(question.response_text ?? '') ? 'animation' : 'svg'
  }
  return 'text'
}

export type ModelTestKind = ReturnType<typeof modelTestKind>
export type ModelTestSort = 'recent' | 'expiry' | 'usage'
export type ModelTestScope = 'all' | 'soon' | 'expired'

const DAY_MS = 86_400_000

// 系统账户的截止时间可限制新测试；credentials.expires_at 是 OAuth 凭据有效期，不能混用。
function accountExpiryAt(account: AccountListItem) {
  const at = (account.expires_at ?? 0) * 1000
  return at > 0 && Number.isFinite(new Date(at).getTime()) ? at : null
}

function subscriptionExpiryAt(account: AccountListItem) {
  // 与账号管理的套餐徽标一致：免费档不展示残留的旧订阅时间，影子账号可继承父账号订阅。
  const plan = normalizePlanType(modelTestPlanSource(account))
  if (!plan || ['free', 'basic', 'xbasic'].includes(plan)) return null
  for (const value of [account.credentials?.subscription_expires_at, account.parent_subscription_expires_at]) {
    if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}/.test(value.trim())) continue
    const at = Date.parse(value.trim())
    if (Number.isFinite(at) && at > 0) return at
  }
  return null
}

// 两个日期都存在时，分组和排序按先到期的那一项，避免掩盖较早的系统限制。
export function firstModelTestExpiryAt(account: AccountListItem) {
  const local = accountExpiryAt(account)
  const subscription = subscriptionExpiryAt(account)
  if (local === null || subscription === null) return local ?? subscription
  return Math.min(local, subscription)
}

export function modelTestExpiryState(at: number | null, now: number) {
  if (at === null) return 'unset'
  if (at <= now) return 'expired'
  return at - now <= 7 * DAY_MS ? 'soon' : 'valid'
}

function expiryDetails(at: number | null, now: number) {
  const state = modelTestExpiryState(at, now)
  if (at === null) return { state, at, days: 0 } as const
  const remaining = at - now
  const days = remaining <= 0 || (remaining < DAY_MS && new Date(at).toDateString() === new Date(now).toDateString())
    ? 0 : Math.ceil(remaining / DAY_MS)
  return { state, at, days } as const
}

export function accountExpiry(account: AccountListItem, now: number) {
  return expiryDetails(accountExpiryAt(account), now)
}

export function subscriptionExpiry(account: AccountListItem, now: number) {
  return expiryDetails(subscriptionExpiryAt(account), now)
}

export interface ModelTestAccountFilters {
  search: string
  platform: string
  type: string
  status: string
  plan: string
}

function modelTestPlanSource(account: AccountListItem): string {
  const candidates = [account.credentials?.plan_type, account.parent_plan_type, account.extra?.subscription_tier, account.credentials?.subscription_tier]
  return candidates.find((value): value is string => typeof value === 'string' && !!value.trim())?.trim() ?? ''
}

export function modelTestPlanLabel(account: AccountListItem): string {
  return platformPlanTypeLabel(account.platform, modelTestPlanSource(account))
}

// 接受「200Pro」和「Pro 200」两种输入，同时保留其他平台普通 Pro 的含义。
function modelTestPlanKey(value: string): string {
  return normalizePlanType(value).replace(/^(\d+)pro$/, 'pro$1')
}

export function modelTestPlanOptions(accounts: readonly AccountListItem[]): { value: string; label: string }[] {
  const choices = new Map<string, string>()
  for (const account of accounts) {
    const label = modelTestPlanLabel(account)
    const key = modelTestPlanKey(label)
    if (key && !choices.has(key)) choices.set(key, label)
  }
  return Array.from(choices, ([value, label]) => ({ value, label })).sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }))
}

export function filterAndSortTestAccounts(accounts: readonly AccountListItem[], latest: ReadonlyMap<number, ModelTestJob>, filters: ModelTestAccountFilters, sort: ModelTestSort = 'recent', now = Date.now()): AccountListItem[] {
  const query = filters.search.trim().toLocaleLowerCase()
  const planQuery = modelTestPlanKey(query)
  const matches = accounts.filter(account => {
    if ((filters.platform && account.platform !== filters.platform) ||
        (filters.type && account.type !== filters.type) ||
        (filters.status && account.status !== filters.status)) return false
    if (!filters.plan && !query) return true
    const raw = modelTestPlanSource(account)
    const plan = modelTestPlanKey(platformPlanTypeLabel(account.platform, raw))
    if (filters.plan && filters.plan !== plan) return false
    return !query || account.name.toLocaleLowerCase().includes(query) || String(account.id).includes(query) ||
      (!!planQuery && (plan.includes(planQuery) || normalizePlanType(raw).includes(planQuery)))
  })
  const sortValues = new Map<number, number>()
  if (sort === 'usage') {
    for (const account of matches) sortValues.set(account.id, snapshotUsagePercent(account, '7d', now) ?? -1)
  } else if (sort === 'expiry') {
    for (const account of matches) sortValues.set(account.id, firstModelTestExpiryAt(account) ?? Infinity)
  }
  return matches.sort((a, b) => {
    if (sort === 'expiry') {
      const expiry = (sortValues.get(a.id) ?? Infinity) - (sortValues.get(b.id) ?? Infinity)
      if (expiry) return expiry
    } else if (sort === 'usage') {
      const usage = (sortValues.get(b.id) ?? -1) - (sortValues.get(a.id) ?? -1)
      if (usage) return usage
    }
    const aJob = latest.get(a.id)
    const bJob = latest.get(b.id)
    return (aJob && bJob ? compareModelTestTime(bJob.created_at, aJob.created_at) : aJob ? -1 : bJob ? 1 : 0) || a.id - b.id
  })
}

export function localModelTestOptions(accounts: readonly AccountListItem[], configuredModels: readonly string[] = []): string[] {
  const configured = [...new Set(configuredModels.filter(isTextTestModel))]
  const models = new Set(configured)
  for (const account of accounts) {
    if (account.platform === 'typesafe' || account.platform === 'sora') continue
    const mapping = account.credentials?.model_mapping
    if (mapping && typeof mapping === 'object' && !Array.isArray(mapping)) {
      for (const model of Object.keys(mapping)) {
        if (isTextTestModel(model)) models.add(model)
      }
    }
    const allowed = account.credentials?.allowed_models
    if (Array.isArray(allowed)) {
      for (const model of allowed) if (typeof model === 'string' && isTextTestModel(model)) models.add(model)
    }
  }
  return [...configured, ...[...models].slice(configured.length).sort()]
}

export function snapshotUsagePercent(account: AccountListItem, window: '5h' | '7d', now: number): number | null {
  const extra = account.extra
  if (!extra) return null
  let value: unknown
  let reset: unknown
  if (account.platform === 'openai') {
    value = extra[window === '5h' ? 'codex_5h_used_percent' : 'codex_7d_used_percent']
    reset = extra[window === '5h' ? 'codex_5h_reset_at' : 'codex_7d_reset_at']
  } else if (account.platform === 'anthropic') {
    value = extra[window === '5h' ? 'session_window_utilization' : 'passive_usage_7d_utilization']
    reset = window === '5h' ? account.session_window_end : extra.passive_usage_7d_reset
    if (typeof value === 'number') value *= 100
  }
  if (typeof reset === 'string' && Number.isFinite(Date.parse(reset)) && Date.parse(reset) <= now) return null
  if (typeof reset === 'number' && Number.isFinite(reset) && reset * 1000 <= now) return null
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null
}

export function snapshotBillingRate(account: AccountListItem, now: number): number | null {
  const snapshot = account.extra?.upstream_billing_probe
  const billing = snapshot?.data
  if (account.type !== 'apikey' || !snapshot || !billing || billing.billing_scope !== 'token' || !['ok', 'failed'].includes(snapshot.status)) return null
  const received = Date.parse(snapshot.received_at ?? '')
  const next = Date.parse(snapshot.next_probe_at ?? '')
  const fresh = snapshot.fresh_until ? Date.parse(snapshot.fresh_until) : snapshot.status === 'ok' && next > received ? received + 2 * (next - received) : NaN
  if (!Number.isFinite(received) || received > now + 300_000 || !Number.isFinite(fresh) || fresh <= received || now > fresh) return null
  const base = billing.resolved_rate_multiplier
  if (typeof base !== 'number' || !Number.isFinite(base) || base < 0 || typeof billing.peak_rate_enabled !== 'boolean') return null
  if (!billing.peak_rate_enabled) return base
  const parseMinute = (text?: string): number | null => {
    const match = /^(\d{2}):(\d{2})$/.exec(text ?? '')
    return match && Number(match[1]) < 24 && Number(match[2]) < 60 ? Number(match[1]) * 60 + Number(match[2]) : null
  }
  const start = parseMinute(billing.peak_start)
  const end = parseMinute(billing.peak_end)
  const peak = billing.peak_rate_multiplier
  if (start == null || end == null || start >= end || typeof peak !== 'number' || !Number.isFinite(peak) || peak < 0 || !billing.timezone) return null
  try {
    const parts = new Intl.DateTimeFormat('en', { timeZone: billing.timezone, hourCycle: 'h23', hour: '2-digit', minute: '2-digit' }).formatToParts(now)
    const minute = Number(parts.find(part => part.type === 'hour')?.value) * 60 + Number(parts.find(part => part.type === 'minute')?.value)
    const value = minute >= start && minute < end ? base * peak : base
    return Number.isFinite(value) ? value : null
  } catch {
    return null
  }
}

export function modelTestError(error: unknown): string {
  if (error && typeof error === 'object') {
    const value = error as { message?: string; response?: { data?: { message?: string } } }
    return value.response?.data?.message || value.message || String(error)
  }
  return String(error)
}
