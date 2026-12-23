import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { RequestRecordStats } from '@/api/admin/requestRecords'
import RequestBacklogNotice from '../components/RequestBacklogNotice.vue'
import { deferred, statsFixture } from './fixtures'

const stats = vi.hoisted(() => vi.fn<(signal: AbortSignal) => Promise<RequestRecordStats>>())
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: { stats } }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, args?: object) => args ? JSON.stringify(args) : key })
}))

let wrapper: ReturnType<typeof mount>
async function mountNotice() {
  wrapper = mount(RequestBacklogNotice)
  await flushPromises()
}

beforeEach(() => {
  vi.useFakeTimers()
  stats.mockReset()
})
afterEach(() => {
  if (wrapper.exists()) wrapper.unmount()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

describe('内容记录归组提示', () => {
  it('短时积压和累计失败不触发提示，旧版快照最长等待达到 300 秒才提示', async () => {
    stats.mockResolvedValueOnce(statsFixture({ oldest_pending_seconds: 299, aggregation_failed: 100, dropped: 20, write_failed: 5 }))
      .mockResolvedValueOnce(statsFixture({ oldest_pending_seconds: 300 }))
      .mockResolvedValueOnce(statsFixture({ backlog_alert: 0 }))
    await mountNotice()
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(wrapper.text()).toContain('requestRecords.backlog.delayed')
    expect(wrapper.text()).toContain(JSON.stringify({ records: 8, roots: 2, summaries: 3, seconds: 300 }))
    await vi.advanceTimersByTimeAsync(30_000)
    expect(wrapper.text()).toBe('')
  })

  it('沿用服务端连续采样结论，汇总停滞优先于增长和等待超时', async () => {
    stats.mockResolvedValueOnce(statsFixture({ backlog_alert: 1, backlog_growing: 1 }))
      .mockResolvedValueOnce(statsFixture({ backlog_alert: 1, backlog_growing: 1, backlog_stalled: 1, oldest_pending_seconds: 375 }))
    await mountNotice()
    expect(wrapper.text()).toContain('requestRecords.backlog.growing')
    await vi.advanceTimersByTimeAsync(30_000)
    expect(wrapper.text()).toContain('requestRecords.backlog.stalled')
    expect(wrapper.text()).not.toContain('requestRecords.backlog.growing')
  })

  it('无样本、过期、数据不完整或请求失败时不展示过期告警及数量，后续刷新可恢复', async () => {
    stats.mockResolvedValueOnce(statsFixture({ backlog_sampled_at: 0 }))
      .mockResolvedValueOnce(statsFixture({ backlog_stale: 1, backlog_alert: 1, backlog_stalled: 1 }))
      .mockResolvedValueOnce(statsFixture({ pending_records: undefined, backlog_alert: 1 }))
      .mockRejectedValueOnce(new Error('private error'))
      .mockResolvedValueOnce(statsFixture({ backlog_alert: 1, oldest_pending_seconds: 310 }))
    await mountNotice()
    for (let i = 0; i < 4; i++) {
      expect(wrapper.text()).toBe('requestRecords.backlog.unavailable')
      await vi.advanceTimersByTimeAsync(30_000)
    }
    expect(wrapper.text()).toContain('requestRecords.backlog.delayed')
  })

  it('请求不重叠，页面隐藏和卸载会取消轮询，迟到的响应不会覆盖新结果', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    const slow = deferred<RequestRecordStats>()
    stats.mockReturnValueOnce(slow.promise).mockResolvedValueOnce(statsFixture({ backlog_alert: 1, backlog_growing: 1 }))
    await mountNotice()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(stats).toHaveBeenCalledOnce()
    visibility.mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60_000)
    expect(stats.mock.calls[0][0].aborted).toBe(true)
    expect(stats).toHaveBeenCalledOnce()
    visibility.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(stats).toHaveBeenCalledTimes(2)
    slow.resolve(statsFixture())
    await flushPromises()
    expect(wrapper.text()).toContain('requestRecords.backlog.growing')
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(stats).toHaveBeenCalledTimes(2)
  })
})
