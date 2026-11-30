import { onScopeDispose, readonly, shallowRef, watch, type Ref } from 'vue'
import { accountModelTestAPI, type ModelTestPreset } from '@/api/admin/accountModelTest'
import { modelTestError } from '@/utils/accountModelTest'

export function useAccountModelTestPresets(adminId: Readonly<Ref<number | undefined>>) {
  const presets = shallowRef<ModelTestPreset[]>([])
  const ready = shallowRef(false)
  const loading = shallowRef(false)
  const error = shallowRef('')
  let controller: AbortController | undefined
  let disposed = false

  async function reload() {
    controller?.abort()
    if (disposed || !adminId.value) return
    const current = new AbortController()
    controller = current
    loading.value = true
    ready.value = false
    error.value = ''
    try {
      const result = await accountModelTestAPI.listPresets(current.signal)
      if (disposed || current.signal.aborted) return
      presets.value = result
      ready.value = true
    } catch (cause) {
      if (!disposed && !current.signal.aborted) error.value = modelTestError(cause)
    } finally {
      if (controller === current) loading.value = false
    }
  }

  watch(adminId, () => {
    controller?.abort()
    presets.value = []
    ready.value = false
    loading.value = false
    error.value = ''
    void reload()
  }, { immediate: true })

  onScopeDispose(() => { disposed = true; controller?.abort() })
  return { presets: readonly(presets), ready: readonly(ready), loading: readonly(loading), error: readonly(error), reload }
}
