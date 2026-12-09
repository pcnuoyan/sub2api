<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import Select from '@/components/common/Select.vue'
import type { RequestRecordFilters } from '@/api/admin/requestRecords'
import type { ContentListFilters } from '../listFilters'
import type { RecordPeriod } from '../utils'

const props = defineProps<{ modelValue: ContentListFilters; choices: RequestRecordFilters; loading: boolean; turns: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: ContentListFilters]; refresh: [search: string] }>()
const { t } = useI18n()
const draftSearch = shallowRef(props.modelValue.search), composing = shallowRef(false)
let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(() => props.modelValue.search, value => { draftSearch.value = value })
const userOptions = computed(() => [{ value: '', label: t('requestRecords.allUsers') }, ...props.choices.users.map(user => ({ value: user.id, label: user.name }))])
const modelOptions = computed(() => [{ value: '', label: t('requestRecords.allModels') }, ...props.choices.models.map(model => ({ value: model, label: model }))])
const stateOptions = computed(() => [{ value: '', label: t('requestRecords.allStates') }, ...(props.turns ? ['in_progress', 'waiting_tool', 'completed', 'failed', 'interrupted', 'unknown'] : ['in_progress', 'completed', 'failed', 'interrupted', 'unknown']).map(state => ({ value: state, label: t('requestRecords.states.' + state) }))])
const retentionOptions = computed(() => [{ value: '', label: t('requestRecords.allRetention') }, { value: 'default', label: t('requestRecords.defaultRetention') }, { value: 'override', label: t('requestRecords.customRetention') }, { value: 'permanent', label: t('requestRecords.permanent') }])
const historyOptions = computed(() => ['all', 'new', 'historical'].map(value => ({ value, label: t('requestRecords.history.' + value) })))
const periods: { value: RecordPeriod; label: string }[] = [{ value: 'today', label: 'today' }, { value: '7', label: 'week' }, { value: '30', label: 'month' }, { value: 'all', label: 'all' }]
function update<K extends keyof ContentListFilters>(key: K, value: ContentListFilters[K]) { emit('update:modelValue', { ...props.modelValue, [key]: value }) }
function commitSearch() { clearTimeout(searchTimer); if (!composing.value && draftSearch.value.trim() !== props.modelValue.search) update('search', draftSearch.value.trim()) }
function onSearchInput(event: Event) { draftSearch.value = (event.target as HTMLInputElement).value; clearTimeout(searchTimer); if (!composing.value) searchTimer = setTimeout(commitSearch, 250) }
function beginComposition() { composing.value = true; clearTimeout(searchTimer) }
function endComposition(event: CompositionEvent) { composing.value = false; onSearchInput(event) }
function searchEnter(event: KeyboardEvent) { if (!event.isComposing && !composing.value) { event.preventDefault(); commitSearch() } }
function refresh() { clearTimeout(searchTimer); emit('refresh', composing.value ? props.modelValue.search : draftSearch.value.trim()) }
onBeforeUnmount(() => clearTimeout(searchTimer))
</script>

<template>
  <div class="space-y-4">
    <div class="filter-toolbar">
      <div class="search-field"><Icon name="search" size="md" class="search-icon" aria-hidden="true" /><input :value="draftSearch" type="search" class="input pl-10" :aria-label="t('requestRecords.search')" :placeholder="t(turns ? 'requestRecords.turnSearch' : 'requestRecords.search')" enterkeyhint="search" @input="onSearchInput" @compositionstart="beginComposition" @compositionend="endComposition" @keydown.enter="searchEnter" /></div>
      <Select :model-value="modelValue.user" :options="userOptions" :aria-label="t('requestRecords.user')" class="filter-select" searchable @update:model-value="update('user', String($event))" />
      <Select :model-value="modelValue.model" :options="modelOptions" :aria-label="t('requestRecords.requestedModel')" class="filter-select" searchable @update:model-value="update('model', String($event))" />
      <Select :model-value="modelValue.state" :options="stateOptions" :aria-label="t('requestRecords.state')" class="filter-select" @update:model-value="update('state', String($event))" />
      <Select :model-value="modelValue.retention" :options="retentionOptions" :aria-label="t('requestRecords.retentionTitle')" class="filter-select" @update:model-value="update('retention', String($event))" />
      <button type="button" class="reload-button" :title="t('requestRecords.refresh')" :aria-label="t('requestRecords.refresh')" :aria-busy="loading" :disabled="loading" @click="refresh"><Icon name="refresh" size="md" :class="loading ? 'motion-safe:animate-spin' : ''" aria-hidden="true" /></button>
    </div>
    <div class="time-toolbar">
      <div class="periods" role="group" :aria-label="t('requestRecords.time')"><button v-for="period in periods" :key="period.value" type="button" :data-period="period.value" :aria-pressed="modelValue.period === period.value" :class="{ selected: modelValue.period === period.value }" @click="update('period', period.value)">{{ t('requestRecords.' + period.label) }}</button></div>
      <Select v-if="!turns" :model-value="modelValue.history" :options="historyOptions" :aria-label="t('requestRecords.historyLabel')" class="history-select" @update:model-value="update('history', $event as ContentListFilters['history'])" />
    </div>
  </div>
</template>

<style scoped>
.filter-toolbar { @apply flex flex-wrap items-center gap-3; }
.search-field { @apply relative min-w-0 flex-1; min-width:220px; }
.search-icon { @apply absolute left-3 top-1/2 -translate-y-1/2 text-gray-400; }
.filter-select { width:145px; }
.reload-button { @apply ml-auto inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-gray-200 bg-white text-gray-500 hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 disabled:opacity-50 dark:border-dark-600 dark:bg-dark-800 dark:hover:bg-dark-700; }
.time-toolbar { @apply flex flex-wrap items-center gap-3; }
.periods { @apply inline-flex overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800; }
.periods button { @apply min-h-10 border-r border-gray-100 px-4 text-xs text-gray-600 hover:bg-primary-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:border-dark-600 dark:text-gray-300 dark:hover:bg-dark-700; }
.periods button:last-child { @apply border-r-0; }
.periods button.selected { @apply bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300; box-shadow:inset 0 -2px rgb(13 148 136); }
.history-select { @apply ml-auto w-40; }
@media(max-width:800px) {
  .filter-toolbar { @apply relative grid grid-cols-2; }
  .search-field { @apply col-span-2 w-auto;min-width:0;margin-right:56px; }
  .reload-button { @apply absolute right-0 top-0; }
  .filter-select { @apply w-full; }
  .periods { @apply w-full; }.periods button { @apply min-h-11 flex-1 px-2; }
  .history-select { @apply w-full; }
}
</style>
