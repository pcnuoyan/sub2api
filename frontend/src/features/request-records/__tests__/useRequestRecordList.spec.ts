import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref, type EffectScope } from 'vue'
import { flushPromises } from '@vue/test-utils'
import type { RequestRecordList } from '@/api/admin/requestRecords'
import { useRequestRecordList } from '../useRequestRecordList'
import { deferred, listFixture, recordFixture } from './fixtures'

const mocks = vi.hoisted(() => ({ list: vi.fn() }))
vi.mock('@/api/admin/requestRecords', () => ({ requestRecordsAPI: mocks }))
let scope: EffectScope
function createList() {
  scope = effectScope()
  const active = ref(true)
  const list = scope.run(() => useRequestRecordList(active))!
  return { list, active }
}
beforeEach(() => {
  mocks.list.mockReset()
  mocks.list.mockImplementation(query => Promise.resolve(listFixture({ page: query.page, total: 200, total_pages: Math.ceil(200 / query.page_size) })))
})
afterEach(() => scope?.stop())

describe('内容列表页码与请求生命周期', () => {
  it('任意跳页只发一次请求并沿用快照，刷新保留当前页与筛选但更新快照', async () => {
    const { list } = createList()
    await list.apply({ page_size: 20, model: 'gpt-6-astra' })
    await list.goToPage(5)
    expect(list.page.value).toBe(5)
    expect(mocks.list).toHaveBeenCalledTimes(2)
    expect(mocks.list).toHaveBeenLastCalledWith({ page_size: 20, model: 'gpt-6-astra', page: 5, snapshot: 'snapshot-one' }, expect.any(AbortSignal))
    await list.reload()
    expect(mocks.list).toHaveBeenLastCalledWith({ page_size: 20, model: 'gpt-6-astra', page: 5, snapshot: undefined }, expect.any(AbortSignal))
  })

  it('修改条件与页大小回到第一页并清空快照', async () => {
    const { list } = createList()
    await list.apply({ page_size: 20, model: 'gpt-6-astra' })
    await list.goToPage(5)
    await list.apply({ page_size: 20, model: 'gpt-6-astra', search: '用户' })
    expect(list.page.value).toBe(1)
    expect(mocks.list.mock.lastCall?.[0]).toMatchObject({ page: 1, snapshot: undefined, search: '用户' })
    await list.goToPage(3)
    await list.apply({ page_size: 100, model: 'gpt-6-astra', search: '用户' })
    expect(list.page.value).toBe(1)
    expect(mocks.list.mock.lastCall?.[0]).toMatchObject({ page: 1, page_size: 100, snapshot: undefined })
  })

  it('较慢的旧响应不会覆盖新筛选结果或清除新请求 loading', async () => {
    const oldRequest = deferred<RequestRecordList>(), newRequest = deferred<RequestRecordList>()
    mocks.list.mockReturnValueOnce(oldRequest.promise).mockReturnValueOnce(newRequest.promise)
    const { list } = createList()
    const oldLoad = list.apply({ page_size: 20, search: '旧' })
    const oldSignal = mocks.list.mock.lastCall?.[1] as AbortSignal
    const newLoad = list.apply({ page_size: 20, search: '新' })
    expect(oldSignal.aborted).toBe(true)
    oldRequest.resolve(listFixture({ items: [recordFixture({ id: 'old' })], page: 6, total: 300, total_pages: 15, snapshot: 'old-snapshot' }))
    await oldLoad
    expect(list.loading.value).toBe(true)
    expect(list.records.value).toEqual([])
    expect(list.total.value).toBe(0)
    expect(list.page.value).toBe(1)
    newRequest.resolve(listFixture({ items: [recordFixture({ id: 'new' })], total: 60, total_pages: 3, snapshot: 'new-snapshot' }))
    await newLoad
    expect(list.records.value[0].id).toBe('new')
    expect(list.loading.value).toBe(false)
    expect(list.total.value).toBe(60)
    await list.goToPage(2)
    expect(mocks.list.mock.lastCall?.[0].snapshot).toBe('new-snapshot')
  })

  it('进入详情暂停列表请求，返回保留页码与条件，销毁释放预览', async () => {
    const { list, active } = createList()
    await list.apply({ page_size: 50, user_id: '7' })
    await list.goToPage(2)
    active.value = false
    await nextTick()
    const calls = mocks.list.mock.calls.length
    await list.reload()
    expect(mocks.list).toHaveBeenCalledTimes(calls)
    active.value = true
    await nextTick(); await flushPromises()
    expect(list.page.value).toBe(2)
    expect(mocks.list.mock.lastCall?.[0]).toEqual({ page_size: 50, user_id: '7', page: 2, snapshot: 'snapshot-one' })
    scope.stop()
    expect(list.records.value).toEqual([])
    expect((mocks.list.mock.lastCall?.[1] as AbortSignal).aborted).toBe(true)
  })

  it('失败后清除旧列表，不保留已失效的下一页入口', async () => {
    const { list } = createList()
    await list.apply({ page_size: 20 })
    mocks.list.mockRejectedValueOnce({ status: 403, message: '拒绝访问' })
    await list.reload()
    expect(list.records.value).toEqual([])
    expect(list.totalPages.value).toBe(0)
    expect(list.error.value).toMatchObject({ status: 403 })
  })

  it('采用服务端实际页码，数据清空后不允许继续翻页', async () => {
    const { list } = createList()
    await list.apply({ page_size: 20 })
    await list.goToPage(10)
    mocks.list.mockResolvedValueOnce(listFixture({ page: 2, total: 30, total_pages: 2, snapshot: 'smaller' }))
    await list.reload()
    expect(mocks.list.mock.lastCall?.[0].page).toBe(10)
    expect(list.page.value).toBe(2)
    expect(list.totalPages.value).toBe(2)
    mocks.list.mockResolvedValueOnce(listFixture({ items: [], page: 1, total: 0, total_pages: 0 }))
    await list.reload()
    expect(list.page.value).toBe(1)
    expect(list.totalPages.value).toBe(0)
    const count = mocks.list.mock.calls.length
    for (const target of [0, 1, 2, 1.5, NaN]) await list.goToPage(target)
    expect(mocks.list).toHaveBeenCalledTimes(count)
  })
})
