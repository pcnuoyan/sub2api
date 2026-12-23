<script setup lang="ts">
import { computed, shallowRef } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import RequestBacklogNotice from './components/RequestBacklogNotice.vue'
import RequestContentListView from './RequestContentListView.vue'

const route = useRoute(), { t } = useI18n()
const active = computed(() => route.name === 'AdminRequestRecords')
const tab = shallowRef<'turns' | 'unlinked'>('turns')
</script>

<template>
  <AppLayout>
    <RouterView v-if="!active" />
    <section v-show="active" class="space-y-5">
      <div class="list-tabs" role="group" :aria-label="t('requestRecords.recordScope')">
        <button type="button" data-tab="turns" :aria-pressed="tab === 'turns'" @click="tab = 'turns'">{{ t('requestRecords.turns') }}</button>
        <button type="button" data-tab="unlinked" :aria-pressed="tab === 'unlinked'" @click="tab = 'unlinked'">{{ t('requestRecords.unlinked') }}</button>
      </div>
      <RequestBacklogNotice v-if="active" />
      <RequestContentListView v-show="tab === 'turns'" :active="active && tab === 'turns'" turns />
      <RequestContentListView v-show="tab === 'unlinked'" :active="active && tab === 'unlinked'" :turns="false" />
    </section>
  </AppLayout>
</template>

<style scoped>
.list-tabs { @apply flex w-fit max-w-full gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900; }
.list-tabs button { @apply min-h-11 rounded-lg px-5 text-sm text-gray-500 transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:text-gray-400; }
.list-tabs button[aria-pressed=true] { @apply bg-white font-medium text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300; }
</style>
