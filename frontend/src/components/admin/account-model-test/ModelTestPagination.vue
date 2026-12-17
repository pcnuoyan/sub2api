<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { MODEL_TEST_PAGE_SIZES } from '@/utils/accountModelTest'

const { total } = defineProps<{ total: number }>()
const page = defineModel<number>('page', { required: true })
const pageSize = defineModel<number>('pageSize', { required: true })
const { t } = useI18n()
const pageCount = computed(() => Math.max(1, Math.ceil(total / pageSize.value)))
const start = computed(() => total ? (page.value - 1) * pageSize.value + 1 : 0)
const numbers = computed(() => {
  const last = pageCount.value
  if (last <= 7) return Array.from({ length: last }, (_, i) => i + 1)
  const center = Math.min(last - 3, Math.max(4, page.value))
  return [1, center === 4 ? 2 : null, center - 1, center, center + 1, center === last - 3 ? last - 1 : null, last]
})
</script>

<template>
  <footer class="flex flex-wrap items-center justify-between gap-3 text-xs text-gray-500 dark:text-gray-400">
    <span aria-live="polite">{{ t('admin.accountModelTest.accountRange', { start, end: Math.min(total, page * pageSize), total }) }}</span>
    <div class="flex flex-wrap items-center gap-3 sm:gap-5">
      <label class="flex items-center gap-2">
        {{ t('pagination.perPage') }}
        <select v-model.number="pageSize" class="input w-auto rounded-lg px-2 py-1.5 text-xs" :aria-label="t('pagination.perPage')">
          <option v-for="size in MODEL_TEST_PAGE_SIZES" :key="size" :value="size">{{ t('admin.accountModelTest.accounts', { count: size }) }}</option>
        </select>
      </label>
      <nav class="flex items-center gap-1.5" :aria-label="t('admin.accountModelTest.pages')">
        <button type="button" :aria-label="t('pagination.previous')" :disabled="page <= 1" @click="page--"><Icon name="chevronLeft" size="sm" /></button>
        <span class="w-16 text-center tabular-nums sm:hidden">{{ page }} / {{ pageCount }}</span>
        <template v-for="(num, i) in numbers" :key="i">
          <button v-if="num" type="button" class="hidden sm:inline-flex" :aria-current="page === num ? 'page' : undefined"
            :aria-label="t('pagination.goToPage', { page: num })" @click="page = num">{{ num }}</button>
          <span v-else class="hidden sm:inline">…</span>
        </template>
        <button type="button" :aria-label="t('pagination.next')" :disabled="page >= pageCount" @click="page++"><Icon name="chevronRight" size="sm" /></button>
      </nav>
    </div>
  </footer>
</template>

<style scoped>
button {
  @apply h-8 min-w-8 items-center justify-center rounded-lg border border-gray-200 bg-white px-1.5 font-medium text-gray-700 hover:border-primary-400 disabled:cursor-not-allowed disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300;
}
button:not(.hidden) { @apply inline-flex; }
button[aria-current] {
  @apply border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-500 dark:bg-primary-900/30 dark:text-primary-300;
}
</style>
