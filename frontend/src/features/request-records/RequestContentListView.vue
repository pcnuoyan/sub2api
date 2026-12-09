<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import RequestContentFilters from './components/RequestContentFilters.vue'
import RequestRecordPagination from './components/RequestRecordPagination.vue'
import RequestRecordRetentionDialog from './components/RequestRecordRetentionDialog.vue'
import RequestRecordState from './components/RequestRecordState.vue'
import { requestRecordsAPI, type RequestRecord, type RequestRecordFilters, type RequestRecordQuery } from '@/api/admin/requestRecords'
import { requestTurnsAPI, type RequestTurn } from '@/api/admin/requestTurns'
import { useRequestContentList } from './useRequestContentList'
import { contentEmptyState, recordDate, recordPeriodStart, requestError } from './utils'
import type { ContentListFilters } from './listFilters'

const props = defineProps<{ active: boolean; turns: boolean }>()
const { t, locale } = useI18n()
const active = computed(() => props.active)
const { records, loading, error, page, total, totalPages, apply, reload, goToPage } = useRequestContentList<RequestRecord | RequestTurn>(active, (query, signal) => props.turns ? requestTurnsAPI.list(query, signal) : requestRecordsAPI.list(query, signal))
const filters = shallowRef<ContentListFilters>({ period: 'today', user: '', model: '', state: '', retention: '', search: '', size: 20, history: 'all' })
const choices = shallowRef<RequestRecordFilters>({ users: [], models: [] }), metadataError = shallowRef('')
const retentionRecord = shallowRef<RequestRecord | RequestTurn | null>(null), currentTime = shallowRef(Date.now())
let periodStart = recordPeriodStart(filters.value.period), refreshing = false
let metadataController: AbortController | undefined, expiryTimer: ReturnType<typeof setInterval> | undefined
const rows = computed(() => records.value.filter(record => !record.expires_at || new Date(record.expires_at).getTime() > currentTime.value))
function isTurn(record: RequestRecord | RequestTurn): record is RequestTurn { return 'execution_state' in record }
function detailLink(record: RequestRecord | RequestTurn) { return isTurn(record) ? { name: 'AdminRequestTurnDetail', params: { turnId: record.id } } : { name: 'AdminRequestRecordDetail', params: { id: record.id } } }
function emptyInput(record: RequestRecord | RequestTurn) { return isTurn(record) ? t('requestRecords.noInput') : t(contentEmptyState(record, 'input').message) }
function association(record: RequestRecord | RequestTurn): string {
  if (isTurn(record)) return ''
  const value = record.association_state ?? record.metadata.association_state
  return typeof value === 'string' && ['pending', 'unlinked', 'conflict', 'historical'].includes(value) ? t('requestRecords.associations.' + value) : ''
}
function query(): RequestRecordQuery {
  const value = filters.value
  return { page_size: value.size, started_after: periodStart, user_id: value.user || undefined, model: value.model || undefined, state: value.state || undefined, retention: value.retention || undefined, search: value.search || undefined, ...(props.turns ? {} : { association: 'unlinked' as const, history: value.history }) }
}
watch(filters, (value, previous) => {
  if (refreshing) return
  if (value.period !== previous.period) periodStart = recordPeriodStart(value.period)
  void apply(query())
})
async function loadMetadata() {
  if (!props.active) return
  metadataController?.abort(); const controller = new AbortController(); metadataController = controller
  try {
    const result = await (props.turns ? requestTurnsAPI.filters(controller.signal) : requestRecordsAPI.filters(controller.signal))
    if (!controller.signal.aborted) { choices.value = result; metadataError.value = '' }
  } catch { if (!controller.signal.aborted) metadataError.value = t('requestRecords.filtersFailed') }
}
async function refresh(search = filters.value.search) {
  refreshing = true
  const changed = search !== filters.value.search
  if (changed) filters.value = { ...filters.value, search }
  periodStart = recordPeriodStart(filters.value.period)
  await nextTick(); refreshing = false
  if (changed) void apply(query()); else void reload(query())
  void loadMetadata()
}
function saved() { retentionRecord.value = null; void reload() }
watch(active, value => { if (value) void loadMetadata(); else { metadataController?.abort(); retentionRecord.value = null } }, { immediate: true })
onMounted(() => { void apply(query()); expiryTimer = setInterval(() => { currentTime.value = Date.now(); if (retentionRecord.value?.expires_at && new Date(retentionRecord.value.expires_at).getTime() <= currentTime.value) retentionRecord.value = null }, 1000) })
onBeforeUnmount(() => { metadataController?.abort(); clearInterval(expiryTimer) })
</script>

