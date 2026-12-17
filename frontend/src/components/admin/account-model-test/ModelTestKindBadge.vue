<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ModelTestKind } from '@/utils/accountModelTest'

defineProps<{ kind: ModelTestKind }>()
const { t } = useI18n()
const colors = {
  text: 'bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300',
  animation: 'bg-blue-50 text-blue-700 dark:bg-blue-900/40 dark:text-blue-300',
  diagram: 'bg-violet-50 text-violet-700 dark:bg-violet-900/40 dark:text-violet-300',
  svg: 'bg-amber-50 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300'
}
</script>

<template>
  <span class="inline-flex shrink-0 rounded-md px-1.5 py-0.5 text-[11px] font-medium" :class="colors[kind]">{{ t('admin.accountModelTest.kind.' + kind) }}</span>
</template>
