import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import type { RequestRecordDetail } from '@/api/admin/requestRecords'
import RequestRecordDetailView from '../RequestRecordDetailView.vue'
import { contentFixture, deferred, partFixture, recordFixture } from './fixtures'

const mocks = vi.hoisted(() => ({ detail: vi.fn(), contents: vi.fn(), delete: vi.fn(), push: vi.fn() }))
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' }, t: (key: string) => key }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn().mockResolvedValue(true) }) }))
const route = reactive({ params: { id: '9007199254740993' } })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: mocks.push }) }))
const wrappers: Array<{ unmount: () => void }> = []
function detailFixture(): RequestRecordDetail {
  return { record: recordFixture(), input: contentFixture(), output: contentFixture({ items: [partFixture({ direction: 'output', text_content: '仅此条的最终回复' })] }) }
}
function mountView() {
  const wrapper = mount(RequestRecordDetailView, { global: { stubs: {
    Icon: true, RouterLink: { props: ['to'], template: '<a><slot /></a>' },
    BaseDialog: { props: ['show'], template: '<div v-if="show" data-dialog><slot /><slot name="footer" /></div>' },
    RequestRecordRetentionDialog: true,
  } } })
  wrappers.push(wrapper)
  return wrapper
}
beforeEach(() => {
  Object.values(mocks).forEach(mock => mock.mockReset())
  route.params.id = '9007199254740993'
  mocks.detail.mockResolvedValue(detailFixture())
})
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })

describe('内容详情生命周期', () => {
  it('旧详情显示所属提问，删除竞态返回 TURN_MANAGED 时只展示跳转，不执行整轮删除', async () => {
    const value = detailFixture(); value.record.turn_id = '9007199254740999'
    mocks.detail.mockResolvedValue(value)
    mocks.delete.mockRejectedValue({ status: 409, reason: 'TURN_MANAGED', metadata: { turn_id: '9007199254740999' } })
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.viewTurn')
    await wrapper.get('button.btn-danger').trigger('click')
    await wrapper.get('[data-dialog] button.btn-danger').trigger('click'); await flushPromises()
    expect(wrapper.get('[data-dialog]').text()).toContain('requestRecords.turnManaged')
    expect(mocks.delete).toHaveBeenCalledOnce(); expect(mocks.push).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('仅此条的最终回复')
  })
  it('刷新返回 404 后清空输入和回复，显示到期或删除状态', async () => {
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('仅此条的最终回复')
    mocks.detail.mockRejectedValueOnce({ status: 404 })
    await wrapper.get('[aria-label="requestRecords.refresh"]').trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.missing')
    expect(wrapper.text()).not.toContain('你好😀')
    expect(wrapper.text()).not.toContain('仅此条的最终回复')
  })

  it('切换路由后取消旧详情请求，旧响应不能覆盖新记录', async () => {
    const old = deferred<RequestRecordDetail>()
    mocks.detail.mockReturnValueOnce(old.promise)
    const wrapper = mountView()
    const signal = mocks.detail.mock.lastCall?.[1] as AbortSignal
    route.params.id = 'record-two'; await nextTick(); await flushPromises()
    expect(signal.aborted).toBe(true)
    const previous = detailFixture()
    previous.input = contentFixture({ items: [partFixture({ text_content: '不能出现在新页面的旧输入' })] })
    old.resolve(previous); await flushPromises()
    expect(wrapper.text()).not.toContain('不能出现在新页面的旧输入')
    expect(wrapper.text()).toContain('仅此条的最终回复')
  })

  it('可见记录到期后立即清除正文，无须手动刷新', async () => {
    vi.useFakeTimers(); vi.setSystemTime(new Date('2026-12-09T09:00:00Z'))
    const value = detailFixture(); value.record.expires_at = '2026-12-09T09:00:01Z'
    mocks.detail.mockResolvedValue(value)
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('仅此条的最终回复')
    await vi.advanceTimersByTimeAsync(1001)
    expect(wrapper.text()).toContain('requestRecords.missing')
    expect(wrapper.text()).not.toContain('仅此条的最终回复')
  })

  it('WebSocket 流不被标成 SSE', async () => {
    const value = detailFixture(); value.record.transport = 'websocket'
    mocks.detail.mockResolvedValue(value)
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('WEBSOCKET')
    expect(wrapper.text()).not.toContain('SSE')
  })

  it('空正文分别展示输入续轮和输出仅工具调用的原因', async () => {
    const value = detailFixture()
    value.record.metadata = { input_state: 'assistant_continuation', output_state: 'tool_only' }
    value.input = contentFixture({ items: [] }); value.output = contentFixture({ items: [] })
    mocks.detail.mockResolvedValue(value)
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.inputStates.assistant_continuation.message')
    expect(wrapper.text()).toContain('requestRecords.inputStates.assistant_continuation.hint')
    expect(wrapper.text()).toContain('requestRecords.outputStates.tool_only.message')
    expect(wrapper.text()).not.toContain('requestRecords.unknownContentReason')
  })

  it('旧记录空正文只展示未保存，不猜测原因；有正文时不显示空态', async () => {
    const value = detailFixture(); value.input = contentFixture({ items: [] })
    mocks.detail.mockResolvedValue(value)
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.noInput')
    expect(wrapper.text()).toContain('requestRecords.unknownContentReason')
    expect(wrapper.text()).not.toContain('requestRecords.noOutput')
    expect(wrapper.text()).toContain('仅此条的最终回复')
    expect(wrapper.text()).not.toContain('tool_continuation')
  })

  it('未适配的输入明确显示原因，不把工具续轮与采集失败混淆', async () => {
    const value = detailFixture()
    value.record.metadata = { input_state: 'unsupported' }
    value.record.capture_state = 'partial'; value.record.capture_issue_code = 'unsupported_input'
    value.input = contentFixture({ items: [] })
    mocks.detail.mockResolvedValue(value)
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.inputStates.unsupported.message')
    expect(wrapper.text()).toContain('requestRecords.unsupportedInputIssue')
    expect(wrapper.text()).not.toContain('tool_continuation')
  })

  it('离开详情期间完成删除不会强制跳回列表', async () => {
    const deletion = deferred<void>(); mocks.delete.mockReturnValue(deletion.promise)
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('button.btn-danger').trigger('click')
    await wrapper.get('[data-dialog] button.btn-danger').trigger('click')
    wrapper.unmount(); wrappers.pop()
    deletion.resolve(); await flushPromises()
    expect(mocks.push).not.toHaveBeenCalled()
  })
})
