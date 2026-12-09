<script setup lang="ts">
import { onBeforeUnmount, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { requestTurnsAPI } from '@/api/admin/requestTurns'
import type { RequestRecord } from '@/api/admin/requestRecords'
import RequestRecordState from './RequestRecordState.vue'
import RequestRecordPagination from './RequestRecordPagination.vue'
import { errorStatus, recordDate, requestError } from '../utils'

const props = defineProps<{ turnId: string; count: number; toolCount: number }>()
const emit = defineEmits<{ expired: [] }>()
const { t, locale } = useI18n()
const open = shallowRef(false), rows = shallowRef<RequestRecord[]>([]), loading = shallowRef(false), error = shallowRef('')
const page = shallowRef(1), pageSize = shallowRef(20), total = shallowRef(0), totalPages = shallowRef(0)
let controller: AbortController | undefined, generation = 0
async function load(target = page.value) {
  if (!open.value) return
  controller?.abort(); const current = new AbortController(); controller = current; const request = ++generation
  loading.value = true; error.value = ''
  try {
    const result = await requestTurnsAPI.calls(props.turnId, target, pageSize.value, current.signal)
    if (current.signal.aborted || request !== generation) return
    rows.value = result.items ?? []; page.value = result.page; total.value = result.total; totalPages.value = result.total_pages
  } catch (cause) {
    if (current.signal.aborted || request !== generation) return
    rows.value = []
    if (errorStatus(cause) === 404) emit('expired'); else error.value = requestError(cause, t('requestRecords.loadFailed'))
  } finally { if (request === generation) loading.value = false }
}
function toggle(event: Event) {
  open.value = (event.target as HTMLDetailsElement).open
  if (open.value) void load(); else { controller?.abort(); generation++; loading.value = false; rows.value = [] }
}
function metadata(record: RequestRecord, key: 'call_role' | 'association_state' | 'completion_evidence'): string {
  const value = record[key] ?? record.metadata[key]
  if (typeof value !== 'string') return t('requestRecords.unknown')
  const allowed: Record<string, string[]> = { call_role: ['root', 'continuation', 'tool_continuation', 'assistant_continuation', 'subagent', 'auxiliary', 'unknown'], association_state: ['linked', 'pending', 'unlinked', 'conflict', 'historical'], completion_evidence: ['final_phase', 'protocol_end', 'single_response', 'none'] }
  const group = key === 'call_role' ? 'callRoles' : key === 'association_state' ? 'associations' : 'evidence'
  return allowed[key].includes(value) ? t('requestRecords.' + group + '.' + value) : value
}
function resize(value: number) { pageSize.value = value; void load(1) }
onBeforeUnmount(() => { controller?.abort(); generation++; rows.value = [] })
</script>
<template>
  <details class="call-disclosure" @toggle="toggle">
    <summary class="min-h-11 cursor-pointer px-5 py-4 text-sm font-medium">{{ t('requestRecords.callOverview') }}<span class="ml-3 text-xs font-normal text-gray-500">{{ t('requestRecords.callCounts', { count, tools: toolCount }) }}</span></summary>
    <div v-if="open" class="border-t border-gray-100 dark:border-dark-700">
      <p v-if="error" role="alert" class="p-5 text-sm text-red-600">{{ error }} <button type="button" class="underline" @click="load()">{{ t('requestRecords.retry') }}</button></p>
      <p v-if="loading && !rows.length" role="status" class="p-8 text-center text-sm text-gray-500">{{ t('requestRecords.loading') }}</p>
      <article v-for="record in rows" :key="record.id" class="call-row">
        <div class="min-w-0"><RouterLink :to="{ name: 'AdminRequestRecordDetail', params: { id: record.id } }" class="break-all text-sm text-primary-700 underline dark:text-primary-300">{{ record.request_id || record.capture_id }}</RouterLink><p class="mt-1 text-xs text-gray-500">{{ recordDate(record.started_at, locale) }}</p></div>
        <div class="min-w-0 break-words text-xs leading-6"><p>{{ record.requested_model || t('requestRecords.unknown') }}</p><p class="text-gray-500">{{ metadata(record, 'call_role') }} · {{ metadata(record, 'association_state') }}</p></div>
        <div><RequestRecordState :state="record.request_state" /><p class="mt-1 text-xs leading-6 text-gray-500">{{ metadata(record, 'completion_evidence') }}</p></div>
      </article>
      <RequestRecordPagination :page="page" :total="total" :total-pages="totalPages" :page-size="pageSize" :loading="loading" count-key="requestRecords.totalCalls" @page="load" @page-size="resize" />
    </div>
  </details>
</template>
<style scoped>
.call-disclosure { @apply overflow-hidden rounded-2xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800; }
.call-disclosure summary:focus-visible { @apply outline outline-2 outline-primary-500; }
.call-row { display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) 140px;gap:16px; @apply border-b border-gray-100 px-5 py-4 dark:border-dark-700; }
@media(max-width:640px){.call-row{grid-template-columns:minmax(0,1fr) 120px}.call-row>div:first-child{grid-column:1/-1}}
</style>
