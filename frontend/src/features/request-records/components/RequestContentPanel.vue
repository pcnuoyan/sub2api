<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { requestRecordsAPI, type ContentDirection, type ContentPage, type ContentPart } from '@/api/admin/requestRecords'
import { appendContentParts, errorStatus, requestError, requestReason } from '../utils'
const props = defineProps<{ recordId: string; direction: ContentDirection; initial: ContentPage; emptyMessage?: string; emptyHint?: string; title?: string; loadPage?: (cursor: string, signal: AbortSignal) => Promise<ContentPage> }>()
const emit = defineEmits<{ expired: []; reload: [] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const parts = shallowRef<ContentPart[]>([]), cursor = shallowRef(''), hasMore = shallowRef(false)
const loading = shallowRef(false), error = shallowRef(''), copied = shallowRef(false)
const copyError = shallowRef('')
let controller: AbortController | undefined, generation = 0, copyGeneration = 0, copiedTimer: ReturnType<typeof setTimeout> | undefined
watch(() => [props.recordId, props.initial] as const, () => {
  controller?.abort(); generation++; parts.value = props.initial.items ?? []; cursor.value = props.initial.next_cursor; hasMore.value = props.initial.has_more; error.value = ''; loading.value = false; copied.value = false; clearTimeout(copiedTimer)
  copyGeneration++; copyError.value = ''
}, { immediate: true })
const loadedChars = computed(() => parts.value.reduce((sum, part) => sum + Array.from(part.text_content ?? '').length, 0))
async function more() {
  if (loading.value || !hasMore.value || !cursor.value) return
  controller?.abort(); controller = new AbortController(); const request = ++generation
  loading.value = true; error.value = ''
  try {
    const page = props.loadPage ? await props.loadPage(cursor.value, controller.signal) : await requestRecordsAPI.contents(props.recordId, props.direction, cursor.value, controller.signal)
    if (request !== generation) return
    parts.value = appendContentParts(parts.value, page.items ?? []); cursor.value = page.next_cursor; hasMore.value = page.has_more
  } catch (cause) {
    if (request !== generation || controller.signal.aborted) return
    if (errorStatus(cause) === 404) { parts.value = []; hasMore.value = false; cursor.value = ''; emit('expired'); return }
    if (requestReason(cause) === 'CONTENT_SOURCE_CHANGED' || (cause instanceof Error && cause.message.startsWith('CONTENT_'))) {
      parts.value = []; hasMore.value = false; cursor.value = ''; emit('reload'); return
    }
    error.value = cause instanceof Error && cause.message.startsWith('CONTENT_') ? t('requestRecords.contentChanged') : requestError(cause, t('requestRecords.loadFailed'))
  } finally { if (request === generation) loading.value = false }
}
async function copy() {
  const request = ++copyGeneration
  copyError.value = ''; copied.value = false; clearTimeout(copiedTimer)
  try {
    const text = parts.value.map(part => part.content_type === 'text' ? part.text_content ?? '' : `[${t(`requestRecords.media.${part.content_type}`)}]`).join('\n')
    const success = await copyToClipboard(text, t('requestRecords.copied'))
    if (request !== copyGeneration) return
    if (!success) { copyError.value = t('requestRecords.copyFailed'); return }
    copied.value = true; clearTimeout(copiedTimer); copiedTimer = setTimeout(() => { copied.value = false }, 1800)
  } catch { if (request === copyGeneration) copyError.value = t('requestRecords.copyFailed') }
}
onBeforeUnmount(() => { controller?.abort(); generation++; copyGeneration++; parts.value = []; clearTimeout(copiedTimer) })
</script>

<template>
  <section class="overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800">
    <header class="flex flex-wrap items-center gap-3 border-b border-gray-100 bg-gray-50/70 px-5 py-4 dark:border-dark-700 dark:bg-dark-800">
      <Icon :name="direction === 'input' ? 'document' : 'chat'" size="md" class="text-gray-500" aria-hidden="true" /><h2 class="text-sm font-medium">{{ title || t(`requestRecords.${direction}`) }}</h2>
      <span class="ml-auto text-xs text-gray-500">{{ t('requestRecords.loadedChars', { count: loadedChars }) }}</span>
      <button v-if="parts.length" type="button" class="rounded-lg p-2 text-gray-500 hover:bg-gray-100 dark:hover:bg-dark-700" :aria-label="t(hasMore ? 'requestRecords.copyLoaded' : 'requestRecords.copy')" :title="t(copied ? 'requestRecords.copied' : hasMore ? 'requestRecords.copyLoaded' : 'requestRecords.copy')" @click="copy"><Icon :name="copied ? 'check' : 'copy'" size="sm" aria-hidden="true" /></button>
    </header>
    <p v-if="copyError" role="alert" class="px-5 pt-3 text-sm text-red-600">{{ copyError }}</p>
    <div class="space-y-4 p-5 sm:p-6">
      <div v-for="part in parts" :key="part.part_index" class="content-part">
        <p v-if="part.content_type === 'text'" class="whitespace-pre-wrap break-words text-sm leading-7 text-gray-800 dark:text-gray-200" style="overflow-wrap:anywhere">{{ part.text_content }}</p>
        <span v-else class="inline-flex rounded-lg bg-gray-100 px-3 py-2 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300">{{ t('requestRecords.mediaOnly', { type: t(`requestRecords.media.${part.content_type}`) }) }}</span>
        <p v-if="part.is_truncated" class="mt-2 text-xs text-amber-700 dark:text-amber-300">{{ t('requestRecords.truncated') }}</p>
      </div>
      <div v-if="!parts.length" class="text-gray-500"><p class="text-sm">{{ emptyMessage || t('requestRecords.noContent') }}</p><p v-if="emptyHint" class="mt-2 text-xs leading-6">{{ emptyHint }}</p></div>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }} <button type="button" class="underline" @click="emit('reload')">{{ t('requestRecords.retry') }}</button></p>
      <button v-if="hasMore" type="button" class="btn btn-secondary" :disabled="loading" @click="more">{{ t(loading ? 'requestRecords.loading' : 'requestRecords.loadMore') }}</button>
    </div>
  </section>
</template>
