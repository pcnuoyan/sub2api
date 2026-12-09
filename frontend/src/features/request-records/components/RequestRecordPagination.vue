<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ page: number; total: number; totalPages: number; pageSize: number; loading: boolean; countKey?: string }>()
const emit = defineEmits<{ page: [value: number]; pageSize: [value: number] }>()
const { t } = useI18n()
const jump = shallowRef(String(props.page))
watch(() => props.page, value => { jump.value = String(value) })
const pages = computed(() => {
  if (props.totalPages <= 7) return Array.from({ length: props.totalPages }, (_, index) => index + 1)
  const start = Math.max(1, Math.min(props.page - 2, props.totalPages - 4))
  const end = start + 4
  const result: Array<number | 'before' | 'after'> = []
  if (start > 1) result.push(1)
  if (start > 2) result.push('before')
  for (let value = start; value <= end; value++) result.push(value)
  if (end < props.totalPages - 1) result.push('after')
  if (end < props.totalPages) result.push(props.totalPages)
  return result
})
const target = computed(() => /^\d+$/.test(jump.value.trim()) ? Number(jump.value) : NaN)
const validJump = computed(() => Number.isSafeInteger(target.value) && target.value >= 1 && target.value <= props.totalPages)
const invalidJump = computed(() => jump.value.trim() !== '' && props.totalPages > 0 && !validJump.value)
function go(value: number) {
  if (props.loading || value < 1 || value > props.totalPages || value === props.page) return
  emit('page', value)
}
function submitJump() { if (validJump.value) go(target.value) }
function resize(event: Event) {
  const size = Number((event.target as HTMLSelectElement).value)
  if (!props.loading && [10, 20, 50, 100].includes(size)) emit('pageSize', size)
}
</script>

<template>
  <div class="record-pagination">
    <span role="status" aria-live="polite" class="record-total">{{ t(countKey || 'requestRecords.totalCount', { count: total }) }}</span>
    <label class="page-size-label">{{ t('requestRecords.perPage') }}<select :value="pageSize" class="page-size" :disabled="loading" :aria-label="t('requestRecords.perPage')" @change="resize"><option v-for="size in [10, 20, 50, 100]" :key="size" :value="size">{{ size }}</option></select></label>
    <nav class="pager" :aria-label="t('requestRecords.pagination')" :aria-busy="loading">
      <button type="button" :disabled="loading || page <= 1 || totalPages === 0" :aria-label="t('requestRecords.previous')" @click="go(page - 1)"><Icon name="chevronLeft" size="sm" aria-hidden="true" /></button>
      <template v-for="item in pages" :key="item">
        <button v-if="typeof item === 'number'" type="button" :data-page="item" :disabled="loading" :aria-current="item === page ? 'page' : undefined" :aria-label="t('requestRecords.page', { page: item })" @click="go(item)">{{ item }}</button>
        <span v-else class="page-ellipsis" aria-hidden="true">…</span>
      </template>
      <button type="button" :disabled="loading || page >= totalPages" :aria-label="t('requestRecords.next')" @click="go(page + 1)"><Icon name="chevronRight" size="sm" aria-hidden="true" /></button>
    </nav>
    <form class="page-jump" @submit.prevent="submitJump">
      <label>{{ t('requestRecords.jumpTo') }}<input v-model="jump" type="text" inputmode="numeric" class="jump-input" :disabled="loading || totalPages === 0" :aria-label="t('requestRecords.jumpPage')" :aria-invalid="invalidJump" :title="t('requestRecords.pageRange', { max: totalPages })" /></label>
      <button type="submit" class="jump-button" :disabled="loading || !validJump || target === page">{{ t('requestRecords.jump') }}</button>
    </form>
  </div>
</template>

<style scoped>
.record-pagination { @apply flex flex-wrap items-center gap-x-4 gap-y-3 border-t border-gray-200 bg-white px-4 py-3 text-xs text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300; }
.record-total { @apply mr-auto; }
.page-size-label,.page-jump,.page-jump label { @apply flex items-center gap-2; }
.page-size,.jump-input { @apply h-9 rounded-lg border border-gray-200 bg-white px-2 text-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800; }
.jump-input { @apply w-14 text-center; }
.jump-input[aria-invalid=true] { @apply border-red-400; }
.pager { @apply flex flex-wrap items-center gap-1; }
.pager button,.page-ellipsis { @apply inline-flex h-9 min-w-9 items-center justify-center rounded-lg px-2; }
.pager button { @apply border border-gray-200 bg-white hover:border-primary-300 hover:bg-primary-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 disabled:cursor-default disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800 dark:hover:bg-dark-700; }
.pager button[aria-current=page] { @apply border-primary-500 bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/20 dark:text-primary-300; }
.jump-button { @apply h-9 rounded-lg border border-gray-200 px-3 hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 disabled:cursor-default disabled:opacity-40 dark:border-dark-600 dark:hover:bg-dark-700; }
@media (max-width:640px) {
  .record-pagination { @apply gap-x-3; }
  .pager { @apply w-full justify-center;order:3; }
  .page-jump { @apply ml-auto; }
  .pager button,.page-ellipsis { @apply h-11 min-w-11; }
  .page-size,.jump-input,.jump-button { @apply h-11; }
}
</style>
