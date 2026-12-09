<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import RequestRecordState from './components/RequestRecordState.vue'
import RequestRecordRetentionDialog from './components/RequestRecordRetentionDialog.vue'
import RequestTurnSource from './components/RequestTurnSource.vue'
import RequestTurnCandidates from './components/RequestTurnCandidates.vue'
import RequestTurnCalls from './components/RequestTurnCalls.vue'
import { requestTurnsAPI, type RequestTurn } from '@/api/admin/requestTurns'
import type { RetentionTarget } from '@/api/admin/requestRecords'
import { useRequestTurnDetail } from './useRequestTurnDetail'
import { errorStatus, recordDate, requestError } from './utils'

const { t, locale } = useI18n(), route = useRoute(), router = useRouter()
const turnId = computed(() => String(route.params.turnId))
const { detail, loading, error, missing, expire, armExpiry, load } = useRequestTurnDetail(turnId)
const turn = computed(() => detail.value?.turn)
const retentionRecord = shallowRef<RequestTurn | null>(null), showDelete = shallowRef(false), deleting = shallowRef(false), deleteError = shallowRef(''), changed = shallowRef(false)
let mounted = true
function sourceChanged() { changed.value = true; retentionRecord.value = null; showDelete.value = false; void load() }
function refresh() { changed.value = false; retentionRecord.value = null; showDelete.value = false; void load() }
function saved(value: RetentionTarget) { if (detail.value?.turn.id === value.id) detail.value = { ...detail.value, turn: { ...detail.value.turn, ...value } }; retentionRecord.value = null; armExpiry() }
function expired() { retentionRecord.value = null; showDelete.value = false; expire() }
async function remove() {
  if (!turn.value || deleting.value) return
  const id = turn.value.id
  deleting.value = true; deleteError.value = ''
  try {
    await requestTurnsAPI.delete(id)
    if (!mounted || turnId.value !== id) return
    expired(); await router.push({ name: 'AdminRequestRecords' })
  } catch (cause) {
    if (!mounted || turnId.value !== id) return
    if (errorStatus(cause) === 404) expired(); else deleteError.value = requestError(cause, t('requestRecords.saveFailed'))
  } finally { deleting.value = false }
}
watch(turnId, () => { retentionRecord.value = null; showDelete.value = false; changed.value = false; deleteError.value = '' })
watch(missing, value => { if (value) { retentionRecord.value = null; showDelete.value = false } })
onBeforeUnmount(() => { mounted = false })
</script>

