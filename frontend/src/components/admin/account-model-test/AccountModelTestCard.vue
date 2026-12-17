<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { AccountListItem } from '@/types'
import type { ModelTestJob } from '@/api/admin/accountModelTest'
import { accountExpiry, modelTestPlanLabel, snapshotUsagePercent, subscriptionExpiry } from '@/utils/accountModelTest'
import { formatDateTimeLocalInput } from '@/utils/format'
import ModelTestResult from './ModelTestResult.vue'

const { account, job, activeJob, now, topicName, testName, pending, disabled, busy } = defineProps<{
  account: AccountListItem
  job?: ModelTestJob
  activeJob?: ModelTestJob
  otherTask?: string
  now: number
  topicName?: string
  testName: string
  pending: boolean
  disabled: boolean
  busy: boolean
}>()
const emit = defineEmits<{ test: []; cancel: [job: ModelTestJob] }>()
const { t } = useI18n()
const showPrompt = shallowRef(false)
watch(() => job?.id, () => { showPrompt.value = false })
const localExpiry = computed(() => accountExpiry(account, now))
const expiryRows = computed(() => {
  const subscription = subscriptionExpiry(account, now)
  const rows = []
  if (subscription.at !== null) {
    const timestamp = formatDateTimeLocalInput(subscription.at / 1000).replace('T', ' ')
    rows.push({ ...subscription, label: t('admin.accountModelTest.subscriptionExpiry'), date: timestamp.slice(0, 10), timestamp })
  }
  if (localExpiry.value.at !== null || !rows.length) {
    const timestamp = localExpiry.value.at === null ? '' : formatDateTimeLocalInput(localExpiry.value.at / 1000).replace('T', ' ')
    rows.push({ ...localExpiry.value, label: t('admin.accountModelTest.expiry'), date: timestamp || t('admin.accountModelTest.notSet'), timestamp })
  }
  return rows
})
const unsupported = computed(() => ['typesafe', 'sora'].includes(account.platform.toLowerCase()))
const plan = computed(() => modelTestPlanLabel(account))
const planClass = computed(() => {
  if (plan.value === 'Pro 500') return 'bg-violet-50 text-violet-700 dark:bg-violet-900/30 dark:text-violet-300'
  if (plan.value.startsWith('Pro')) return 'bg-blue-50 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300'
  return 'bg-slate-100 text-slate-600 dark:bg-dark-700 dark:text-slate-300'
})
const authMode = computed(() => {
  if (account.platform !== 'openai' || account.type !== 'oauth') return ''
  const mode = String(account.credentials?.auth_mode ?? '').toLowerCase()
  return mode.includes('pat') ? 'PAT' : mode.includes('agent') ? 'Agent Identity' : ''
})
const usage = computed(() => (['5h', '7d'] as const).map(window => {
  const value = snapshotUsagePercent(account, window, now)
  const label = t(window === '5h' ? 'admin.accountModelTest.usage5h' : 'admin.accountModelTest.usage7d')
  return { window, label, value, high: value !== null && value >= 80 }
}))
</script>

