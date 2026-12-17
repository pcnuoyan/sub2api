<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import ModelTestKindBadge from './ModelTestKindBadge.vue'
import { useI18n } from 'vue-i18n'
import type { ModelTestDraft, ModelTestPreset, ModelTestReasoning } from '@/api/admin/accountModelTest'
import { MODEL_TEST_MAX_PROMPT_BYTES, isTextTestModel, modelTestKind } from '@/utils/accountModelTest'

const draft = defineModel<ModelTestDraft>({ required: true })
const { models, presets, loading, ready, error, selectedPresetName } = defineProps<{
  models: readonly string[]
  presets: readonly Pick<ModelTestPreset, 'preset_key' | 'name'>[]
  reasoningOptions: readonly ModelTestReasoning[]
  selectedPresetName?: string
  loading: boolean
  ready: boolean
  error: string
}>()
const emit = defineEmits<{ selectPreset: [key: string]; retry: [] }>()
const { t } = useI18n()
const expanded = shallowRef(true)
const choices = computed(() => models.map(value => ({ label: value, value })))
const modelError = computed(() => draft.value.model_id.trim() && !isTextTestModel(draft.value.model_id))
const promptTooLong = computed(() => new TextEncoder().encode(draft.value.prompt.trim()).length > MODEL_TEST_MAX_PROMPT_BYTES)
const selectedKey = computed(() => draft.value.preset_key || 'custom')
const currentPresetExists = computed(() => presets.some(preset => preset.preset_key === selectedKey.value))

watch(selectedKey, key => { if (key === 'custom') expanded.value = true })

function setModel(value: string | number | boolean | null) {
  draft.value = { ...draft.value, model_id: String(value ?? '').trim() }
}

function setReasoning(event: Event) {
  draft.value = { ...draft.value, reasoning_effort: (event.target as HTMLSelectElement).value as ModelTestReasoning }
}

function setPreset(event: Event) {
  emit('selectPreset', (event.target as HTMLSelectElement).value)
}

function setPrompt(event: Event) {
  draft.value = { ...draft.value, prompt: (event.target as HTMLTextAreaElement).value, prompt_key: 'custom', preset_key: undefined, expected_answer: undefined }
}
</script>

