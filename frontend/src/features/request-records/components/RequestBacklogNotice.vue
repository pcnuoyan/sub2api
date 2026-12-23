<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { useDocumentVisibility } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { requestRecordsAPI, type RequestRecordStats } from '@/api/admin/requestRecords'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const sample = shallowRef<RequestRecordStats | null>()

function isCurrent(stats: RequestRecordStats) {
  // 采样是否过期由服务端判断，避免浏览器时钟偏差影响提示。
  return stats.backlog_stale === 0 && Number.isSafeInteger(stats.backlog_sampled_at) && stats.backlog_sampled_at > 0 &&
    [stats.pending_records, stats.pending_roots, stats.pending_summaries, stats.oldest_pending_seconds]
      .every(n => Number.isSafeInteger(n) && n >= 0)
}

const reason = computed(() => {
  const stats = sample.value
  if (!stats) return ''
  if (stats.backlog_stalled === 1) return t('requestRecords.backlog.stalled')
  if (stats.backlog_growing === 1) return t('requestRecords.backlog.growing')
  // 旧版快照缺少告警标记时，只能判断最长等待，不用进程累计失败数推断当前状态。
  const delayed = stats.backlog_alert === undefined ? stats.oldest_pending_seconds >= 300 : stats.backlog_alert === 1
  return delayed ? t('requestRecords.backlog.delayed') : ''
})

watch(useDocumentVisibility(), (visibility, _, onCleanup) => {
  sample.value = undefined
  if (visibility !== 'visible') return
  const controller = new AbortController()
  const { signal } = controller
  let timer: ReturnType<typeof setTimeout> | undefined
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })

  async function refresh() {
    try {
      const stats = await requestRecordsAPI.stats(signal)
      if (!signal.aborted) sample.value = isCurrent(stats) ? stats : null
    } catch {
      if (!signal.aborted) sample.value = null
    } finally {
      if (!signal.aborted) timer = setTimeout(refresh, 30_000)
    }
  }
  void refresh()
}, { immediate: true })
</script>

<template>
  <p v-if="sample === null" role="status" class="text-sm text-gray-500 dark:text-gray-400">
    {{ t('requestRecords.backlog.unavailable') }}
  </p>
  <div v-else-if="sample && reason" role="status" class="flex items-start gap-2 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-700/50 dark:bg-amber-900/20 dark:text-amber-200">
    <Icon name="exclamationTriangle" size="sm" class="mt-0.5 shrink-0" aria-hidden="true" />
    <div>
      <p class="font-medium">{{ reason }}</p>
      <p class="mt-1 text-xs leading-5">
        {{ t('requestRecords.backlog.details', {
          records: sample.pending_records, roots: sample.pending_roots,
          summaries: sample.pending_summaries, seconds: sample.oldest_pending_seconds
        }) }}
      </p>
    </div>
  </div>
</template>
