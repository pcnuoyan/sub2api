<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import RequestRecordState from './components/RequestRecordState.vue'
import RequestContentPanel from './components/RequestContentPanel.vue'
import RequestRecordRetentionDialog from './components/RequestRecordRetentionDialog.vue'
import { requestRecordsAPI, type RequestRecord, type RequestRecordDetail, type RetentionTarget } from '@/api/admin/requestRecords'
import { contentEmptyState, errorStatus, managedTurnId, recordDate, recordTurnId, requestError } from './utils'

const { t, locale } = useI18n(), route = useRoute(), router = useRouter()
const detail = shallowRef<RequestRecordDetail | null>(null), loading = shallowRef(false), error = shallowRef(''), missing = shallowRef(false)
const retentionRecord = shallowRef<RequestRecord | null>(null), showDelete = shallowRef(false), deleting = shallowRef(false), deleteError = shallowRef('')
const managedId = shallowRef<string | null>(null)
let controller: AbortController | undefined, generation = 0, expiryTimer: ReturnType<typeof setTimeout> | undefined, mounted = true
const record = computed(() => detail.value?.record)
const ownerTurnId = computed(() => record.value ? recordTurnId(record.value) : null)
const inputEmpty = computed(() => record.value ? contentEmptyState(record.value, 'input') : null)
const outputEmpty = computed(() => record.value ? contentEmptyState(record.value, 'output') : null)
const fields = computed(() => record.value ? [
  ['user', record.value.user_name], ['apiKey', record.value.api_key_name], ['account', record.value.account_name], ['group', record.value.group_name],
  ['requestedModel', record.value.requested_model], ['actualModel', record.value.upstream_model], ['requestedEffort', record.value.requested_reasoning_effort], ['actualEffort', record.value.reasoning_effort],
  ['duration', record.value.duration_ms === null ? null : `${record.value.duration_ms} ms`], ['firstToken', record.value.first_token_ms === null ? null : `${record.value.first_token_ms} ms`],
  ['transport', `${record.value.transport.toUpperCase()}${record.value.transport === 'http' && record.value.stream ? ' · SSE' : ''}`], ['httpStatus', record.value.http_status?.toString()], ['captureState', t(`requestRecords.captures.${record.value.capture_state}`)]
] : [])
const identifiers = computed(() => record.value ? [
  ['captureId', record.value.capture_id], ['requestId', record.value.request_id], ['clientRequestId', record.value.client_request_id], ['upstreamResponseId', record.value.upstream_response_id], ['endpoint', record.value.endpoint], ['sessionId', record.value.session_id]
] : [])
function expire() {
  controller?.abort(); generation++; detail.value = null; missing.value = true; loading.value = false; retentionRecord.value = null; showDelete.value = false
  clearTimeout(expiryTimer)
}
function armExpiry() {
  clearTimeout(expiryTimer)
  if (!record.value?.expires_at) return
  const remaining = new Date(record.value.expires_at).getTime() - Date.now()
  if (remaining <= 0) { expire(); return }
  expiryTimer = setTimeout(armExpiry, Math.min(remaining, 2147483647))
}
async function load() {
  controller?.abort(); const current = new AbortController(); controller = current
  const request = ++generation; loading.value = true; error.value = ''; missing.value = false; detail.value = null; clearTimeout(expiryTimer)
  try {
    const result = await requestRecordsAPI.detail(String(route.params.id), current.signal)
    if (request !== generation) return
    detail.value = result; armExpiry()
  } catch (cause) {
    if (request !== generation || current.signal.aborted) return
    if (errorStatus(cause) === 404) missing.value = true
    else error.value = requestError(cause, t('requestRecords.loadFailed'))
  } finally { if (request === generation) loading.value = false }
}
function saved(value: RetentionTarget) { if (detail.value?.record.id === value.id) detail.value = { ...detail.value, record: { ...detail.value.record, ...value } }; retentionRecord.value = null; armExpiry() }
async function remove() {
  if (deleting.value || !record.value) return
  const id = record.value.id
  deleting.value = true; deleteError.value = ''; managedId.value = null
  try {
    await requestRecordsAPI.delete(id)
    if (!mounted || String(route.params.id) !== id) return
    detail.value = null; showDelete.value = false; await router.push({ name: 'AdminRequestRecords' })
  } catch (cause) {
    if (!mounted || String(route.params.id) !== id) return
    managedId.value = managedTurnId(cause)
    if (managedId.value) { deleteError.value = t('requestRecords.turnManaged'); return }
    if (errorStatus(cause) === 404) expire(); else deleteError.value = requestError(cause, t('requestRecords.saveFailed'))
  }
  finally { deleting.value = false }
}
watch(() => route.params.id, load, { immediate: true })
onBeforeUnmount(() => { mounted = false; controller?.abort(); generation++; detail.value = null; clearTimeout(expiryTimer) })
</script>

