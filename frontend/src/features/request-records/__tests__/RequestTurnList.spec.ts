import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import RequestRecordsView from '../RequestRecordsView.vue'
import { listFixture, statsFixture, turnFixture, turnListFixture } from './fixtures'

const mocks = vi.hoisted(() => ({ turns: vi.fn(), records: vi.fn(), filters: vi.fn(), stats: vi.fn() }))
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: { list: mocks.records, filters: mocks.filters, stats: mocks.stats } }))
vi.mock('@/api/admin/requestTurns', () => ({ requestTurnsAPI: { list: mocks.turns, filters: mocks.filters } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' }, t: (key: string) => key }) }))
const route = reactive({ name: 'AdminRequestRecords', params: {} as { id?: string; turnId?: string } })
vi.mock('vue-router', () => ({ useRoute: () => route }))
const wrappers: Array<{ unmount: () => void }> = []
function mountView() {
  const wrapper = mount(RequestRecordsView, { global: { stubs: {
    Icon: true, Select: { props: ['modelValue', 'options', 'ariaLabel'], emits: ['update:modelValue'], template: '<select :aria-label="ariaLabel" :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="item in options" :value="item.value">{{ item.label }}</option></select>' },
    RouterLink: { props: ['to'], template: '<a><slot /></a>' }, RouterView: true, RequestRecordRetentionDialog: true,
  } } })
  wrappers.push(wrapper); return wrapper
}
beforeEach(() => {
  Object.values(mocks).forEach(mock => mock.mockReset()); route.name = 'AdminRequestRecords'; route.params = {}
  mocks.turns.mockImplementation(query => Promise.resolve(turnListFixture({ page: query.page })))
  mocks.records.mockImplementation(query => Promise.resolve(listFixture({ page: query.page, total: 200, total_pages: 10 })))
  mocks.filters.mockResolvedValue({ users: [{ id: '7', name: '用户7' }], models: [] })
  mocks.stats.mockResolvedValue(statsFixture())
})
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })

describe('提问与未关联调用入口', () => {
  it('两个标签共用归组统计，统计失败不阻塞列表，进入详情后停止刷新', async () => {
    vi.useFakeTimers()
    mocks.stats.mockRejectedValueOnce(new Error('stats unavailable'))
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.backlog.unavailable')
    expect(wrapper.find('[data-turn-id]').exists()).toBe(true)
    await wrapper.get('[data-tab="unlinked"]').trigger('click'); await flushPromises()
    expect(wrapper.find('[data-record-id]').exists()).toBe(true)
    expect(mocks.stats).toHaveBeenCalledOnce()
    route.name = 'AdminRequestRecordDetail'; await nextTick()
    expect(wrapper.text()).not.toContain('requestRecords.backlog.unavailable')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.stats).toHaveBeenCalledOnce()
    route.name = 'AdminRequestRecords'; await nextTick(); await flushPromises()
    expect(mocks.stats).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).not.toContain('requestRecords.backlog.unavailable')
  })
  it('默认仅请求提问，筛选条只有刷新，列使用用户和 API Key', async () => {
    const wrapper = mountView(); await flushPromises()
    const list = wrapper.get('[data-list="turns"]')
    expect(mocks.turns).toHaveBeenCalledOnce(); expect(mocks.records).not.toHaveBeenCalled()
    expect(list.findAll('.filter-toolbar button')).toHaveLength(1)
    expect(list.get('[data-turn-id]').text()).toContain('测试 Key')
    expect(list.get('input[type="search"]').attributes('placeholder')).toBe('requestRecords.turnSearch')
    expect(wrapper.text()).not.toContain('requestRecords.settings')
  })
  it('两入口页码和筛选独立保留，未关联固定过滤且可选三个历史范围', async () => {
    const wrapper = mountView(); await flushPromises()
    const turns = wrapper.get('[data-list="turns"]')
    await turns.get('[aria-label="requestRecords.next"]').trigger('click'); await flushPromises()
    await wrapper.get('[data-tab="unlinked"]').trigger('click'); await flushPromises()
    const records = wrapper.get('[data-list="unlinked"]')
    expect(mocks.records.mock.lastCall?.[0]).toMatchObject({ association: 'unlinked', history: 'all', page: 1 })
    await records.get('select[aria-label="requestRecords.historyLabel"]').setValue('historical'); await flushPromises()
    expect(mocks.records.mock.lastCall?.[0]).toMatchObject({ history: 'historical', page: 1 })
    await records.get('[aria-label="requestRecords.next"]').trigger('click'); await flushPromises()
    await wrapper.get('[data-tab="turns"]').trigger('click'); await flushPromises()
    expect(mocks.turns.mock.lastCall?.[0]).toMatchObject({ page: 2, snapshot: 'turn-snapshot' })
    await wrapper.get('[data-tab="unlinked"]').trigger('click'); await flushPromises()
    expect(mocks.records.mock.lastCall?.[0]).toMatchObject({ history: 'historical', page: 2, snapshot: 'snapshot-one' })
    expect(records.findAll('select[aria-label="requestRecords.historyLabel"] option')).toHaveLength(3)
  })
  it('进入 turnId 路由暂停列表并清除预览，返回延续原页', async () => {
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('[data-list="turns"] [aria-label="requestRecords.next"]').trigger('click'); await flushPromises()
    route.name = 'AdminRequestTurnDetail'; route.params = { turnId: '9007199254740999' }; await nextTick(); await flushPromises()
    expect(wrapper.find('[data-turn-id]').exists()).toBe(false)
    const count = mocks.turns.mock.calls.length
    expect(wrapper.find('router-view-stub').exists()).toBe(true)
    route.name = 'AdminRequestRecords'; route.params = {}; await nextTick(); await flushPromises()
    expect(mocks.turns.mock.calls.length).toBe(count + 1)
    expect(mocks.turns.mock.lastCall?.[0]).toMatchObject({ page: 2, snapshot: 'turn-snapshot' })
  })
  it('跨日刷新重新计算筛选起点，保持页码，翻页保持原查询边界', async () => {
    vi.useFakeTimers(); vi.setSystemTime(new Date(2026, 11, 9, 23, 59, 59))
    const wrapper = mountView(); await flushPromises()
    const start = mocks.turns.mock.lastCall?.[0].started_after
    vi.setSystemTime(new Date(2026, 11, 10, 0, 0, 2))
    await wrapper.get('[data-list="turns"] [aria-label="requestRecords.next"]').trigger('click'); await flushPromises()
    expect(mocks.turns.mock.lastCall?.[0].started_after).toBe(start)
    await wrapper.get('[data-list="turns"] [aria-label="requestRecords.refresh"]').trigger('click'); await flushPromises()
    expect(mocks.turns.mock.lastCall?.[0]).toMatchObject({ page: 2, snapshot: undefined })
    expect(mocks.turns.mock.lastCall?.[0].started_after).not.toBe(start)
  })
  it('缺少模型或推理字段不补默认值，单次完成不冒充明确最终阶段', async () => {
    mocks.turns.mockResolvedValue(turnListFixture({ items: [turnFixture({ requested_model: null, requested_reasoning_effort: null, completion_evidence: 'single_response' })] }))
    const wrapper = mountView(); await flushPromises()
    const row = wrapper.get('[data-turn-id]')
    expect(row.text()).toContain('requestRecords.unknown')
    expect(row.text()).toContain('requestRecords.singleResponse')
    expect(row.text()).not.toContain('gpt-6-astra'); expect(row.find('.effort').exists()).toBe(false)
  })
})
