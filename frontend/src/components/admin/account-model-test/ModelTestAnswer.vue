<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { ModelTestJob } from '@/api/admin/accountModelTest'
import { isActiveModelTest } from '@/utils/accountModelTest'

const { job, large, showSource, preview, drawing } = defineProps<{
  job: ModelTestJob
  large?: boolean
  showSource: boolean
  preview: string | null
  drawing: boolean
}>()
const { t } = useI18n()
const showCandy = computed(() => job.prompt_key === 'candy' && job.response_text.trim().length < 9)
const shortAnswer = computed(() => job.response_text.length <= 30 && !job.response_text.trim().includes('\n'))
const text = computed(() => large || job.response_text.length <= 1200 ? job.response_text : job.response_text.slice(0, 1200) + '…')
</script>

<template>
  <div class="overflow-hidden rounded-xl bg-slate-50 text-slate-800 dark:bg-dark-900/80 dark:text-slate-100" :class="large ? 'max-h-[60vh]' : 'h-full'">
    <div v-if="!job.response_text" class="flex h-full min-h-32 flex-col items-center justify-center gap-2 text-sm text-gray-500 dark:text-gray-400">
      <Icon :name="isActiveModelTest(job) ? 'refresh' : 'inbox'" size="lg" :class="{ 'motion-safe:animate-spin': isActiveModelTest(job) }" />
      {{ t(isActiveModelTest(job) ? 'admin.accountModelTest.' + job.status : 'admin.accountModelTest.noAnswer') }}
    </div>
    <iframe v-else-if="drawing && !showSource && preview" :srcdoc="preview" :loading="large ? 'eager' : 'lazy'" sandbox="" referrerpolicy="no-referrer"
      :title="t('admin.accountModelTest.preview')" class="block w-full bg-white" :class="large ? 'h-[55vh]' : 'h-full'" />
    <div v-else-if="!drawing && shortAnswer" class="flex h-full items-center justify-evenly gap-4 bg-indigo-50/70 px-5 dark:bg-indigo-950/30" :class="{ 'min-h-40': large }">
      <svg v-if="showCandy" class="max-h-28 w-1/2" viewBox="0 0 164 96" fill="none" aria-hidden="true">
        <g transform="rotate(-23 50 42)">
          <path fill="#ff8cbb" d="M31 35 9 22 3 33 10 40 4 50 9 59 31 46zm40 0 20-12 6 10-6 7 6 10-5 9-21-13z" />
          <path stroke="#e85394" stroke-width="3" d="M10 40h20m-8 7 8-4m61-3H70m13-7-13 5" />
          <circle cx="50" cy="41" r="23" fill="#f75493" />
          <path fill="#ffe3eb" d="M32 27Q42 41 32 55l6 5q12-17 2-40zm15-9q13 23-1 46l8-1q13-20 1-44zm15 3q11 20 0 40l7-7q6-14-1-27z" />
        </g>
        <g transform="rotate(20 119 58)">
          <path fill="#43cabe" d="M102 51 82 39l-6 10 6 8-5 7 5 9 20-9zm34 0 19-12 6 10-6 8 5 7-6 9-18-9z" />
          <circle cx="119" cy="57" r="22" fill="#11a69c" />
          <path d="m119 36 7 12 14 2-10 11 2 14-13-6-13 6 2-14-10-11 14-2z" stroke="white" stroke-width="2" fill="#ffca47" />
        </g>
        <path d="m104 13 2 6 7 2-7 2-2 6-2-6-6-2 6-2z" fill="#fbbf24" /><circle cx="49" cy="78" r="3" fill="#f79ac2" />
      </svg>
      <div class="min-w-0 text-center" :class="{ 'border-l border-indigo-200 pl-5 dark:border-indigo-900': showCandy }">
        <p class="mb-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.answer') }}</p>
        <p class="break-words font-bold tabular-nums" :class="job.response_text.length < 9 ? 'text-3xl' : 'text-base'">{{ job.response_text }}</p>
      </div>
    </div>
    <div v-else class="h-full overflow-auto p-3" :class="large ? 'max-h-[60vh]' : 'pt-10'">
      <p v-if="drawing && !showSource && !preview" class="mb-2 text-xs text-amber-700 dark:text-amber-300">{{ t('admin.accountModelTest.previewUnavailable') }}</p>
      <pre class="whitespace-pre-wrap break-words text-[13px] leading-relaxed" :class="{ 'font-sans': !drawing }">{{ text }}</pre>
    </div>
  </div>
</template>