<template>
  <section class="space-y-5">
    <div class="flex flex-wrap items-center gap-3">
      <RouterLink :to="{ name: 'AdminRequestRecords' }" class="inline-flex items-center gap-2 text-sm text-primary-700 dark:text-primary-300"><Icon name="chevronLeft" size="sm" aria-hidden="true" />{{ t('requestRecords.back') }}</RouterLink>
      <div class="ml-auto flex items-center gap-2"><RequestRecordState v-if="record" :state="record.request_state" /><button type="button" class="btn btn-secondary" :disabled="loading" :aria-label="t('requestRecords.refresh')" @click="load"><Icon name="refresh" size="md" :class="loading ? 'motion-safe:animate-spin' : ''" aria-hidden="true" /></button><button v-if="record" type="button" class="btn btn-secondary" @click="retentionRecord = record"><Icon name="clock" size="sm" aria-hidden="true" />{{ t('requestRecords.retentionTitle') }}</button><button v-if="record" type="button" class="btn btn-danger" @click="showDelete = true">{{ t('requestRecords.delete') }}</button></div>
    </div>
    <div v-if="loading" role="status" class="card p-12 text-center text-sm text-gray-500">{{ t('requestRecords.loading') }}</div>
    <div v-else-if="missing" role="status" class="card p-12 text-center">{{ t('requestRecords.missing') }}</div>
    <div v-else-if="error" role="alert" class="card p-8 text-center text-red-600"><p>{{ error }}</p><button type="button" class="mt-4 underline" @click="load">{{ t('requestRecords.retry') }}</button></div>
    <template v-else-if="detail && record">
      <RouterLink v-if="ownerTurnId" :to="{ name: 'AdminRequestTurnDetail', params: { turnId: ownerTurnId } }" class="inline-flex min-h-11 items-center text-sm text-primary-700 underline dark:text-primary-300">{{ t('requestRecords.viewTurn') }}</RouterLink>
      <p class="text-xs text-gray-500">{{ record.user_name }} · {{ record.requested_model || t('requestRecords.unknown') }} · {{ recordDate(record.started_at, locale) }}</p>
      <p v-if="record.capture_state !== 'complete'" role="status" class="rounded-xl bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ t(`requestRecords.captures.${record.capture_state}`) }} · {{ t('requestRecords.incomplete') }}<span v-if="record.capture_issue_code" class="ml-2 text-xs" :title="record.capture_issue_code">{{ record.capture_issue_code === 'unsupported_input' ? t('requestRecords.unsupportedInputIssue') : record.capture_issue_code }}</span></p>
      <div class="detail-grid">
        <div class="min-w-0 space-y-5"><RequestContentPanel :record-id="record.id" direction="input" :initial="detail.input" :empty-message="inputEmpty ? t(inputEmpty.message) : undefined" :empty-hint="inputEmpty?.hint ? t(inputEmpty.hint) : undefined" @expired="expire" @reload="load" /><RequestContentPanel :record-id="record.id" direction="output" :title="t('requestRecords.callOutput')" :initial="detail.output" :empty-message="outputEmpty ? t(outputEmpty.message) : undefined" :empty-hint="outputEmpty?.hint ? t(outputEmpty.hint) : undefined" @expired="expire" @reload="load" /><p class="flex items-start gap-2 text-xs leading-6 text-gray-500"><Icon name="shield" size="sm" class="mt-1 shrink-0" aria-hidden="true" />{{ t('requestRecords.privacyNote') }}</p></div>
        <aside class="min-w-0 space-y-5">
          <section class="info-card"><h2>{{ t('requestRecords.callInfo') }}</h2><div class="p-5"><dl class="facts"><template v-for="[key, value] in fields" :key="key"><dt>{{ t(`requestRecords.${key}`) }}</dt><dd>{{ value || t('requestRecords.unknown') }}</dd></template></dl><details class="mt-5"><summary class="cursor-pointer text-xs text-primary-700 dark:text-primary-300">{{ t('requestRecords.moreInfo') }}</summary><dl class="facts mt-4"><template v-for="[key,value] in identifiers" :key="key"><dt>{{ t(`requestRecords.${key}`) }}</dt><dd class="font-mono">{{ value || t('requestRecords.notStored') }}</dd></template></dl></details></div></section>
          <section class="info-card"><h2>{{ t('requestRecords.retentionTitle') }}</h2><div class="space-y-3 p-5"><p class="text-sm font-medium">{{ record.expires_at ? recordDate(record.expires_at, locale) : t('requestRecords.permanent') }}</p><p class="text-xs leading-6 text-gray-500">{{ !record.expires_at ? t('requestRecords.retentionPermanentHint') : record.retention_source === 'default' ? t('requestRecords.retentionDefaultHint', { days: record.default_retention_days }) : t('requestRecords.retentionCustomHint') }}</p><button type="button" class="btn btn-secondary w-full" @click="retentionRecord = record">{{ t('requestRecords.adjustRetention') }}</button></div></section>
        </aside>
      </div>
    </template>
    <RequestRecordRetentionDialog :record="retentionRecord" @close="retentionRecord = null" @saved="saved" @stale="load" />
    <BaseDialog :show="showDelete" :title="t('requestRecords.deleteTitle')" width="narrow" :close-on-escape="!deleting" :show-close-button="!deleting" @close="showDelete = false"><p class="text-sm leading-7 text-gray-600 dark:text-gray-300">{{ t('requestRecords.deleteMessage') }}</p><p v-if="deleteError" role="alert" class="mt-3 text-sm text-red-600">{{ deleteError }}</p><RouterLink v-if="managedId" :to="{ name: 'AdminRequestTurnDetail', params: { turnId: managedId } }" class="inline-flex min-h-11 items-center text-sm text-primary-700 underline" @click="showDelete = false">{{ t('requestRecords.viewTurn') }}</RouterLink><template #footer><button type="button" class="btn btn-secondary" :disabled="deleting" @click="showDelete = false">{{ t('requestRecords.cancel') }}</button><button type="button" class="btn btn-danger" :disabled="deleting" @click="remove">{{ t('requestRecords.delete') }}</button></template></BaseDialog>
  </section>
</template>

<style scoped>
.detail-grid {display:grid;grid-template-columns:minmax(0,1fr) 320px;gap:24px;align-items:start}
.info-card { @apply overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800; }
.info-card h2 { @apply border-b border-gray-100 bg-gray-50/70 px-5 py-4 text-sm font-medium dark:border-dark-700 dark:bg-dark-800; }
.facts {display:grid;grid-template-columns:100px minmax(0,1fr);gap:12px; @apply text-xs leading-5;}
.facts dt { @apply text-gray-500 dark:text-gray-400; }
.facts dd {overflow-wrap:anywhere; @apply text-gray-800 dark:text-gray-200;}
@media (max-width:1100px){.detail-grid{grid-template-columns:1fr}}
</style>
