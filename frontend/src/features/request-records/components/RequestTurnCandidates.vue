<script setup lang="ts">
import { onBeforeUnmount, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { requestTurnsAPI, type TurnOutputCandidate, type TurnSourceContent } from '@/api/admin/requestTurns'
import RequestTurnSource from './RequestTurnSource.vue'
import { errorStatus, recordDate, requestError, requestReason } from '../utils'

const props = defineProps<{ turnId: string; contentVersion: number; initial: TurnOutputCandidate[]; nextCursor?: string; hasMore?: boolean }>()
const emit = defineEmits<{ expired: []; changed: [] }>()
const { t, locale } = useI18n()
const candidates = shallowRef(props.initial ?? []), cursor = shallowRef(props.nextCursor ?? ''), moreAvailable = shallowRef(props.hasMore ?? false)
const selected = shallowRef<TurnSourceContent | null>(null), selectedId = shallowRef(''), loading = shallowRef(false), error = shallowRef(''), loadingMore = shallowRef(false)
let controller: AbortController | undefined, listController: AbortController | undefined, generation = 0
function failure(cause: unknown) {
  if (errorStatus(cause) === 404) { selected.value = null; candidates.value = []; emit('expired') }
  else if (requestReason(cause) === 'CONTENT_SOURCE_CHANGED') { selected.value = null; candidates.value = []; emit('changed') }
  else error.value = requestError(cause, t('requestRecords.loadFailed'))
}
async function choose(id: string) {
  controller?.abort(); const current = new AbortController(); controller = current; const request = ++generation
  selectedId.value = id; selected.value = null; error.value = ''; loading.value = true
  try {
    const result = await requestTurnsAPI.contents(props.turnId, 'output', id, '', current.signal, props.contentVersion)
    if (request !== generation || current.signal.aborted) return
    if (result.record_id !== id) { emit('changed'); return }
    selected.value = result
  } catch (cause) { if (!current.signal.aborted && request === generation) failure(cause) }
  finally { if (request === generation) loading.value = false }
}
async function more() {
  if (loadingMore.value || !moreAvailable.value || !cursor.value) return
  const current = new AbortController(); listController = current; loadingMore.value = true
  try {
    const result = await requestTurnsAPI.candidates(props.turnId, cursor.value, current.signal)
    if (current.signal.aborted) return
    const ids = new Set(candidates.value.map(item => item.record_id))
    candidates.value = [...candidates.value, ...result.items.filter(item => !ids.has(item.record_id))]
    cursor.value = result.next_cursor; moreAvailable.value = result.has_more
  } catch (cause) { if (!current.signal.aborted) failure(cause) }
  finally { if (!current.signal.aborted) loadingMore.value = false }
}
onBeforeUnmount(() => { controller?.abort(); listController?.abort(); generation++; selected.value = null; candidates.value = [] })
</script>
<template>
  <section class="space-y-4 rounded-2xl border border-amber-200 bg-amber-50/30 p-5 dark:border-amber-900/50 dark:bg-amber-900/10">
    <div><h2 class="text-sm font-medium">{{ t('requestRecords.candidateTitle') }}</h2><p class="mt-2 text-xs leading-6 text-gray-500">{{ t('requestRecords.candidateHint') }}</p></div>
    <div class="flex flex-wrap gap-2"><button v-for="candidate in candidates" :key="candidate.record_id" type="button" class="candidate-button" :aria-pressed="selectedId === candidate.record_id" @click="choose(candidate.record_id)"><span>{{ t('requestRecords.candidateSource', { id: candidate.record_id }) }}</span><span class="text-xs text-gray-500">{{ recordDate(candidate.completed_at, locale) }} · {{ candidate.phase || t('requestRecords.unknown') }}</span></button></div>
    <button v-if="moreAvailable" type="button" class="btn btn-secondary" :disabled="loadingMore" @click="more">{{ t(loadingMore ? 'requestRecords.loading' : 'requestRecords.loadMore') }}</button>
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('requestRecords.loading') }}</p>
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    <RequestTurnSource v-if="selected" :turn-id="turnId" :content-version="contentVersion" direction="output" :source="selected" :title="t('requestRecords.unconfirmedOutput')" @expired="emit('expired')" @changed="emit('changed')" />
  </section>
</template>
<style scoped>
.candidate-button { @apply flex min-h-11 max-w-full flex-col items-start gap-1 rounded-xl border border-gray-200 bg-white px-3 py-2 text-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:border-dark-600 dark:bg-dark-800;overflow-wrap:anywhere; }
.candidate-button[aria-pressed=true] { @apply border-primary-400 bg-primary-50/50 text-primary-700 dark:bg-primary-900/20 dark:text-primary-300; }
</style>
