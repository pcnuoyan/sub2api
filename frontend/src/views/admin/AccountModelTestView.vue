<script setup lang="ts">
import { computed, onMounted, onScopeDispose, shallowRef, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { saveAs } from 'file-saver'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import ModelTestPagination from '@/components/admin/account-model-test/ModelTestPagination.vue'
import ModelTestTopicIcon from '@/components/admin/account-model-test/ModelTestTopicIcon.vue'
import { useModelTestList } from '@/composables/useModelTestList'
import { allModels, getModelsByPlatform } from '@/composables/useModelWhitelist'
import type { ModelTestJob } from '@/api/admin/accountModelTest'
import type { AccountListItem } from '@/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ModelTestControls from '@/components/admin/account-model-test/ModelTestControls.vue'
import AccountModelTestCard from '@/components/admin/account-model-test/AccountModelTestCard.vue'
import { useAuthStore } from '@/stores/auth'
import { useModelTestAccounts } from '@/composables/useModelTestAccounts'
import { useAccountModelTestJobs } from '@/composables/useAccountModelTestJobs'
import { useAccountModelTestPresets } from '@/composables/useAccountModelTestPresets'
import { useModelTestDraft } from '@/composables/useModelTestDraft'
import {
  MODEL_TEST_REASONING, MODEL_TEST_MAX_PROMPT_BYTES, accountExpiry, isActiveModelTest,
  isTextTestModel, localModelTestOptions, modelTestKind, modelTestTopic, type ModelTestKind
} from '@/utils/accountModelTest'
import { createModelTestArchive, parseModelTestArchive, MODEL_TEST_ARCHIVE_MAX_BYTES } from '@/utils/accountModelTestArchive'

const { t } = useI18n()
const auth = useAuthStore()
const adminId = computed(() => auth.user?.id)
const { accounts, loading: accountsLoading, error: accountsError, reload: reloadAccounts } = useModelTestAccounts()
const { latest, byTopic, activeCount, unsavedCount, ready, error: jobsError, pendingAccounts, clearing, importing, refresh, start, cancel, clear, importResults } = useAccountModelTestJobs(adminId)
const { presets, ready: presetsReady, loading: presetsLoading, error: presetsError, reload: reloadPresets } = useAccountModelTestPresets(adminId)
const { draft, selectedPreset, modelOptions, reasoningOptions, selectPreset } = useModelTestDraft(presets, presetsReady, adminId)
const now = shallowRef(Date.now())
const topic = shallowRef('')
const showFilters = shallowRef(false)
const showActions = shallowRef(false)
const showClear = shallowRef(false)
const localError = shallowRef('')
const importNotice = shallowRef('')
const importInput = useTemplateRef<HTMLInputElement>('importInput')
const scopes = ['all', 'soon', 'expired'] as const
const displayed = computed(() => topic.value ? byTopic.value.get(topic.value) ?? new Map<number, ModelTestJob>() : latest.value)
const { filters, filterCount, platforms, types, plans, scope, sort, groups, scoped, page, pageSize, visible } = useModelTestList(accounts, displayed, now)
const models = computed(() => {
  const catalog = platforms.value.filter(platform => !['typesafe', 'sora'].includes(platform)).flatMap(getModelsByPlatform)
  return localModelTestOptions(accounts.value, [...modelOptions.value, ...catalog, ...allModels.map(model => model.value)])
})
const efforts = computed(() => [...new Set([...reasoningOptions.value, ...MODEL_TEST_REASONING])])
const testName = computed(() => selectedPreset.value?.name || t('admin.accountModelTest.custom'))
const topics = computed(() => {
  const items = new Map<string, { name: string; kind: ModelTestKind }>()
  for (const preset of presets.value) items.set(preset.preset_key, { name: preset.name, kind: modelTestKind(preset) })
  for (const [key, group] of byTopic.value) {
    const job = group.values().next().value
    if (job && !items.has(key)) items.set(key, { name: job.preset_key || t('admin.accountModelTest.' + job.prompt_key), kind: modelTestKind(job) })
  }
  return items
})
const cards = computed(() => visible.value.map(account => {
  const last = latest.value.get(account.id)
  const job = displayed.value.get(account.id)
  const key = job ? modelTestTopic(job) : topic.value
  const activeJob = last && isActiveModelTest(last) ? last : undefined
  return {
    account, job, activeJob, topicName: topics.value.get(key)?.name,
    otherTask: activeJob && activeJob.id !== job?.id ? topics.value.get(modelTestTopic(activeJob))?.name : undefined
  }
}))
const resultCount = computed(() => [...latest.value.values()].filter(job => !isActiveModelTest(job)).length)
const busy = computed(() => clearing.value || importing.value)
const pageError = computed(() => localError.value || jobsError.value || (accountsError.value === 'ACCOUNT_PAGE_LIMIT' ? t('admin.accountModelTest.accountPageLimit') : accountsError.value))
const invalidDraft = computed(() => !isTextTestModel(draft.value.model_id) || !draft.value.prompt.trim() || new TextEncoder().encode(draft.value.prompt.trim()).length > MODEL_TEST_MAX_PROMPT_BYTES)
const ticker = setInterval(() => { now.value = Date.now() }, 1000)

watch(topic, () => { page.value = 1 }, { flush: 'sync' })
watch(topics, items => { if (topic.value && !items.has(topic.value)) topic.value = '' })
onMounted(() => { void reloadAccounts() })
onScopeDispose(() => clearInterval(ticker))

async function run(account: AccountListItem) {
  if (accountExpiry(account, Date.now()).state === 'expired') return
  localError.value = ''
  if (!presetsReady.value) {
    localError.value = t('admin.accountModelTest.presetsLoadFailed')
    return
  }
  const request = { ...draft.value, account_id: account.id, model_id: draft.value.model_id.trim(), prompt: draft.value.prompt.trim() }
  if (invalidDraft.value) {
    localError.value = t(isTextTestModel(request.model_id) ? 'admin.accountModelTest.invalidPrompt' : 'admin.accountModelTest.textOnly')
    return
  }
  if (await start(request)) {
    // 切到可见的新任务，不让浏览中的其他题目改变实际提交的配置。
    if (topic.value && topic.value !== modelTestTopic(request)) topic.value = ''
    const index = scoped.value.findIndex(item => item.id === account.id)
    if (index >= 0) page.value = Math.floor(index / pageSize.value) + 1
  }
}

async function reload() {
  localError.value = ''
  await Promise.all([reloadAccounts(), refresh(), reloadPresets()])
}

function exportResults() {
  if (!adminId.value) return
  const archive = createModelTestArchive(adminId.value, latest.value.values())
  const blob = new Blob([JSON.stringify(archive, null, 2)], { type: 'application/json;charset=utf-8' })
  if (blob.size > MODEL_TEST_ARCHIVE_MAX_BYTES) {
    localError.value = t('admin.accountModelTest.archiveTooLarge')
    return
  }
  saveAs(blob, `account-model-tests-${new Date().toISOString().replace(/[:.]/g, '-')}.json`)
}

async function importFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !adminId.value) return
  localError.value = ''
  importNotice.value = ''
  if (file.size > MODEL_TEST_ARCHIVE_MAX_BYTES) {
    localError.value = t('admin.accountModelTest.archiveTooLarge')
    return
  }
  try {
    const records = parseModelTestArchive(await file.text(), adminId.value)
    if (await importResults(records)) importNotice.value = t('admin.accountModelTest.importDone')
  } catch {
    localError.value = t('admin.accountModelTest.archiveInvalid')
  }
}

