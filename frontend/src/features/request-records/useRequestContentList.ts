import { onScopeDispose, shallowRef, watch, type Ref } from 'vue'
import type { RequestRecordQuery } from '@/api/admin/requestRecords'

type ListFilters = Omit<RequestRecordQuery, 'page' | 'cursor' | 'snapshot'>
interface PageResult<T> { items: T[]; page: number; total: number; total_pages: number; snapshot: string }
type PageLoader<T> = (query: ListFilters & { page: number; snapshot?: string }, signal?: AbortSignal) => Promise<PageResult<T>>

// 两类列表分别保留筛选和当前页；离开可见入口后取消请求，不缓存其他页正文。
export function useRequestContentList<T>(active: Readonly<Ref<boolean>>, fetchPage: PageLoader<T>) {
  const records = shallowRef<T[]>([])
  const loading = shallowRef(false), error = shallowRef<unknown>(null)
  const query = shallowRef<ListFilters>({ page_size: 20 })
  const page = shallowRef(1), total = shallowRef(0), totalPages = shallowRef(0), snapshot = shallowRef('')
  let controller: AbortController | undefined, generation = 0, initialized = false
  async function load(targetPage = page.value) {
    if (!active.value || !initialized) return
    controller?.abort()
    const current = new AbortController(); controller = current
    const request = ++generation
    loading.value = true; error.value = null
    try {
      const result = await fetchPage({ ...query.value, page: targetPage, snapshot: snapshot.value || undefined }, current.signal)
      if (request !== generation || !active.value) return
      records.value = result.items ?? []; page.value = result.page; total.value = result.total
      totalPages.value = result.total_pages; snapshot.value = result.snapshot
    } catch (cause) {
      if (request !== generation || current.signal.aborted) return
      records.value = []; total.value = 0; totalPages.value = 0; error.value = cause
    } finally { if (request === generation) loading.value = false }
  }
  function apply(next: ListFilters) {
    initialized = true
    if (JSON.stringify(query.value) !== JSON.stringify(next)) { query.value = next; snapshot.value = ''; page.value = 1 }
    return load()
  }
  function reload(next?: ListFilters) {
    if (!active.value) return
    if (next) query.value = next
    snapshot.value = ''
    return load()
  }
  function goToPage(target: number) {
    if (loading.value || !Number.isSafeInteger(target) || target < 1 || target > totalPages.value || target === page.value) return
    return load(target)
  }
  watch(active, value => {
    if (value) void load()
    else { controller?.abort(); generation++; loading.value = false; records.value = [] }
  })
  onScopeDispose(() => { controller?.abort(); generation++; records.value = [] })
  return { records, loading, error, page, total, totalPages, apply, reload, goToPage }
}
