import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import RequestTurnDetailView from '../RequestTurnDetailView.vue'
import { contentFixture, deferred, listFixture, partFixture, turnDetailFixture, turnFixture } from './fixtures'
import type { RequestTurnDetail, TurnSourceContent } from '@/api/admin/requestTurns'

const mocks = vi.hoisted(() => ({ detail: vi.fn(), contents: vi.fn(), candidates: vi.fn(), calls: vi.fn(), retention: vi.fn(), delete: vi.fn(), push: vi.fn() }))
vi.mock('@/api/admin/requestTurns', () => ({ requestTurnsAPI: mocks }))
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: {} }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' }, t: (key: string) => key }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn().mockResolvedValue(true) }) }))
const route = reactive({ params: { turnId: '9007199254740999' } })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: mocks.push }) }))
const wrappers: Array<{ unmount: () => void }> = []
function mountView() {
  const wrapper = mount(RequestTurnDetailView, { global: { stubs: {
    Icon: true, RouterLink: { props: ['to'], template: '<a><slot /></a>' },
    BaseDialog: { props: ['show'], template: '<div v-if="show" data-dialog><slot /><slot name="footer" /></div>' },
  } } })
  wrappers.push(wrapper); return wrapper
}
beforeEach(() => {
  Object.values(mocks).forEach(mock => mock.mockReset()); route.params.turnId = '9007199254740999'
  mocks.detail.mockResolvedValue(turnDetailFixture())
  mocks.calls.mockResolvedValue(listFixture())
})
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })

