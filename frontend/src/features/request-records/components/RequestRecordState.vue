<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CompletionEvidence, TurnExecutionState } from '@/api/admin/requestTurns'
const props = defineProps<{ state: TurnExecutionState; evidence?: CompletionEvidence }>()
const { t } = useI18n()
const classes = computed(() => ({
  completed: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300',
  failed: 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300',
  interrupted: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  in_progress: 'bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300',
  waiting_tool: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  unknown: 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
}[props.state]))
</script>
<template><span class="inline-flex whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs" :class="classes">{{ t(state === 'completed' && evidence === 'single_response' ? 'requestRecords.singleResponse' : `requestRecords.states.${state}`) }}</span></template>