<template>
  <section class="content-list" :data-list="turns ? 'turns' : 'unlinked'">
    <RequestContentFilters v-model="filters" :choices="choices" :loading="loading" :turns="turns" @refresh="refresh" />
    <p v-if="!turns" class="text-xs leading-6 text-gray-500">{{ t('requestRecords.unlinkedHint') }}</p>
    <p v-if="metadataError" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ metadataError }}</p>
    <div v-if="error" role="alert" class="flex items-center justify-between gap-3 rounded-xl bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20"><span>{{ requestError(error, t('requestRecords.loadFailed')) }}</span><button type="button" class="underline" @click="refresh()">{{ t('requestRecords.retry') }}</button></div>
    <div class="record-card" :aria-busy="loading">
      <div v-if="loading && !rows.length" role="status" class="empty-state">{{ t('requestRecords.loading') }}</div>
      <template v-else>
        <div class="record-table-head"><span>{{ t('requestRecords.input') }}</span><span>{{ t('requestRecords.userKey') }}</span><span>{{ t('requestRecords.modelEffort') }}</span><span>{{ t('requestRecords.time') }}</span><span>{{ t('requestRecords.state') }}</span><span>{{ t('requestRecords.actions') }}</span></div>
        <article v-for="record in rows" :key="record.id" class="record-row" :data-turn-id="isTurn(record) ? record.id : undefined" :data-record-id="isTurn(record) ? undefined : record.id">
          <RouterLink :to="detailLink(record)" class="input-preview"><p>{{ record.input_preview || emptyInput(record) }}</p><span class="mt-2 block truncate font-mono text-xs text-gray-400">{{ isTurn(record) ? record.turn_uid : record.request_id || record.capture_id }}</span></RouterLink>
          <div class="user-cell"><p>{{ record.user_name }}</p><p class="secondary">{{ record.api_key_name || '—' }}</p></div>
          <div class="model-cell"><p>{{ record.requested_model || t('requestRecords.unknown') }}</p><span v-if="record.requested_reasoning_effort" class="effort">{{ record.requested_reasoning_effort }}</span></div>
          <div class="time-cell text-xs leading-6 text-gray-500">{{ recordDate(record.started_at, locale) }}</div>
          <div class="state-cell"><RequestRecordState :state="isTurn(record) ? record.execution_state : record.request_state" :evidence="isTurn(record) ? record.completion_evidence : undefined" /><p v-if="record.capture_state !== 'complete'" class="secondary">{{ t('requestRecords.captures.' + record.capture_state) }}</p><p v-if="!turns && association(record)" class="secondary">{{ association(record) }}</p></div>
          <div class="row-actions"><RouterLink :to="detailLink(record)" class="row-action"><Icon name="document" size="sm" aria-hidden="true" />{{ t('requestRecords.detail') }}</RouterLink><button type="button" class="row-action" @click="retentionRecord = record"><Icon name="clock" size="sm" aria-hidden="true" />{{ t('requestRecords.retention') }}</button></div>
        </article>
        <div v-if="!rows.length && !error" class="empty-state"><p class="font-medium text-gray-800 dark:text-gray-200">{{ t('requestRecords.empty') }}</p><p class="mt-2 text-xs">{{ t('requestRecords.emptyHint') }}</p></div>
      </template>
      <RequestRecordPagination :page="page" :total="total" :total-pages="totalPages" :page-size="filters.size" :loading="loading" :count-key="turns ? 'requestRecords.totalTurns' : 'requestRecords.totalCalls'" @page="goToPage" @page-size="filters = { ...filters, size: $event }" />
    </div>
    <RequestRecordRetentionDialog :record="retentionRecord" :save-record="turns ? requestTurnsAPI.retention : undefined" @close="retentionRecord = null" @saved="saved" @stale="reload()" />
  </section>
</template>

<style scoped>
.content-list { @apply flex min-w-0 flex-col gap-4; }
.record-card { @apply overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800; }
.record-table-head,.record-row { display:grid;grid-template-columns:minmax(220px,1fr) 125px 145px 132px 110px 88px;gap:16px;align-items:center; }
.record-table-head { @apply bg-gray-50/80 px-5 py-4 text-xs text-gray-500 dark:bg-dark-800/80 dark:text-gray-400; }
.record-row { @apply border-b border-gray-100 px-5 py-6 text-sm hover:bg-gray-50/50 dark:border-dark-700 dark:hover:bg-dark-700/30;min-height:110px; }
.input-preview { @apply min-w-0 text-gray-900 hover:text-primary-600 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:text-gray-100; }
.input-preview > p { @apply line-clamp-2 whitespace-pre-line break-words leading-7;overflow-wrap:anywhere; }
.user-cell,.model-cell { min-width:0;overflow-wrap:anywhere; }
.secondary { @apply mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400; }
.effort { @apply mt-1 inline-block rounded-md bg-gray-100 px-2 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300; }
.row-actions { @apply flex items-center gap-1; }
.row-action { @apply flex min-h-11 min-w-10 flex-col items-center justify-center gap-1 rounded-lg text-xs text-gray-500 hover:bg-primary-50 hover:text-primary-700 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:text-gray-400 dark:hover:bg-dark-700; }
.empty-state { @apply px-4 py-20 text-center text-sm text-gray-500; }
@media(max-width:1280px) { .record-table-head,.record-row {grid-template-columns:minmax(180px,1fr) 100px 120px 110px 85px;gap:10px}.record-table-head>span:nth-child(4),.time-cell{display:none} }
@media(max-width:800px) {
  .record-table-head {display:none}.record-row {grid-template-columns:minmax(0,1fr) 110px 85px;gap:12px;padding:20px 16px}
  .input-preview {grid-column:1/-1}.model-cell{grid-column:1/-1;grid-row:3;display:flex;align-items:center;gap:8px}.effort{margin-top:0}
}
@media(max-width:380px){.record-row{grid-template-columns:minmax(0,1fr) 88px}.state-cell{grid-column:1}.row-actions{grid-column:2;grid-row:2 / 4}.model-cell{grid-column:1/-1;grid-row:4}}
</style>
