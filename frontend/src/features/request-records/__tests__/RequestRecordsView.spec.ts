import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import RequestRecordsView from '../RequestContentListView.vue'
import { listFixture, recordFixture } from './fixtures'

const mocks = vi.hoisted(() => ({ list: vi.fn(), config: vi.fn(), filters: vi.fn(), detail: vi.fn(), contents: vi.fn() }))
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: mocks }))
vi.mock('@/api/admin/requestTurns', () => ({ requestTurnsAPI: {} }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' }, t: (key: string) => key }) }))
const route = reactive({ params: {} as { id?: string } })
vi.mock('vue-router', () => ({ useRoute: () => route }))
const wrappers: Array<{ unmount: () => void }> = []
function mountView() {
  const wrapper = mount(RequestRecordsView, { props: { active: true, turns: false }, global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' }, Icon: true,
    Select: { props: ['modelValue', 'options', 'ariaLabel'], emits: ['update:modelValue'], template: '<select :aria-label="ariaLabel" :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="item in options" :value="item.value">{{ item.label }}</option></select>' },
    RouterLink: { props: ['to'], template: '<a><slot /></a>' }, RouterView: true,
    RequestRecordSettingsDialog: true, RequestRecordRetentionDialog: true,
  } } })
  wrappers.push(wrapper)
  return wrapper
}
beforeEach(() => {
  Object.values(mocks).forEach(mock => mock.mockReset())
  route.params = {}
  mocks.list.mockImplementation(query => Promise.resolve(listFixture({ page: query.page, total: 200, total_pages: Math.ceil(200 / query.page_size) })))
  mocks.config.mockResolvedValue({ version: 1, enabled: false, retention_days: 30 })
  mocks.filters.mockResolvedValue({ users: [{ id: '7', name: '测试用户' }], models: ['gpt-6-astra'] })
})
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })

describe('内容记录列表交互', () => {
  it('列表只加载输入预览，不加载详情正文，筛选栏只保留图标刷新按钮', async () => {
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('仅供列表显示的输入')
    expect(mocks.detail).not.toHaveBeenCalled()
    expect(mocks.contents).not.toHaveBeenCalled()
    expect(wrapper.findAll('.filter-toolbar button')).toHaveLength(1)
    expect(wrapper.get('.filter-toolbar button').attributes('aria-label')).toBe('requestRecords.refresh')
    expect(wrapper.get('.filter-toolbar button').text()).toBe('')
    expect(wrapper.findAll('[data-period]').map(item => item.attributes('data-period'))).toEqual(['today', '7', '30', 'all'])
    expect(wrapper.findAll('.page-size option').map(item => item.attributes('value'))).toEqual(['10', '20', '50', '100'])
  })

  it('分页刷新保留当前页码，筛选和每页数量自动触发查询并回到第一页', async () => {
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('[aria-label="requestRecords.next"]').trigger('click'); await flushPromises()
    await wrapper.get('[aria-label="requestRecords.refresh"]').trigger('click'); await flushPromises()
    expect(mocks.list.mock.lastCall?.[0]).toMatchObject({ page: 2, snapshot: undefined })
    await wrapper.get('select[aria-label="requestRecords.user"]').setValue('7'); await flushPromises()
    expect(mocks.list.mock.lastCall?.[0]).toMatchObject({ user_id: '7', page: 1, snapshot: undefined })
    await wrapper.get('.page-size').setValue('100'); await flushPromises()
    expect(mocks.list.mock.lastCall?.[0].page_size).toBe(100)
    await wrapper.get('[data-period="all"]').trigger('click'); await flushPromises()
    expect(mocks.list.mock.lastCall?.[0].started_after).toBeUndefined()
  })

  it('空输入区分工具续轮和原因未知的旧记录，有实际输入时优先展示输入', async () => {
    mocks.list.mockResolvedValue(listFixture({ items: [
      recordFixture({ id: 'tool', input_preview: '', metadata: { input_state: 'tool_continuation' } }),
      recordFixture({ id: 'legacy', input_preview: '', metadata: {} }),
      recordFixture({ id: 'text', input_preview: '优先展示保存的文本', metadata: { input_state: 'tool_continuation' } }),
    ] }))
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.get('[data-record-id="tool"] .input-preview p').text()).toBe('requestRecords.inputStates.tool_continuation.message')
    expect(wrapper.get('[data-record-id="legacy"] .input-preview p').text()).toBe('requestRecords.noInput')
    expect(wrapper.get('[data-record-id="text"] .input-preview p').text()).toBe('优先展示保存的文本')
  })

  it('中文组合输入期间不查询，结束防抖；回车会立即提交且不重复查询', async () => {
    vi.useFakeTimers()
    const wrapper = mountView(); await flushPromises()
    const input = wrapper.get('input[type="search"]')
    const initialCalls = mocks.list.mock.calls.length
    await input.trigger('compositionstart')
    await input.setValue('中文')
    await vi.advanceTimersByTimeAsync(300)
    expect(mocks.list).toHaveBeenCalledTimes(initialCalls)
    await input.trigger('compositionend')
    await vi.advanceTimersByTimeAsync(249)
    expect(mocks.list).toHaveBeenCalledTimes(initialCalls)
    await vi.advanceTimersByTimeAsync(1); await flushPromises()
    expect(mocks.list.mock.lastCall?.[0].search).toBe('中文')
    await input.setValue('立即搜索')
    await input.trigger('keydown', { key: 'Enter' }); await flushPromises()
    expect(mocks.list.mock.lastCall?.[0].search).toBe('立即搜索')
    const calls = mocks.list.mock.calls.length
    await vi.advanceTimersByTimeAsync(300)
    expect(mocks.list).toHaveBeenCalledTimes(calls)
  })
})
