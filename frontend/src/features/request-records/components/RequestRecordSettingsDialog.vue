<script setup lang="ts">
import { computed, reactive, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { requestRecordsAPI, type RequestContentConfig } from '@/api/admin/requestRecords'
import { requestError } from '../utils'
const props = defineProps<{ show: boolean; config: RequestContentConfig }>()
const emit = defineEmits<{ close: []; saved: [config: RequestContentConfig] }>()
const { t } = useI18n()
const form = reactive({ enabled: false, permanent: false, days: 30 as number | string, capacity: 1024 as number | string })
const busy = shallowRef(false), error = shallowRef('')
watch(() => props.show, show => {
  if (!show) return
  form.enabled = props.config.enabled; form.permanent = props.config.retention_days === null
  form.days = props.config.retention_days ?? 30; form.capacity = (props.config.max_text_bytes ?? 1048576) / 1024
  error.value = ''
}, { immediate: true })
const invalidDays = computed(() => !form.permanent && (!Number.isInteger(Number(form.days)) || Number(form.days) < 1 || Number(form.days) > 36500))
const invalidCapacity = computed(() => !Number.isInteger(Number(form.capacity)) || Number(form.capacity) < 16 || Number(form.capacity) > 16384)
async function save() {
  if (busy.value) return
  if (invalidDays.value || invalidCapacity.value) { error.value = t(invalidDays.value ? 'requestRecords.invalidDays' : 'requestRecords.invalidCapacity'); return }
  busy.value = true; error.value = ''
  try {
    const config = await requestRecordsAPI.saveConfig({ version: 1, enabled: form.enabled, retention_days: form.permanent ? null : Number(form.days), max_text_bytes: Number(form.capacity) * 1024 })
    emit('saved', config); emit('close')
  } catch (cause) { error.value = requestError(cause, t('requestRecords.saveFailed')) }
  finally { busy.value = false }
}
</script>

<template>
  <BaseDialog :show="show" :title="t('requestRecords.settings')" :close-on-escape="!busy" :show-close-button="!busy" @close="emit('close')">
    <form id="request-content-settings" class="space-y-5" @submit.prevent="save">
      <label class="flex items-center justify-between gap-4 text-sm font-medium"><span>{{ t('requestRecords.recordSwitch') }}</span><input v-model="form.enabled" type="checkbox" class="h-5 w-5 accent-primary-600" :disabled="busy" /></label>
      <div class="space-y-3">
        <label for="record-default-days" class="block text-sm font-medium">{{ t('requestRecords.defaultDays') }}</label>
        <div class="flex items-center gap-3"><input id="record-default-days" v-model="form.days" type="number" class="input" min="1" max="36500" step="1" :disabled="busy || form.permanent" :required="!form.permanent" /><span class="shrink-0 text-sm text-gray-500">{{ t('requestRecords.days') }}</span></div>
        <label class="flex items-center gap-2 text-sm"><input v-model="form.permanent" type="checkbox" :disabled="busy" class="accent-primary-600" />{{ t('requestRecords.permanent') }}</label>
        <p class="text-xs leading-6 text-gray-500 dark:text-gray-400">{{ t('requestRecords.settingsHint') }}</p>
      </div>
      <details class="rounded-xl border border-gray-200 p-3 dark:border-dark-600">
        <summary class="cursor-pointer text-sm">{{ t('requestRecords.capacity') }}</summary>
        <label class="mt-3 flex items-center gap-3"><input v-model="form.capacity" type="number" :aria-label="t('requestRecords.capacity')" class="input" min="16" max="16384" step="1" :disabled="busy" required /><span class="text-sm">KiB</span></label>
        <p class="mt-2 text-xs leading-6 text-gray-500 dark:text-gray-400">{{ t('requestRecords.capacityHint') }}</p>
      </details>
      <div class="rounded-xl bg-gray-50 p-3 text-xs leading-6 text-gray-500 dark:bg-dark-800 dark:text-gray-400"><p>{{ t('requestRecords.privacyNote') }}</p><p>{{ t('requestRecords.scopeHint') }}</p></div>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    </form>
    <template #footer><button class="btn btn-secondary" :disabled="busy" @click="emit('close')">{{ t('requestRecords.cancel') }}</button><button type="submit" form="request-content-settings" class="btn btn-primary" :disabled="busy">{{ t(busy ? 'requestRecords.saving' : 'requestRecords.save') }}</button></template>
  </BaseDialog>
</template>