async function confirmClear() {
  showClear.value = false
  importNotice.value = ''
  if (await clear()) page.value = 1
}
</script>

<template>
  <AppLayout>
    <div class="test-page space-y-4 text-gray-800 dark:text-gray-200">
      <ModelTestControls v-model="draft" :models="models" :presets="presets" :selected-preset-name="selectedPreset?.name" :reasoning-options="efforts"
        :loading="presetsLoading" :ready="presetsReady" :error="presetsError" @select-preset="selectPreset" @retry="reloadPresets" />
      <div v-if="pageError" role="alert" class="flex items-center justify-between gap-3 rounded-xl border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-900/20 dark:text-red-300"><span class="break-words">{{ pageError }}</span><button type="button" class="shrink-0 underline" :disabled="accountsLoading || busy" @click="reload">{{ t('admin.accountModelTest.retry') }}</button></div>
      <p v-if="unsavedCount" role="status" class="rounded-xl bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ t('admin.accountModelTest.unsavedBanner', { count: unsavedCount }) }}</p>
      <p v-if="importNotice" role="status" class="text-sm text-emerald-700 dark:text-emerald-400">{{ importNotice }}</p>
      <div class="space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex max-w-full items-center gap-1 overflow-x-auto py-0.5 text-[13px] font-medium" role="group" :aria-label="t('admin.accountModelTest.resultTopics')">
            <button type="button" class="topic" :aria-pressed="topic === ''" @click="topic = ''"><Icon name="grid" size="sm" />{{ t('admin.accountModelTest.recent') }}</button>
            <button v-for="[key, item] in topics" :key="key" type="button" class="topic" :aria-pressed="topic === key" :title="item.name" @click="topic = key">
              <ModelTestTopicIcon :kind="item.kind" :topic="key" /><span class="max-w-48 truncate">{{ item.name }}</span>
            </button>
          </div>
          <div class="flex w-full items-center gap-2 sm:w-auto">
            <label class="relative min-w-0 flex-1 sm:w-56 2xl:w-64">
              <Icon name="search" class="pointer-events-none absolute left-3 top-2.5 text-gray-400" size="sm" />
              <input v-model="filters.search" type="search" class="input h-9 rounded-lg py-1 pl-9 pr-2 text-xs" :placeholder="t('admin.accountModelTest.search')" :aria-label="t('admin.accountModelTest.search')" />
            </label>
            <button type="button" class="btn btn-secondary btn-sm h-9" :aria-expanded="showFilters" @click="showFilters = !showFilters">
              <Icon name="filter" size="sm" />{{ t('admin.accountModelTest.filter') }}<span v-if="filterCount" class="text-primary-600 dark:text-primary-300">{{ filterCount }}</span>
            </button>
            <button type="button" class="btn btn-secondary btn-sm h-9 px-2.5" :disabled="accountsLoading || presetsLoading || busy" :aria-label="t('admin.accountModelTest.refresh')" :title="t('admin.accountModelTest.refresh')" @click="reload"><Icon name="refresh" size="sm" /></button>
            <button type="button" class="btn btn-secondary btn-sm h-9 px-2.5" :aria-label="t('admin.accountModelTest.actions')" :title="t('admin.accountModelTest.actions')" :aria-expanded="showActions" @click="showActions = !showActions"><Icon name="more" size="sm" /></button>
          </div>
        </div>
        <div v-show="showFilters" class="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <select v-model="filters.platform" class="input" :aria-label="t('admin.accountModelTest.platform')">
            <option value="">{{ t('admin.accountModelTest.allPlatforms') }}</option>
            <option v-for="platform in platforms" :key="platform" :value="platform">{{ platform }}</option>
          </select>
          <select v-model="filters.type" class="input" :aria-label="t('admin.accountModelTest.accountType')">
            <option value="">{{ t('admin.accountModelTest.allTypes') }}</option>
            <option v-for="type in types" :key="type" :value="type">{{ type === 'apikey' ? 'API Key' : type === 'oauth' ? 'OAuth' : type }}</option>
          </select>
          <select v-model="filters.plan" class="input" :aria-label="t('admin.accountModelTest.plan')">
            <option value="">{{ t('admin.accountModelTest.allPlans') }}</option>
            <option v-for="plan in plans" :key="plan.value" :value="plan.value">{{ plan.label }}</option>
          </select>
          <select v-model="filters.status" class="input" :aria-label="t('admin.accountModelTest.accountStatus')">
            <option value="">{{ t('admin.accountModelTest.allStatuses') }}</option>
            <option v-for="status in ['active', 'inactive', 'error']" :key="status" :value="status">{{ t('admin.accountModelTest.' + (status === 'error' ? 'errorStatus' : status)) }}</option>
          </select>
        </div>
        <div v-show="showActions" class="flex flex-wrap items-center justify-end gap-2 text-xs">
          <span class="mr-auto text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.resultCount', { count: resultCount }) }}</span>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="!resultCount" @click="exportResults"><Icon name="download" size="sm" />{{ t('admin.accountModelTest.export') }}</button>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="!ready || busy" :title="t('admin.accountModelTest.importHint')" @click="importInput?.click()">{{ t(importing ? 'admin.accountModelTest.saving' : 'admin.accountModelTest.import') }}</button>
          <button type="button" class="btn btn-danger btn-sm" :disabled="!ready || busy || !latest.size" @click="showClear = true">{{ t('admin.accountModelTest.clear') }}</button>
          <input ref="importInput" type="file" accept="application/json,.json" class="hidden" :aria-label="t('admin.accountModelTest.import')" @change="importFile" />
        </div>
        <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 text-[13px] text-gray-600 dark:text-gray-300">
          <div class="flex flex-wrap items-center gap-3 sm:gap-6">
            <button v-for="key in scopes" :key="key" type="button" class="scope" :aria-pressed="scope === key" @click="scope = key">
              {{ t('admin.accountModelTest.' + key) }}
              <span class="rounded-md px-1.5 py-0.5 text-[11px] tabular-nums" :class="key === 'expired' ? 'bg-rose-50 text-rose-700 dark:bg-rose-900/30 dark:text-rose-300' : key === 'soon' ? 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300' : 'bg-primary-100 text-primary-700 dark:bg-primary-900/50 dark:text-primary-300'">{{ groups[key].length }}</span>
            </button>
          </div>
          <span v-if="activeCount" role="status" class="mr-auto text-xs text-primary-700 dark:text-primary-300">{{ t('admin.accountModelTest.runningCount', { count: activeCount }) }}</span>
          <label class="ml-auto flex items-center gap-1.5 text-xs">
            <Icon name="sort" size="sm" />
            <select v-model="sort" class="cursor-pointer bg-transparent py-1 dark:bg-dark-900" :aria-label="t('admin.accountModelTest.sort')">
              <option value="recent">{{ t('admin.accountModelTest.sortRecent') }}</option>
              <option value="expiry">{{ t('admin.accountModelTest.sortExpiry') }}</option>
              <option value="usage">{{ t('admin.accountModelTest.sortUsage') }}</option>
            </select>
          </label>
        </div>
      </div>
      <div v-if="accountsLoading || !ready" role="status" class="card p-8 text-center text-sm text-gray-500">{{ t(pageError ? 'admin.accountModelTest.loadFailed' : 'admin.accountModelTest.loading') }}</div>
      <div v-else-if="!visible.length" class="card space-y-2 p-10 text-center"><p>{{ t('admin.accountModelTest.empty') }}</p><p class="text-sm text-gray-500">{{ t('admin.accountModelTest.emptyHint') }}</p></div>
      <div v-else class="test-cards grid grid-cols-1 gap-4">
        <AccountModelTestCard v-for="card in cards" :key="card.account.id" v-bind="card" :now="now" :test-name="testName" :busy="busy"
          :pending="pendingAccounts.has(card.account.id)" :disabled="!presetsReady || invalidDraft" @test="run(card.account)" @cancel="cancel" />
      </div>
      <ModelTestPagination v-if="ready && !accountsLoading" v-model:page="page" v-model:page-size="pageSize" :total="scoped.length" />
      <ConfirmDialog :show="showClear" :title="t('admin.accountModelTest.clearTitle')" :message="t('admin.accountModelTest.clearMessage')" :confirm-text="t('admin.accountModelTest.clearConfirm')" danger @confirm="confirmClear" @cancel="showClear = false" />
    </div>
  </AppLayout>
</template>

<style scoped>
.test-page { container-type: inline-size; }
@container (min-width: 600px) {
  .test-cards { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@container (min-width: 1030px) {
  .test-cards { grid-template-columns: repeat(4, minmax(0, 1fr)); }
}
@container (1030px <= width < 1240px) {
  .test-cards { gap: 12px; }
  .test-cards > article { padding: 12px; gap: 10px; }
}
.topic { @apply inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg border border-transparent px-3 py-2 text-slate-600 hover:bg-white/60 dark:text-slate-300 dark:hover:bg-dark-700; }
.topic[aria-pressed=true] { @apply border-gray-200 bg-white font-semibold text-primary-700 shadow-sm dark:border-dark-600 dark:bg-dark-800 dark:text-primary-300; }
.scope { @apply flex items-center gap-1.5 border-b-2 border-transparent py-2 hover:text-primary-600; }
.scope[aria-pressed=true] { @apply border-primary-600 font-semibold text-primary-700 dark:border-primary-400 dark:text-primary-300; }
select.input { @apply h-9 min-w-0 rounded-lg px-2 py-1 text-[13px]; }
</style>
