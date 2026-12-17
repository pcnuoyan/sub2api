<script setup lang="ts">
import { computed, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import type { ModelTestJob } from '@/api/admin/accountModelTest'
import { isActiveModelTest, modelTestKind, modelTestTopic } from '@/utils/accountModelTest'
import { buildModelTestPreview } from '@/utils/accountModelTestPreview'
import { formatDateTimeLocalInput } from '@/utils/format'
import ModelTestAnswer from './ModelTestAnswer.vue'
import ModelTestKindBadge from './ModelTestKindBadge.vue'
import ModelTestTopicIcon from './ModelTestTopicIcon.vue'

const { job, now, topicName } = defineProps<{ job: ModelTestJob; now: number; topicName?: string }>()
const { t } = useI18n()
const showSource = shallowRef(false)
const enlarged = shallowRef(false)
const still = shallowRef(typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches)
const active = computed(() => isActiveModelTest(job))
const kind = computed(() => modelTestKind(job))
const heading = computed(() => topicName || job.preset_key || t('admin.accountModelTest.' + job.prompt_key))
const effort = computed(() => job.reasoning_effort || t('admin.accountModelTest.modelDefault'))
const drawing = computed(() => kind.value !== 'text' && !active.value && !!job.response_text)
// 轮询可返回新对象；正文没有变化时不要重复清洗或重置正在播放的动画。
const source = computed(() => drawing.value ? job.response_text : '')
const preview = computed(() => source.value ? buildModelTestPreview(source.value, still.value) : null)
const matches = computed(() => job.status === 'success' && kind.value === 'text' && !!job.expected_answer?.trim() && job.response_text.trim() === job.expected_answer.trim())
const timestamp = computed(() => {
  const date = new Date(job.created_at)
  if (!Number.isFinite(date.getTime())) return '—'
  return formatDateTimeLocalInput(date.getTime() / 1000).replace('T', ' ') + ':' + String(date.getSeconds()).padStart(2, '0')
})
const duration = computed(() => {
  const elapsed = active.value && job.started_at ? now - Date.parse(job.started_at) : job.latency_ms
  return t('admin.accountModelTest.seconds', { value: (Math.max(0, Number.isFinite(elapsed) ? elapsed : 0) / 1000).toFixed(1) })
})
const statusClass = computed(() => {
  if (active.value) return 'text-blue-600 dark:text-blue-300'
  if (job.status === 'success') return 'text-emerald-700 dark:text-emerald-400'
  if (job.status === 'failed') return 'text-rose-700 dark:text-rose-400'
  return 'text-gray-500 dark:text-gray-400'
})
</script>

<template>
  <div class="flex flex-1 flex-col gap-2.5 border-t border-gray-100 pt-3 text-xs dark:border-dark-700">
    <div class="result-header flex flex-wrap items-center justify-between gap-1.5">
      <div class="flex min-w-0 flex-1 items-center gap-1.5">
        <ModelTestTopicIcon :kind="kind" :topic="modelTestTopic(job)" class="text-slate-500 dark:text-slate-400" />
        <h3 class="truncate text-[13px] font-semibold" :title="heading">{{ heading }}</h3>
        <ModelTestKindBadge :kind="kind" />
      </div>
      <div class="flex items-center gap-2">
        <span class="flex items-center gap-1 font-medium" :class="statusClass" :title="t('admin.accountModelTest.expectedAnswerHint')">
          <Icon :name="job.status === 'success' ? 'checkCircle' : active ? 'clock' : 'xCircle'" size="sm" />{{ t('admin.accountModelTest.' + job.status) }}
        </span>
        <span class="border-l border-gray-200 pl-2 tabular-nums text-gray-500 dark:border-dark-600 dark:text-gray-400">{{ duration }}</span>
      </div>
    </div>
    <p v-if="job.error_message" role="alert" class="max-h-24 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-red-50 p-2 text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ job.error_message }}</p>
    <p v-if="!active && !job.persisted" class="text-amber-700 dark:text-amber-400">{{ t('admin.accountModelTest.unsaved') }}</p>
    <div class="answer relative">
      <ModelTestAnswer v-if="!enlarged" :job="job" :show-source="showSource" :drawing="drawing" :preview="preview" />
      <div class="absolute right-1.5 top-1.5 flex gap-1">
        <button v-if="drawing" type="button" class="overlay-action" :aria-pressed="showSource" :aria-label="t(showSource ? 'admin.accountModelTest.preview' : 'admin.accountModelTest.source')"
          :title="t(showSource ? 'admin.accountModelTest.preview' : 'admin.accountModelTest.source')" @click="showSource = !showSource">
          <Icon :name="showSource ? 'eye' : 'terminal'" size="sm" />
        </button>
        <button type="button" class="overlay-action" :aria-label="t('admin.accountModelTest.enlarge')" :title="t('admin.accountModelTest.enlarge')" @click="enlarged = true">
          <svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 4h6v6m0-6-7 7M4 14v6h6m-6 0 7-7" /></svg>
        </button>
      </div>
      <button v-if="kind === 'animation' && preview && !showSource" type="button" class="overlay-action absolute bottom-2 left-2"
        :aria-label="t(still ? 'admin.accountModelTest.play' : 'admin.accountModelTest.freeze')" :title="t(still ? 'admin.accountModelTest.play' : 'admin.accountModelTest.freeze')" @click="still = !still">
        <Icon v-if="still" name="play" size="sm" />
        <svg v-else class="h-4 w-4" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M4 2h3v12H4zm5 0h3v12H9z" /></svg>
      </button>
    </div>
    <button type="button" class="flex items-center gap-2 rounded-lg bg-gray-50 p-2.5 text-left hover:bg-primary-50 dark:bg-dark-900/70 dark:hover:bg-dark-700" @click="enlarged = true">
      <span class="shrink-0 text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.expectedAnswer') }}</span>
      <span class="flex-1 truncate font-medium">{{ job.expected_answer || t('admin.accountModelTest.notSet') }}</span>
      <span v-if="matches" class="shrink-0 text-primary-700 dark:text-primary-400">{{ t('admin.accountModelTest.sameText') }}</span>
      <Icon name="chevronRight" size="xs" class="shrink-0 text-gray-500" />
    </button>
    <div class="metadata flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
      <span class="flex min-w-0 items-center gap-1.5"><span class="truncate font-medium text-gray-700 dark:text-gray-300" :title="job.model_id">{{ job.model_id }}</span> · <span class="shrink-0">{{ effort }}</span></span>
      <time class="shrink-0 tabular-nums" :datetime="job.created_at">{{ timestamp }}</time>
    </div>
    <BaseDialog v-if="enlarged" :show="true" :title="job.account_name + ' · ' + heading" width="extra-wide" close-on-click-outside @close="enlarged = false">
      <div class="space-y-4 text-sm text-gray-800 dark:text-gray-200">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="break-all">{{ job.model_id }} · {{ effort }} · {{ timestamp }} · {{ duration }}</span>
          <div v-if="drawing" class="flex gap-2">
            <button v-if="kind === 'animation' && preview && !showSource" type="button" class="btn btn-sm btn-secondary" @click="still = !still">{{ t(still ? 'admin.accountModelTest.play' : 'admin.accountModelTest.freeze') }}</button>
            <button type="button" class="btn btn-sm btn-secondary" @click="showSource = !showSource">{{ t(showSource ? 'admin.accountModelTest.preview' : 'admin.accountModelTest.source') }}</button>
          </div>
        </div>
        <ModelTestAnswer :job="job" :show-source="showSource" :drawing="drawing" :preview="preview" large />
        <p v-if="drawing" class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.previewHint') }}</p>
        <div class="grid gap-4 md:grid-cols-2">
          <div><h4 class="mb-1 font-medium">{{ t('admin.accountModelTest.promptContent') }}</h4><p class="whitespace-pre-wrap break-words">{{ job.prompt }}</p></div>
          <div><h4 class="mb-1 font-medium text-primary-700 dark:text-primary-400">{{ t('admin.accountModelTest.expectedAnswer') }}</h4><p class="whitespace-pre-wrap break-words">{{ job.expected_answer || t('admin.accountModelTest.notSet') }}</p></div>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.expectedAnswerHint') }}</p>
      </div>
    </BaseDialog>
  </div>
</template>

<style scoped>
.answer { height: clamp(7.5rem, 47cqi, 12rem); }
@container (max-width: 290px) {
  .result-header, .result-header h3, .metadata { @apply text-[11px]; }
  .result-header, .result-header > div { @apply gap-1; }
  .result-header :deep(svg) { display: none; }
  .result-header span { @apply px-1; }
}
.overlay-action { @apply grid h-7 w-7 place-items-center rounded-md bg-slate-900/70 text-white shadow-sm hover:bg-slate-900; }
</style>