describe('提问详情正文和调用', () => {
  it('输入与明确最终回复直接显示，调用只有展开后才请求', async () => {
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('你好😀'); expect(wrapper.get('[data-final-output]').text()).toContain('明确最终回答')
    expect(mocks.calls).not.toHaveBeenCalled(); expect(mocks.contents).not.toHaveBeenCalled()
    const disclosure = wrapper.get('details')
    ;(disclosure.element as HTMLDetailsElement).open = true
    await disclosure.trigger('toggle'); await flushPromises()
    expect(mocks.calls).toHaveBeenCalledWith('9007199254740999', 1, 20, expect.any(AbortSignal))
    expect(disclosure.text()).toContain('request-one')
    ;(disclosure.element as HTMLDetailsElement).open = false
    await disclosure.trigger('toggle'); await flushPromises()
    expect(disclosure.text()).not.toContain('request-one')
  })
  it('未确认回复单独展示，并保留没有确认最终回复的提示', async () => {
    const value = turnDetailFixture(); value.unconfirmed_output = value.final_output; value.final_output = null
    mocks.detail.mockResolvedValue(value)
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.find('[data-final-output]').exists()).toBe(false)
    expect(wrapper.get('[data-no-final]').text()).toContain('requestRecords.noConfirmedFinal')
    expect(wrapper.get('[data-unconfirmed-output]').text()).toContain('requestRecords.unconfirmedOutput')
  })
  it('正文版本冲突立即清除旧内容并重读详情，不拼接不同来源', async () => {
    const value = turnDetailFixture(); value.final_output!.page.has_more = true; value.final_output!.page.next_cursor = 'version-3-more'
    mocks.detail.mockResolvedValueOnce(value)
    const newDetail = deferred<RequestTurnDetail>(); mocks.detail.mockReturnValueOnce(newDetail.promise)
    mocks.contents.mockRejectedValue({ status: 409, reason: 'CONTENT_SOURCE_CHANGED' })
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('[data-final-output] .btn').trigger('click'); await flushPromises()
    expect(mocks.contents).toHaveBeenCalledWith('9007199254740999', 'output', '13', 'version-3-more', expect.any(AbortSignal), 3)
    expect(wrapper.text()).not.toContain('明确最终回答'); expect(wrapper.text()).not.toContain('你好😀')
    expect(wrapper.text()).toContain('requestRecords.sourceChanged')
    newDetail.resolve(turnDetailFixture({ final_output: null, content_version: 4 })); await flushPromises()
    expect(wrapper.get('[data-no-final]').exists()).toBe(true)
  })
  it('多个候选不自动选择，选择时绑定版本并只显示指定来源，支持候选续页', async () => {
    mocks.detail.mockResolvedValue(turnDetailFixture({ final_output: null, output_candidates: [{ record_id: '21', phase: '', evidence: 'none', request_state: 'completed', completed_at: null }], output_candidates_has_more: true, output_candidates_next_cursor: 'candidate-next' }))
    mocks.candidates.mockResolvedValue({ items: [{ record_id: '22', phase: 'commentary', evidence: 'none', request_state: 'completed', completed_at: null }], has_more: false, next_cursor: '' })
    mocks.contents.mockResolvedValue({ record_id: '21', phase: '', evidence: 'none', page: contentFixture({ items: [partFixture({ text_content: '候选 21 的内容' })] }) })
    const wrapper = mountView(); await flushPromises()
    expect(mocks.contents).not.toHaveBeenCalled()
    await wrapper.get('.candidate-button').trigger('click'); await flushPromises()
    expect(mocks.contents).toHaveBeenCalledWith('9007199254740999', 'output', '21', '', expect.any(AbortSignal), 3)
    expect(wrapper.text()).toContain('候选 21 的内容'); expect(wrapper.find('[data-final-output]').exists()).toBe(false)
    const more = wrapper.findAll('button').find(button => button.text() === 'requestRecords.loadMore')!
    await more.trigger('click'); await flushPromises()
    expect(mocks.candidates).toHaveBeenCalledWith('9007199254740999', 'candidate-next', expect.any(AbortSignal))
    expect(wrapper.findAll('.candidate-button')).toHaveLength(2)
    const pending = deferred<TurnSourceContent>(); mocks.contents.mockReturnValueOnce(pending.promise)
    await wrapper.findAll('.candidate-button')[1].trigger('click'); await flushPromises()
    expect(wrapper.text()).not.toContain('候选 21 的内容')
  })
  it('路由切换取消旧详情，过期清空所有正文和调用', async () => {
    vi.useFakeTimers(); vi.setSystemTime(new Date('2026-12-09T09:00:00Z'))
    const old = deferred<RequestTurnDetail>(); mocks.detail.mockReturnValueOnce(old.promise)
    const wrapper = mountView(); const signal = mocks.detail.mock.lastCall?.[1] as AbortSignal
    mocks.detail.mockResolvedValueOnce(turnDetailFixture({ turn: turnFixture({ id: 'turn2', expires_at: '2026-12-09T09:00:01Z' }) }))
    route.params.turnId = 'turn2'; await nextTick(); await flushPromises(); expect(signal.aborted).toBe(true)
    old.resolve(turnDetailFixture({ final_output: null })); await flushPromises()
    expect(wrapper.text()).toContain('明确最终回答')
    await vi.advanceTimersByTimeAsync(1001)
    expect(wrapper.text()).toContain('requestRecords.missing'); expect(wrapper.text()).not.toContain('明确最终回答')
  })
  it('整轮保留期限只调用 turn 接口，真正成功后显示新期限', async () => {
    mocks.retention.mockResolvedValue(turnFixture({ expires_at: null, retention_source: 'override', retention_version: 2 }))
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('.retention-footer .btn-secondary').trigger('click')
    await wrapper.get('input[value="permanent"]').setValue()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(mocks.retention).toHaveBeenCalledWith('9007199254740999', { version: 1, mode: 'permanent' })
    expect(wrapper.get('.retention-footer').text()).toContain('requestRecords.permanent')
  })
  it('保留版本冲突刷新详情但保留对话框错误，不把失败当作保存成功', async () => {
    mocks.retention.mockRejectedValue({ status: 409, reason: 'VERSION_CONFLICT' })
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('.retention-footer .btn-secondary').trigger('click')
    await wrapper.get('input[value="permanent"]').setValue()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(wrapper.get('form [role="alert"]').text()).toBe('requestRecords.conflict')
    expect(mocks.detail).toHaveBeenCalledTimes(2)
    expect(wrapper.get('.retention-footer').text()).not.toContain('requestRecords.permanent')
  })
})
