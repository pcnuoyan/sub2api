import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import RequestContentPanel from '../components/RequestContentPanel.vue'
import RequestRecordRetentionDialog from '../components/RequestRecordRetentionDialog.vue'
import RequestRecordSettingsDialog from '../components/RequestRecordSettingsDialog.vue'
import { contentFixture, deferred, partFixture, recordFixture } from './fixtures'
import type { ContentPage } from '@/api/admin/requestRecords'

const mocks = vi.hoisted(() => ({ contents: vi.fn(), retention: vi.fn(), saveConfig: vi.fn(), copy: vi.fn() }))
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' }, t: (key: string) => key }) }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: (key: string) => key } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
const BaseDialogStub = { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' }
const wrappers: Array<{ unmount: () => void }> = []
function keep<T extends { unmount: () => void }>(wrapper: T): T { wrappers.push(wrapper); return wrapper }
const global = { stubs: { BaseDialog: BaseDialogStub, Icon: true, RouterLink: { props: ['to'], template: '<a><slot /></a>' } } }
beforeEach(() => {
  Object.values(mocks).forEach(mock => mock.mockReset())
  mocks.copy.mockResolvedValue(undefined)
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: mocks.copy } })
  vi.stubGlobal('isSecureContext', true)
})
afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  vi.useRealTimers()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(document, 'execCommand')
})

describe('正文按需读取', () => {
  it('内网 HTTP 没有 Clipboard API 时仍能复制多行长文本和媒体标记', async () => {
    vi.stubGlobal('isSecureContext', false)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
    const text = '中文😀第一行\n第二行\n'.repeat(1000)
    let copiedText = ''
    const execCopy = vi.fn(() => {
      const textarea = document.querySelector('textarea')!
      copiedText = textarea.value.slice(textarea.selectionStart, textarea.selectionEnd)
      return true
    })
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execCopy })
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'input', initial: contentFixture({ items: [partFixture({ text_content: text }), partFixture({ part_index: 1, content_type: 'image', text_content: null })] }) }, global }))
    await wrapper.get('[aria-label="requestRecords.copy"]').trigger('click'); await flushPromises()
    expect(execCopy).toHaveBeenCalledWith('copy')
    expect(copiedText).toBe(`${text}\n[requestRecords.media.image]`)
    expect(wrapper.get('[aria-label="requestRecords.copy"]').attributes('title')).toBe('requestRecords.copied')
    expect(document.querySelector('textarea')).toBeNull()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('Clipboard API 权限被拒绝后使用兼容复制', async () => {
    mocks.copy.mockRejectedValue(new DOMException('拒绝访问剪贴板', 'NotAllowedError'))
    const execCopy = vi.fn().mockReturnValue(true)
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execCopy })
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'output', initial: contentFixture() }, global }))
    await wrapper.get('[aria-label="requestRecords.copy"]').trigger('click'); await flushPromises()
    expect(execCopy).toHaveBeenCalledWith('copy')
    expect(wrapper.get('[aria-label="requestRecords.copy"]').attributes('title')).toBe('requestRecords.copied')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('复制失败不保留成功状态，重试成功后清除错误', async () => {
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'input', initial: contentFixture() }, global }))
    const button = wrapper.get('[aria-label="requestRecords.copy"]')
    await button.trigger('click'); await flushPromises()
    expect(button.attributes('title')).toBe('requestRecords.copied')
    mocks.copy.mockRejectedValueOnce(new Error('拒绝复制'))
    Object.defineProperty(document, 'execCommand', { configurable: true, value: vi.fn().mockReturnValue(false) })
    await button.trigger('click'); await flushPromises()
    expect(button.attributes('title')).toBe('requestRecords.copy')
    expect(wrapper.get('[role="alert"]').text()).toContain('requestRecords.copyFailed')
    await button.trigger('click'); await flushPromises()
    expect(button.attributes('title')).toBe('requestRecords.copied')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('切换记录后迟到的复制结果不能污染新记录的状态', async () => {
    const pending = deferred<void>()
    mocks.copy.mockReturnValueOnce(pending.promise)
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'input', initial: contentFixture() }, global }))
    await wrapper.get('[aria-label="requestRecords.copy"]').trigger('click')
    await wrapper.setProps({ recordId: 'r2', initial: contentFixture({ items: [partFixture({ text_content: '新记录正文' })] }) })
    pending.resolve()
    await flushPromises()
    expect(wrapper.get('[aria-label="requestRecords.copy"]').attributes('title')).toBe('requestRecords.copy')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('续页正确合并 Unicode 文本，复制范围随已加载内容变化', async () => {
    mocks.contents.mockResolvedValue(contentFixture({ items: [partFixture({ text_content: '最终片段', text_offset: 3 })] }))
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'input', initial: contentFixture({ has_more: true, next_cursor: 'part-2' }) }, global }))
    expect(mocks.contents).not.toHaveBeenCalled()
    await wrapper.get('[aria-label="requestRecords.copyLoaded"]').trigger('click')
    expect(mocks.copy).toHaveBeenLastCalledWith('你好😀')
    await wrapper.get('.btn').trigger('click'); await flushPromises()
    expect(mocks.contents).toHaveBeenCalledWith('r1', 'input', 'part-2', expect.any(AbortSignal))
    expect(wrapper.text()).toContain('你好😀最终片段')
    await wrapper.get('[aria-label="requestRecords.copy"]').trigger('click')
    expect(mocks.copy).toHaveBeenLastCalledWith('你好😀最终片段')
  })

  it('正文始终按文本展示，不把 HTML 或媒体标记当作可执行节点', () => {
    const text = '<img src=x onerror=alert(1)><script>alert(1)</script>'
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'output', initial: contentFixture({ items: [partFixture({ text_content: text }), partFixture({ part_index: 1, content_type: 'image', text_content: null })] }) }, global }))
    expect(wrapper.text()).toContain(text)
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.text()).toContain('requestRecords.mediaOnly')
  })

  it('切换记录会取消旧请求，迟到的正文不能泄漏到新详情', async () => {
    const pending = deferred<ContentPage>()
    mocks.contents.mockReturnValue(pending.promise)
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'input', initial: contentFixture({ next_cursor: 'more', has_more: true }) }, global }))
    await wrapper.get('.btn').trigger('click')
    const signal = mocks.contents.mock.lastCall?.[3] as AbortSignal
    await wrapper.setProps({ recordId: 'r2', initial: contentFixture({ items: [partFixture({ text_content: '新记录正文' })] }) })
    expect(signal.aborted).toBe(true)
    pending.resolve(contentFixture({ items: [partFixture({ text_offset: 3, text_content: '旧记录剩余正文' })] }))
    await flushPromises()
    expect(wrapper.text()).toContain('新记录正文')
    expect(wrapper.text()).not.toContain('旧记录剩余正文')
  })

  it('到期 404 立即清空已加载正文并通知详情页', async () => {
    mocks.contents.mockRejectedValue({ status: 404 })
    const wrapper = keep(mount(RequestContentPanel, { props: { recordId: 'r1', direction: 'input', initial: contentFixture({ next_cursor: 'more', has_more: true }) }, global }))
    await wrapper.get('.btn').trigger('click'); await flushPromises()
    expect(wrapper.text()).not.toContain('你好😀')
    expect(wrapper.emitted('expired')).toHaveLength(1)
    expect(wrapper.find('[aria-label="requestRecords.copyLoaded"]').exists()).toBe(false)
    expect(wrapper.find('.btn').exists()).toBe(false)
  })
})

