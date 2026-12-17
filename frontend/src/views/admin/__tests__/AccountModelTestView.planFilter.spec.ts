import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import AccountModelTestView from '../AccountModelTestView.vue'
import { accountModelTestAPI } from '@/api/admin/accountModelTest'
import type { ModelTestJob, ModelTestPreset } from '@/api/admin/accountModelTest'
import Select from '@/components/common/Select.vue'
import { MODEL_TEST_REASONING } from '@/utils/accountModelTest'

const { listAccounts } = vi.hoisted(() => ({ listAccounts: vi.fn() }))
vi.mock('@/api/admin/accounts', () => ({ list: listAccounts, default: { list: listAccounts } }))
vi.mock('@/api/admin/accountModelTest', () => ({
  accountModelTestAPI: {
    cancelJob: vi.fn(),
    createJob: vi.fn(),
    listPresets: vi.fn().mockResolvedValue([]),
    listJobs: vi.fn().mockResolvedValue([]),
    getResults: vi.fn().mockResolvedValue({ results: [], cleared_at: null })
  }
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

beforeEach(() => {
  localStorage.clear()
  vi.clearAllMocks()
})

it('从第二页按套餐筛选后返回第一页，卡片与选择框显示同一档位，清除后恢复全部账号', async () => {
  const items = Array.from({ length: 35 }, (_, i) => ({
    id: i + 1, name: `Account ${i + 1}`, platform: 'openai', type: 'oauth', status: 'active',
    credentials: { plan_type: i < 5 ? 'plus' : 'promax' }
  }))
  listAccounts.mockResolvedValue({ items, total: items.length, page: 1, pages: 1, page_size: 100 })
  const wrapper = mount(AccountModelTestView, { global: { stubs: {
    AppLayout: { template: '<main><slot /></main>' }, Icon: true, ModelTestControls: true, ConfirmDialog: true
  } } })

  try {
    await flushPromises()
    await wrapper.get('button[aria-label="pagination.next"]').trigger('click')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('5')

    const filter = wrapper.get<HTMLSelectElement>('select[aria-label="admin.accountModelTest.plan"]')
    const pro500 = Array.from(filter.element.options).find(option => option.text === 'Pro 500')
    expect(pro500).toBeDefined()
    await filter.setValue(pro500!.value)
    expect(wrapper.get('article').attributes('data-account-id')).toBe('6')
    expect(wrapper.get('article').text()).toContain('Pro 500')
    expect(wrapper.findAll('article')).toHaveLength(4)
    expect(Array.from(filter.element.options, option => option.text)).toContain('Plus')

    await filter.setValue('')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('1')
    expect(wrapper.get('article').text()).toContain('Plus')
    expect(listAccounts).toHaveBeenCalledTimes(1)
  } finally {
    wrapper.unmount()
  }
})

function mountList() {
  return mount(AccountModelTestView, { global: { stubs: {
    AppLayout: { template: '<main><slot /></main>' }, Icon: true, ConfirmDialog: true
  } } })
}

function mockAccounts(count: number) {
  const items = Array.from({ length: count }, (_, i) => ({
    id: i + 1, name: 'Account ' + (i + 1), platform: 'openai', type: 'oauth', status: 'active',
    credentials: { allowed_models: ['account-text', 'gpt-image-1', 'my-*'] },
    expires_at: i === 1 ? Math.floor(Date.now() / 1000) - 60 : i === 2 ? Math.floor(Date.now() / 1000) + 86400 : null,
    extra: { codex_7d_used_percent: i * 5 }
  }))
  listAccounts.mockResolvedValue({ items, total: items.length, page: 1, pages: 1, page_size: 100 })
}

it('默认展示四个账号，页容量只在底部，切换回首页且独立记忆，单页仍可调整', async () => {
  mockAccounts(13)
  let wrapper = mountList()
  try {
    await flushPromises()
    expect(wrapper.findAll('article')).toHaveLength(4)
    expect(wrapper.findAll('[aria-label="pagination.perPage"]')).toHaveLength(1)
    const selector = wrapper.get('footer select')
    expect(selector.findAll('option').map(option => option.attributes('value'))).toEqual(['4', '8', '12', '16', '24', '50'])
    await wrapper.get('[aria-label="pagination.next"]').trigger('click')
    await selector.setValue('8')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('1')
    expect(wrapper.findAll('article')).toHaveLength(8)
    await wrapper.get('[aria-label="pagination.next"]').trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(5)
    await selector.setValue('16')
    expect(wrapper.findAll('article')).toHaveLength(13)
    expect(wrapper.get('footer select').isVisible()).toBe(true)
    wrapper.unmount()
    wrapper = mountList()
    await flushPromises()
    expect(wrapper.get<HTMLSelectElement>('footer select').element.value).toBe('16')
    expect(wrapper.findAll('article')).toHaveLength(13)
  } finally { wrapper.unmount() }
})

it('到期与用量在分页前排序筛选，已过期禁测，仍可取消在途测试', async () => {
  mockAccounts(9)
  const active = { account_id: 2, status: 'running', prompt_key: 'custom', prompt: '题面', id: 'active', created_at: new Date().toISOString(), response_text: '', model_id: 'text' } as ModelTestJob
  const wrapper = mountList()
  try {
    await flushPromises()
    const sort = wrapper.get('[aria-label="admin.accountModelTest.sort"]')
    await sort.setValue('usage')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('9')
    await sort.setValue('expiry')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('2')
    const scopes = wrapper.findAll('button.scope')
    await scopes[1].trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect(wrapper.get('article').attributes('data-account-id')).toBe('3')
    await scopes[2].trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect(wrapper.get('article button').attributes('disabled')).toBeDefined()
    expect(wrapper.get('article button').text()).toContain('expired')
    vi.mocked(accountModelTestAPI.listJobs).mockResolvedValueOnce([active])
    vi.mocked(accountModelTestAPI.cancelJob).mockResolvedValueOnce({ ...active, status: 'cancelled' })
    await wrapper.get('[aria-label="admin.accountModelTest.refresh"]').trigger('click')
    await flushPromises()
    const cancel = wrapper.findAll('article button').find(el => el.text().includes('accountModelTest.cancel'))!
    expect(cancel.attributes('disabled')).toBeUndefined()
    await cancel.trigger('click')
    await flushPromises()
    expect(accountModelTestAPI.cancelJob).toHaveBeenCalledWith('active')
    expect(accountModelTestAPI.createJob).not.toHaveBeenCalled()
  } finally { wrapper.unmount() }
})

it('账号管理的付费订阅日期在卡片、筛选和排序中一致，只有系统账户过期才禁测', async () => {
  const clock = vi.spyOn(Date, 'now').mockReturnValue(new Date(2026, 11, 17, 10).getTime())
  const localDate = (date: string) => new Date(`${date}T11:00:00`).toISOString()
  const base = { name: 'Account', platform: 'openai', type: 'oauth', status: 'active', expires_at: null }
  const paid = (date: string) => ({ plan_type: 'promax', subscription_expires_at: localDate(date), expires_at: 1 })
  const items = [
    { ...base, id: 64, credentials: paid('2027-01-16') },
    { ...base, id: 68, parent_plan_type: 'promax', parent_subscription_expires_at: localDate('2027-01-01') },
    { ...base, id: 69, credentials: { ...paid('2026-12-10'), plan_type: 'free' } },
    { ...base, id: 70, credentials: paid('2026-12-16'), expires_at: Date.parse(localDate('2026-12-22')) / 1000 },
    { ...base, id: 71, credentials: paid('2026-12-19') },
    { ...base, id: 72, credentials: paid('2026-12-28'), expires_at: Date.parse(localDate('2026-12-15')) / 1000 }
  ]
  listAccounts.mockResolvedValue({ items, total: items.length, page: 1, pages: 1, page_size: 100 })
  const preset = { preset_key: 'math', name: '计算', model_id: 'text-model', prompt_key: 'candy', model_options: [], reasoning_options: ['high'], reasoning_effort: 'high', prompt: '题目', is_default: true } as ModelTestPreset
  vi.mocked(accountModelTestAPI.listPresets).mockResolvedValueOnce([preset])
  const wrapper = mountList()
  try {
    await flushPromises()
    const card = (id: number) => wrapper.get(`article[data-account-id="${id}"]`)
    expect(card(64).get('.expiry').text()).toContain('subscriptionExpiry')
    expect(card(64).text()).toContain('2027-01-16')
    expect(card(64).text()).not.toContain('notSet')
    expect(card(68).text()).toContain('2027-01-01')
    expect(card(69).text()).not.toContain('expired')
    expect(card(70).findAll('.expiry')).toHaveLength(2)
    expect(card(70).text()).toContain('2026-12-22 11:00')
    await wrapper.get('[aria-label="admin.accountModelTest.sort"]').setValue('expiry')
    const ids = () => wrapper.findAll('article').map(row => row.attributes('data-account-id'))
    expect(ids()).toEqual(['72', '70', '71', '68'])
    const scopes = wrapper.findAll('button.scope')
    await scopes[1].trigger('click')
    expect(ids()).toEqual(['71'])
    await scopes[2].trigger('click')
    expect(ids()).toEqual(['72', '70'])
    expect(card(72).get('button').attributes('disabled')).toBeDefined()
    expect(card(70).get('button').attributes('disabled')).toBeUndefined()
    vi.mocked(accountModelTestAPI.createJob).mockResolvedValueOnce({ ...preset, id: 'new', account_id: 70, status: 'queued', created_at: localDate('2026-12-17') } as unknown as ModelTestJob)
    await card(70).get('button').trigger('click')
    await flushPromises()
    expect(accountModelTestAPI.createJob).toHaveBeenCalledWith(expect.objectContaining({ account_id: 70 }))
  } finally {
    wrapper.unmount()
    clock.mockRestore()
  }
})

it('切换结果标签不更改草稿，同账号不同题的答案取各自快照，新任务使用当前配置', async () => {
  mockAccounts(1)
  const preset = { preset_key: 'math', name: '计算', model_id: 'text-model', prompt_key: 'candy', model_options: [], reasoning_options: ['high'], reasoning_effort: 'high', prompt: '配置题面', expected_answer: '配置答案', is_default: true } as ModelTestPreset
  const other = { ...preset, name: '另一题', preset_key: 'second', model_id: 'other-model', is_default: false }
  vi.mocked(accountModelTestAPI.listPresets).mockResolvedValueOnce([preset, other])
  const job = { ...preset, account_id: 1, id: 'first', prompt: '历史题面', expected_answer: '历史答案', created_at: '2026-11-10T01:00:00Z', response_text: '第一次', status: 'success', persisted: true } as unknown as ModelTestJob
  const next = { ...job, id: 'second', preset_key: 'second', expected_answer: '历史答案二', response_text: '第二次', created_at: '2026-11-10T01:01:00Z' }
  vi.mocked(accountModelTestAPI.getResults).mockResolvedValueOnce({ results: [next], cleared_at: null })
  vi.mocked(accountModelTestAPI.listJobs).mockResolvedValueOnce([next, job])
  vi.mocked(accountModelTestAPI.createJob).mockResolvedValueOnce({ ...job, id: 'third', created_at: new Date().toISOString(), status: 'queued', response_text: '' })
  const wrapper = mountList()
  try {
    await flushPromises()
    expect(wrapper.get('article').text()).toContain('第二次')
    const models = wrapper.getComponent(Select).props('options').map(option => option.value)
    expect(models).toEqual(expect.arrayContaining(['text-model', 'other-model', 'account-text', 'gpt-5.5']))
    expect(models).not.toContain('gpt-image-1')
    expect(models).not.toContain('my-*')
    expect(new Set(wrapper.findAll('#model-test-reasoning option').map(el => el.attributes('value')))).toEqual(new Set(MODEL_TEST_REASONING))
    await wrapper.get('#model-test-reasoning').setValue('medium')
    const topics = wrapper.findAll('button.topic')
    await topics[1].trigger('click')
    expect(wrapper.get('article').text()).toContain('第一次')
    expect(wrapper.get('article').text()).toContain('历史答案')
    expect(wrapper.get('article').text()).not.toContain('配置答案')
    await topics[2].trigger('click')
    expect(wrapper.get('article').text()).toContain('历史答案二')
    expect(wrapper.get<HTMLSelectElement>('#model-test-preset').element.value).toBe('math')
    expect(wrapper.get<HTMLSelectElement>('#model-test-reasoning').element.value).toBe('medium')
    expect(accountModelTestAPI.createJob).not.toHaveBeenCalled()
    await wrapper.get('article button[title="计算"]').trigger('click')
    await flushPromises()
    expect(accountModelTestAPI.createJob).toHaveBeenCalledWith({ account_id: 1, preset_key: 'math', prompt_key: 'candy', model_id: 'text-model', reasoning_effort: 'medium', prompt: '配置题面', expected_answer: '配置答案' })
    expect(topics[0].attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('article').text()).toContain('queued')
  } finally { wrapper.unmount() }
})