<template>
  <section class="card space-y-3 border-gray-200 px-4 py-3.5 dark:border-dark-700 sm:px-5" :aria-label="t('admin.accountModelTest.configuration')">
    <p v-if="loading" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.presetsLoading') }}</p>
    <div v-else-if="error" role="alert" class="flex items-center justify-between gap-3 text-sm text-red-600 dark:text-red-400">
      <span>{{ t('admin.accountModelTest.presetsLoadFailed') }}</span>
      <button type="button" class="shrink-0 underline" @click="emit('retry')">{{ t('admin.accountModelTest.retry') }}</button>
    </div>
    <p v-else-if="ready && !presets.length" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.presetsEmpty') }}</p>
    <fieldset :disabled="!ready" class="min-w-0 space-y-3">
      <div class="config-grid grid items-center gap-3 text-xs sm:grid-cols-2 lg:gap-x-5">
        <div class="flex items-center justify-between gap-2 xl:block xl:space-y-1 xl:border-r xl:border-gray-200 xl:pr-5 dark:xl:border-dark-600">
          <h2 class="flex items-center gap-2 whitespace-nowrap text-sm font-semibold text-gray-900 dark:text-white">
            <Icon name="cog" size="sm" class="text-primary-600 dark:text-primary-400" />{{ t('admin.accountModelTest.configuration') }}
          </h2>
          <span class="text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.newOnly') }}</span>
        </div>
        <div class="min-w-0" :title="t('admin.accountModelTest.modelHint')">
          <label for="model-test-model" class="mb-1.5 block">
            {{ t('admin.accountModelTest.model') }}
            <span class="ml-1 text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.modelCount', { count: models.length }) }}</span>
          </label>
          <Select id="model-test-model" :model-value="draft.model_id" :options="choices" :disabled="!ready" :error="!!modelError"
            :aria-label="t('admin.accountModelTest.model')" :search-placeholder="t('admin.accountModelTest.modelSearch')"
            :creatable-prefix="t('admin.accountModelTest.useModel')" searchable creatable @update:model-value="setModel" />
        </div>
        <div class="min-w-0">
          <label for="model-test-reasoning" class="mb-1.5 block">{{ t('admin.accountModelTest.reasoning') }}</label>
          <select id="model-test-reasoning" class="input" :value="draft.reasoning_effort" @change="setReasoning">
            <option v-for="effort in reasoningOptions" :key="effort" :value="effort">{{ effort ? t('admin.accountModelTest.effort.' + effort) : t('admin.accountModelTest.modelDefault') }}</option>
          </select>
        </div>
        <div class="min-w-0">
          <div class="mb-1.5 flex items-center justify-between gap-2">
            <label for="model-test-preset">{{ t('admin.accountModelTest.prompt') }}</label>
            <button v-if="currentPresetExists" type="button" class="text-primary-700 hover:underline dark:text-primary-400" :title="t('admin.accountModelTest.presetRefreshHint')"
              @click="emit('selectPreset', selectedKey)">{{ t('admin.accountModelTest.applyLatestPreset') }}</button>
          </div>
          <select id="model-test-preset" class="input" :value="selectedKey" @change="setPreset">
            <option v-if="selectedKey !== 'custom' && !currentPresetExists" :value="selectedKey" disabled>{{ selectedPresetName || selectedKey }} · {{ t('admin.accountModelTest.presetUnavailable') }}</option>
            <option v-for="preset in presets" :key="preset.preset_key" :value="preset.preset_key">{{ preset.preset_key === selectedKey && selectedPresetName ? selectedPresetName : preset.name }}</option>
            <option value="custom">{{ t('admin.accountModelTest.custom') }}</option>
          </select>
        </div>
        <div class="flex items-center gap-2 xl:block xl:space-y-2">
          <p>{{ t('admin.accountModelTest.questionKind') }}</p>
          <ModelTestKindBadge :kind="modelTestKind(draft)" class="px-2 py-1 text-xs" />
        </div>
        <button type="button" class="flex items-center justify-end gap-1 whitespace-nowrap font-medium text-primary-700 hover:underline dark:text-primary-400"
          aria-controls="model-test-content" :aria-expanded="expanded" @click="expanded = !expanded">
          <Icon name="book" size="sm" />{{ t('admin.accountModelTest.questionAndAnswer') }}<Icon :name="expanded ? 'chevronUp' : 'chevronDown'" size="xs" />
        </button>
      </div>
      <div v-show="expanded" id="model-test-content" class="grid items-start gap-2 rounded-xl bg-gray-50 px-3 py-2 text-[13px] leading-5 dark:bg-dark-900/70 lg:grid-cols-[1.3fr_1fr] lg:gap-5">
        <div class="flex min-w-0 items-start gap-3">
          <label for="model-test-prompt" class="shrink-0 py-1 text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.promptContent') }}</label>
          <textarea id="model-test-prompt" :value="draft.prompt" class="min-h-7 w-full resize-y rounded-md bg-transparent px-1 py-1 focus:bg-white focus:ring-primary-500 dark:focus:bg-dark-800 [field-sizing:content]"
            :rows="selectedKey === 'custom' ? 3 : 1" maxlength="16000" @input="setPrompt" />
        </div>
        <p class="flex min-w-0 gap-3 py-1 lg:border-l lg:border-gray-200 lg:pl-5 dark:lg:border-dark-700">
          <span class="shrink-0 font-medium text-primary-700 dark:text-primary-400">{{ t('admin.accountModelTest.expectedAnswer') }}</span>
          <span class="max-h-32 overflow-auto whitespace-pre-wrap break-words">{{ draft.expected_answer || t('admin.accountModelTest.notSet') }}</span>
        </p>
      </div>
      <p v-if="promptTooLong || modelError" role="alert" class="text-xs text-red-600 dark:text-red-400">{{ t(modelError ? 'admin.accountModelTest.textOnly' : 'admin.accountModelTest.invalidPrompt') }}</p>
    </fieldset>
    <p class="flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400"><Icon name="infoCircle" size="xs" class="shrink-0" />{{ t('admin.accountModelTest.costNotice') }}</p>
  </section>
</template>

<style scoped>
@screen xl {
  .config-grid { grid-template-columns: auto minmax(0, 1.4fr) minmax(0, 1fr) minmax(0, 1.1fr) auto auto; }
}
.input, :deep(.select-trigger) { @apply h-9 rounded-lg px-2.5 py-1.5 text-[13px] font-medium; }
textarea { max-height: 10rem; }
</style>