describe('保留期限设置', () => {
  it('已归组调用只提示进入所属提问，不自动扩大保留操作', async () => {
    mocks.retention.mockRejectedValue({ status: 409, reason: 'TURN_MANAGED', metadata: { turn_id: '9007199254740999' } })
    const wrapper = keep(mount(RequestRecordRetentionDialog, { props: { record: recordFixture() }, global }))
    await wrapper.get('input[value="permanent"]').setValue()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('requestRecords.turnManaged')
    expect(wrapper.text()).toContain('requestRecords.viewTurn')
    expect(wrapper.emitted('saved')).toBeUndefined()
    expect(wrapper.emitted('stale')).toBeUndefined()
    expect(mocks.retention).toHaveBeenCalledOnce()
  })
  it.each(['default', 'override'] as const)('仅打开并保存 %s 记录不会意外延长保留时间', async retention_source => {
    const wrapper = keep(mount(RequestRecordRetentionDialog, { props: { record: recordFixture({ retention_source }) }, global }))
    await wrapper.get('form').trigger('submit')
    expect(mocks.retention).not.toHaveBeenCalled()
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('指定日期按浏览器时区转为 ISO，带原版本提交', async () => {
    mocks.retention.mockResolvedValue(recordFixture({ retention_version: 8 }))
    const wrapper = keep(mount(RequestRecordRetentionDialog, { props: { record: recordFixture({ retention_version: 7 }) }, global }))
    await wrapper.get('input[value="date"]').setValue()
    await wrapper.get('input[type="datetime-local"]').setValue('2031-06-18T14:15:16')
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(mocks.retention).toHaveBeenCalledWith('9007199254740993', { version: 7, mode: 'date', expires_at: new Date('2031-06-18T14:15:16').toISOString() })
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('并发修改返回 409 时保留错误提示，不报告保存成功', async () => {
    mocks.retention.mockRejectedValue({ status: 409 })
    const wrapper = keep(mount(RequestRecordRetentionDialog, { props: { record: recordFixture() }, global }))
    await wrapper.get('input[value="permanent"]').setValue()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('requestRecords.conflict')
    expect(wrapper.emitted('stale')).toHaveLength(1)
    expect(wrapper.emitted('saved')).toBeUndefined()
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('留空默认天数不能意外保存为永久，仅明确勾选永久才传 null', async () => {
    mocks.saveConfig.mockResolvedValue({ version: 1, enabled: false, retention_days: null, max_text_bytes: 1048576 })
    const wrapper = keep(mount(RequestRecordSettingsDialog, { props: { show: true, config: { version: 1, enabled: false, retention_days: 30 } }, global }))
    await wrapper.get('#record-default-days').setValue('')
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(mocks.saveConfig).not.toHaveBeenCalled()
    expect(wrapper.get('[role="alert"]').text()).toBe('requestRecords.invalidDays')
    await wrapper.findAll('input[type="checkbox"]')[1].setValue(true)
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(mocks.saveConfig).toHaveBeenCalledWith({ version: 1, enabled: false, retention_days: null, max_text_bytes: 1048576 })
  })
})
