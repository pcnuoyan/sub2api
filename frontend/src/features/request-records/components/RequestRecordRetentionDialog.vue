<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { requestRecordsAPI, type RetentionTarget, type RetentionUpdate } from '@/api/admin/requestRecords'
import { dateTimeInput, errorStatus, managedTurnId, recordDate, requestError } from '../utils'
const props = defineProps<{ record: RetentionTarget | null; saveRecord?: (id: string, payload: RetentionUpdate) => Promise<RetentionTarget> }>()
const emit = defineEmits<{ close: []; saved: [record: RetentionTarget]; stale: [] }>()
const { t, locale } = useI18n()
const mode = shallowRef<RetentionUpdate['mode']>('default'), days = shallowRef<number | string>(7), date = shallowRef('')
const busy = shallowRef(false), error = shallowRef('')
const managedId = shallowRef<string | null>(null)
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
let initialMode: RetentionUpdate['mode'] = 'default', initialDate = ''
watch(() => props.record, record => {
  if (!record) return
  initialMode = record.retention_source === 'default' ? 'default' : record.expires_at === null ? 'permanent' : 'date'
  initialDate = record.expires_at ? dateTimeInput(record.expires_at) : ''
  mode.value = initialMode; date.value = initialDate; days.value = 7; error.value = ''; managedId.value = null
}, { immediate: true })
const expiryLabel = computed(() => props.record?.expires_at ? recordDate(props.record.expires_at, locale.value) : t('requestRecords.permanent'))
async function save() {
  if (!props.record || busy.value) return
  if (mode.value === initialMode && (mode.value !== 'date' || date.value === initialDate)) { emit('close'); return }
  const payload: RetentionUpdate = { version: props.record.retention_version, mode: mode.value }
  if (mode.value === 'days') {
    if (!Number.isInteger(Number(days.value)) || Number(days.value) < 1 || Number(days.value) > 36500) { error.value = t('requestRecords.invalidDays'); return }
    payload.days = Number(days.value)
  }
  if (mode.value === 'date') {
    const timestamp = new Date(date.value)
    if (!Number.isFinite(timestamp.getTime()) || timestamp.getTime() <= Date.now()) { error.value = t('requestRecords.futureDate'); return }
    payload.expires_at = timestamp.toISOString()
  }
  busy.value = true; error.value = ''
  const id = props.record.id
  try { const record = await (props.saveRecord ?? requestRecordsAPI.retention)(id, payload); if (props.record?.id !== id) return; emit('saved', record); emit('close') }
  catch (cause) {
    if (props.record?.id !== id) return
    managedId.value = managedTurnId(cause)
    if (managedId.value) { error.value = t('requestRecords.turnManaged'); return }
    const status = errorStatus(cause)
    error.value = status === 409 ? t('requestRecords.conflict') : status === 404 ? t('requestRecords.missing') : requestError(cause, t('requestRecords.saveFailed'))
    if (status === 409 || status === 404) emit('stale')
  } finally { busy.value = false }
}
</script>

<template>
  <BaseDialog :show="!!record" :title="t('requestRecords.adjustRetention')" :close-on-escape="!busy" :show-close-button="!busy" @close="emit('close')">
    <form id="request-content-retention" class="space-y-3" @submit.prevent="save">
      <div class="rounded-xl bg-gray-50 p-3 text-sm dark:bg-dark-800"><p>{{ record?.user_name }} · {{ record?.requested_model || t('requestRecords.unknown') }}</p><p class="mt-1 text-xs text-gray-500">{{ expiryLabel }}</p></div>
      <fieldset :disabled="busy" class="space-y-3">
        <label class="choice"><span><input v-model="mode" type="radio" value="days" />{{ t('requestRecords.keepDays') }}</span><div v-if="mode === 'days'" class="mt-3 flex items-center gap-3"><input v-model="days" type="number" min="1" max="36500" step="1" required class="input" :aria-label="t('requestRecords.keepDays')" /><span class="shrink-0 text-sm">{{ t('requestRecords.days') }}</span></div></label>
        <label class="choice"><span><input v-model="mode" type="radio" value="date" />{{ t('requestRecords.keepDate') }}</span><div v-if="mode === 'date'" class="mt-3"><input v-model="date" type="datetime-local" step="1" required class="input" :aria-label="t('requestRecords.keepDate')" /><p class="mt-2 text-xs text-gray-500">{{ t('requestRecords.localTimezone', { timezone }) }}</p></div></label>
        <label class="choice"><span><input v-model="mode" type="radio" value="permanent" />{{ t('requestRecords.permanent') }}</span></label>
        <label class="choice"><span><input v-model="mode" type="radio" value="default" />{{ t('requestRecords.restoreDefault') }}</span><p class="mt-2 text-xs leading-6 text-gray-500">{{ t('requestRecords.restoreHint') }}</p></label>
      </fieldset>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      <RouterLink v-if="managedId" :to="{ name: 'AdminRequestTurnDetail', params: { turnId: managedId } }" class="inline-flex text-sm text-primary-700 underline" @click="emit('close')">{{ t('requestRecords.viewTurn') }}</RouterLink>
    </form>
    <template #footer><button class="btn btn-secondary" :disabled="busy" @click="emit('close')">{{ t('requestRecords.cancel') }}</button><button type="submit" form="request-content-retention" class="btn btn-primary" :disabled="busy">{{ t(busy ? 'requestRecords.saving' : 'requestRecords.save') }}</button></template>
  </BaseDialog>
</template>

<style scoped>
.choice { @apply block rounded-xl border border-gray-200 p-3 text-sm dark:border-dark-600; }
.choice > span { @apply flex items-center gap-2; }
.choice input[type=radio] { @apply accent-primary-600; }
.choice:has(input[type=radio]:checked) { @apply border-primary-400 bg-primary-50/40 dark:bg-primary-900/10; }
</style>