<template>
  <article class="card flex min-w-0 flex-col gap-3 border-gray-200 p-4 text-xs dark:border-dark-700 min-[1700px]:p-5" :data-account-id="account.id">
    <header class="space-y-1.5">
      <div class="flex items-center justify-between gap-2">
        <h2 class="min-w-0 truncate text-base font-semibold text-gray-900 dark:text-gray-100" :title="account.name">{{ account.name }}</h2>
        <span class="flex max-w-[48%] shrink-0 items-center gap-1 rounded-lg px-2 py-1 font-medium" :class="planClass" :title="plan || t('admin.accountModelTest.plan')">
          <Icon :name="plan === 'Pro 500' ? 'trophy' : 'cube'" size="sm" class="shrink-0" /><span class="truncate">{{ plan || '—' }}</span>
        </span>
      </div>
      <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-gray-500 dark:text-gray-400">
        <span class="tabular-nums">#{{ account.id }}</span> · <span>{{ account.platform === 'openai' ? 'OpenAI' : account.platform }}</span> ·
        <span>{{ account.type === 'apikey' ? 'API Key' : account.type === 'oauth' ? 'OAuth' : account.type }}</span>
        <span v-if="authMode">{{ authMode }}</span>
        <span v-if="account.status !== 'active'" class="text-amber-700 dark:text-amber-400">{{ t(account.status === 'error' ? 'admin.accountModelTest.errorStatus' : 'admin.accountModelTest.inactive') }}</span>
      </div>
    </header>
    <div v-for="expiry in expiryRows" :key="expiry.label" class="expiry flex flex-wrap items-center gap-x-2 gap-y-1.5 tabular-nums">
      <span class="flex items-center gap-1 text-gray-500 dark:text-gray-400"><Icon name="calendar" size="sm" />{{ expiry.label }}</span>
      <span class="font-medium" :title="expiry.timestamp || undefined">{{ expiry.date }}</span>
      <span v-if="expiry.state === 'expired'" class="ml-auto rounded-md bg-rose-50 px-2 py-1 font-medium text-rose-700 dark:bg-rose-900/30 dark:text-rose-300">{{ t('admin.accountModelTest.expired') }}</span>
      <span v-else-if="expiry.at" class="ml-auto rounded-md py-1" :class="expiry.state === 'soon' ? 'bg-amber-50 px-2 font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-300' : 'text-gray-500 dark:text-gray-400'">
        {{ expiry.days ? t('admin.accountModelTest.daysLeft', { count: expiry.days }) : t('admin.accountModelTest.today') }}
      </span>
    </div>
    <dl class="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2.5 tabular-nums" :title="t('admin.accountModelTest.snapshotHint')">
      <template v-for="item in usage" :key="item.window">
        <dt class="text-gray-500 dark:text-gray-400">{{ item.label }}</dt>
        <dd v-if="item.value !== null" class="h-1.5 overflow-hidden rounded-full bg-slate-100 dark:bg-dark-700" aria-hidden="true">
          <div class="h-full rounded-full" :class="item.high ? 'bg-amber-500' : 'bg-primary-500'" :style="{ width: Math.min(100, item.value) + '%' }" />
        </dd>
        <dd v-else class="border-t-2 border-dashed border-gray-200 dark:border-dark-600" aria-hidden="true" />
        <dd class="min-w-11 text-right font-semibold" :class="{ 'text-amber-700 dark:text-amber-400': item.high, 'font-normal text-gray-500 dark:text-gray-400': item.value === null }">
          {{ item.value === null ? t('admin.accountModelTest.noUsage') : Number(item.value.toFixed(1)) + '%' }}
        </dd>
      </template>
    </dl>
    <ModelTestResult v-if="job" :key="job.id" :job="job" :now="now" :topic-name="topicName" />
    <div v-else class="flex flex-1 flex-col items-center justify-center gap-2 border-t border-gray-100 py-8 text-gray-500 dark:border-dark-700 dark:text-gray-400">
      <Icon name="inbox" size="lg" />
      <span class="max-w-full truncate">{{ topicName ? t('admin.accountModelTest.noTopicResult', { name: topicName }) : t('admin.accountModelTest.noResult') }}</span>
    </div>
    <p v-if="unsupported" class="text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.unsupportedAccount') }}</p>
    <p v-if="otherTask" class="break-words text-blue-700 dark:text-blue-300">{{ t('admin.accountModelTest.otherTask', { name: otherTask }) }}</p>
    <div class="mt-auto flex items-center justify-end gap-2">
      <button v-if="job" type="button" class="mr-auto flex shrink-0 items-center gap-1 py-2 text-gray-500 hover:text-primary-700 dark:text-gray-400" :aria-expanded="showPrompt" @click="showPrompt = !showPrompt">
        <Icon :name="showPrompt ? 'chevronUp' : 'chevronRight'" size="xs" />{{ t('admin.accountModelTest.promptContent') }}
      </button>
      <button v-if="activeJob" type="button" class="btn btn-sm btn-secondary" :disabled="pending || busy" @click="emit('cancel', activeJob)">
        <Icon name="xCircle" size="sm" />{{ t(pending ? 'admin.accountModelTest.cancelling' : 'admin.accountModelTest.cancel') }}
      </button>
      <button v-else-if="localExpiry.state === 'expired'" type="button" class="btn btn-sm bg-gray-100 text-gray-600 disabled:opacity-100 dark:bg-dark-700 dark:text-gray-300" disabled>
        <Icon name="lock" size="sm" />{{ t('admin.accountModelTest.expired') }}
      </button>
      <button v-else type="button" class="btn btn-sm min-w-0 bg-primary-600 text-white hover:bg-primary-700 dark:bg-primary-700 dark:hover:bg-primary-600" :disabled="pending || busy || disabled || unsupported" :title="testName" @click="emit('test')">
        <Icon name="play" size="sm" class="shrink-0" /><span class="truncate">{{ t(pending ? 'admin.accountModelTest.starting' : 'admin.accountModelTest.testNamed', { name: testName }) }}</span>
      </button>
    </div>
    <p v-if="showPrompt && job" class="max-h-48 overflow-auto whitespace-pre-wrap break-words leading-relaxed">{{ job.prompt }}</p>
  </article>
</template>

<style scoped>
article { container-type: inline-size; }
@container (max-width: 270px) {
  h2 { @apply text-sm; }
  .expiry { @apply gap-x-1.5 text-[11px]; }
  .expiry svg { display: none; }
}
</style>