<template>
  <section class="turn-detail space-y-5">
    <div class="flex items-center justify-between gap-3">
      <RouterLink :to="{ name: 'AdminRequestRecords' }" class="inline-flex min-h-11 items-center gap-2 text-sm text-primary-700 dark:text-primary-300"><Icon name="chevronLeft" size="sm" aria-hidden="true" />{{ t('requestRecords.back') }}</RouterLink>
      <button type="button" class="btn btn-secondary min-h-11 min-w-11" :disabled="loading" :aria-label="t('requestRecords.refresh')" @click="refresh"><Icon name="refresh" size="md" :class="loading ? 'motion-safe:animate-spin' : ''" aria-hidden="true" /></button>
    </div>
    <p v-if="changed" role="status" class="rounded-xl bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ t('requestRecords.sourceChanged') }}</p>
    <div v-if="loading" role="status" class="card p-12 text-center text-sm text-gray-500">{{ t('requestRecords.loading') }}</div>
    <div v-else-if="missing" role="status" class="card p-12 text-center">{{ t('requestRecords.missing') }}</div>
    <div v-else-if="error" role="alert" class="card p-8 text-center text-red-600"><p>{{ requestError(error, t('requestRecords.loadFailed')) }}</p><button type="button" class="mt-4 underline" @click="refresh">{{ t('requestRecords.retry') }}</button></div>
    <template v-else-if="detail && turn">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm text-gray-600 dark:text-gray-300"><span class="font-medium text-gray-900 dark:text-gray-100">{{ turn.user_name }}</span><span>{{ turn.api_key_name }}</span><span>{{ turn.requested_model || t('requestRecords.unknown') }}</span><span v-if="turn.requested_reasoning_effort" class="rounded-md bg-gray-100 px-2 py-0.5 text-xs dark:bg-dark-700">{{ turn.requested_reasoning_effort }}</span><time class="text-xs text-gray-400">{{ recordDate(turn.started_at, locale) }}</time><RequestRecordState :state="turn.execution_state" :evidence="turn.completion_evidence" /></div>
      <p v-if="turn.capture_state !== 'complete'" class="text-xs leading-6 text-amber-700 dark:text-amber-300">{{ t('requestRecords.captures.' + turn.capture_state) }} · {{ t('requestRecords.incomplete') }}</p>
      <RequestTurnSource v-if="detail.input" :turn-id="turn.id" :content-version="detail.content_version" direction="input" :source="detail.input" @expired="expired" @changed="sourceChanged" />
      <section v-else class="empty-content"><h2>{{ t('requestRecords.input') }}</h2><p>{{ t('requestRecords.noInput') }}</p></section>
      <div v-if="detail.final_output" class="space-y-2" data-final-output><p class="text-xs text-gray-500">{{ t('requestRecords.evidence.' + detail.final_output.evidence) }}</p><RequestTurnSource :turn-id="turn.id" :content-version="detail.content_version" direction="output" :source="detail.final_output" @expired="expired" @changed="sourceChanged" /></div>
      <section v-else class="empty-content" data-no-final><h2>{{ t('requestRecords.output') }}</h2><p>{{ t(turn.execution_state === 'waiting_tool' || turn.execution_state === 'in_progress' ? 'requestRecords.waitingFinal' : 'requestRecords.noConfirmedFinal') }}</p></section>
      <div v-if="detail.unconfirmed_output" class="space-y-2" data-unconfirmed-output><p class="text-xs leading-6 text-amber-700 dark:text-amber-300">{{ t('requestRecords.unconfirmedHint') }}</p><RequestTurnSource :turn-id="turn.id" :content-version="detail.content_version" direction="output" :source="detail.unconfirmed_output" :title="t('requestRecords.unconfirmedOutput')" @expired="expired" @changed="sourceChanged" /></div>
      <RequestTurnCandidates v-if="!detail.final_output && !detail.unconfirmed_output && detail.output_candidates?.length" :key="turn.id + ':' + detail.content_version" :turn-id="turn.id" :content-version="detail.content_version" :initial="detail.output_candidates" :next-cursor="detail.output_candidates_next_cursor" :has-more="detail.output_candidates_has_more" @expired="expired" @changed="sourceChanged" />
      <RequestTurnCalls :key="turn.id + ':' + detail.content_version" :turn-id="turn.id" :count="turn.call_count" :tool-count="turn.tool_call_count" @expired="expired" />
      <div class="retention-footer">
        <div class="min-w-0"><p class="text-sm">{{ t('requestRecords.retentionTitle') }} · {{ turn.expires_at ? recordDate(turn.expires_at, locale) : t('requestRecords.permanent') }}</p><p class="mt-1 text-xs leading-6 text-gray-500">{{ t('requestRecords.turnRetentionHint') }}</p></div>
        <div class="flex shrink-0 gap-2"><button type="button" class="btn btn-secondary" @click="retentionRecord = turn">{{ t('requestRecords.adjustRetention') }}</button><button type="button" class="btn btn-danger" @click="showDelete = true; deleteError = ''">{{ t('requestRecords.deleteTurn') }}</button></div>
      </div>
    </template>
    <RequestRecordRetentionDialog :record="retentionRecord" :save-record="requestTurnsAPI.retention" @close="retentionRecord = null" @saved="saved" @stale="load" />
    <BaseDialog :show="showDelete" :title="t('requestRecords.deleteTurnTitle')" width="narrow" :close-on-escape="!deleting" :show-close-button="!deleting" @close="showDelete = false"><p class="text-sm leading-7 text-gray-600 dark:text-gray-300">{{ t('requestRecords.deleteTurnMessage') }}</p><p v-if="deleteError" role="alert" class="mt-3 text-sm text-red-600">{{ deleteError }}</p><template #footer><button type="button" class="btn btn-secondary" :disabled="deleting" @click="showDelete = false">{{ t('requestRecords.cancel') }}</button><button type="button" class="btn btn-danger" :disabled="deleting" @click="remove">{{ t('requestRecords.deleteTurn') }}</button></template></BaseDialog>
  </section>
</template>
<style scoped>
.turn-detail { @apply mx-auto w-full;max-width:1200px; }
.empty-content { @apply rounded-2xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800; }
.empty-content h2 { @apply text-sm font-medium; }.empty-content p { @apply mt-3 text-sm leading-7 text-gray-500; }
.retention-footer { @apply flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800; }
@media(max-width:480px){.retention-footer>div:last-child{flex-wrap:wrap;flex-shrink:1}}
</style>
