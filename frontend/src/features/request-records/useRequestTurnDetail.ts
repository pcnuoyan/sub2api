import { onScopeDispose, shallowRef, watch, type Ref } from 'vue'
import { requestTurnsAPI, type RequestTurnDetail } from '@/api/admin/requestTurns'
import { errorStatus } from './utils'

// 详情切换、刷新和到期均先释放旧正文，防止不同提问或版本之间拼接。
export function useRequestTurnDetail(id: Readonly<Ref<string>>) {
  const detail = shallowRef<RequestTurnDetail | null>(null), loading = shallowRef(false), error = shallowRef<unknown>(null), missing = shallowRef(false)
  let controller: AbortController | undefined, generation = 0, expiryTimer: ReturnType<typeof setTimeout> | undefined
  function expire() { controller?.abort(); generation++; detail.value = null; missing.value = true; loading.value = false; clearTimeout(expiryTimer) }
  function armExpiry() {
    clearTimeout(expiryTimer)
    if (!detail.value?.turn.expires_at) return
    const remaining = new Date(detail.value.turn.expires_at).getTime() - Date.now()
    if (remaining <= 0) { expire(); return }
    expiryTimer = setTimeout(armExpiry, Math.min(remaining, 2147483647))
  }
  async function load() {
    controller?.abort(); const current = new AbortController(); controller = current
    const request = ++generation; detail.value = null; loading.value = true; missing.value = false; error.value = null; clearTimeout(expiryTimer)
    try {
      const result = await requestTurnsAPI.detail(id.value, current.signal)
      if (request !== generation || current.signal.aborted) return
      detail.value = result; armExpiry()
    } catch (cause) {
      if (request !== generation || current.signal.aborted) return
      if (errorStatus(cause) === 404) missing.value = true; else error.value = cause
    } finally { if (request === generation) loading.value = false }
  }
  watch(id, load, { immediate: true })
  onScopeDispose(() => { controller?.abort(); generation++; detail.value = null; clearTimeout(expiryTimer) })
  return { detail, loading, error, missing, expire, armExpiry, load }
}
