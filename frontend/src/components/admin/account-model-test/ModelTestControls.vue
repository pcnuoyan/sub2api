<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelTestDraft, ModelTestPreset, ModelTestReasoning } from '@/api/admin/accountModelTest'
import { MODEL_TEST_MAX_PROMPT_BYTES, isTextTestModel } from '@/utils/accountModelTest'

const draft = defineModel<ModelTestDraft>({ required: true })
const { presets, loading, ready, error, selectedPresetName } = defineProps<{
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
const modelError = computed(() => draft.value.model_id.trim() && !isTextTestModel(draft.value.model_id))
const promptTooLong = computed(() => new TextEncoder().encode(draft.value.prompt.trim()).length > MODEL_TEST_MAX_PROMPT_BYTES)
const selectedKey = computed(() => draft.value.preset_key || 'custom')
const currentPresetExists = computed(() => presets.some(preset => preset.preset_key === selectedKey.value))

function setModel(event: Event) {
  draft.value = { ...draft.value, model_id: (event.target as HTMLInputElement).value }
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
  <section class="card space-y-4 p-4 sm:p-5" :aria-label="t('admin.accountModelTest.prompt')">
    <p v-if="loading" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.presetsLoading') }}</p>
    <div v-else-if="error" role="alert" class="flex items-center justify-between gap-3 text-sm text-red-600 dark:text-red-400"><span>{{ t('admin.accountModelTest.presetsLoadFailed') }}</span><button type="button" class="shrink-0 underline" @click="emit('retry')">{{ t('admin.accountModelTest.retry') }}</button></div>
    <p v-else-if="ready && !presets.length" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.presetsEmpty') }}</p>
    <fieldset :disabled="!ready" class="space-y-4">
      <div class="grid gap-4 md:grid-cols-3">
        <div>
          <label for="model-test-model" class="mb-1.5 block text-sm font-medium">{{ t('admin.accountModelTest.model') }}</label>
          <input id="model-test-model" :value="draft.model_id" list="model-test-models" class="input" autocomplete="off" maxlength="200" :aria-invalid="!!modelError" @input="setModel" />
          <datalist id="model-test-models"><option v-for="model in models" :key="model" :value="model" /></datalist>
          <p class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.modelHint') }}</p>
        </div>
        <div>
          <label for="model-test-reasoning" class="mb-1.5 block text-sm font-medium">{{ t('admin.accountModelTest.reasoning') }}</label>
          <select id="model-test-reasoning" :value="draft.reasoning_effort" class="input" @change="setReasoning">
            <option v-for="effort in reasoningOptions" :key="effort" :value="effort">{{ effort === 'ultra' ? 'Ultra' : effort || t('admin.accountModelTest.modelDefault') }}</option>
          </select>
        </div>
        <div>
          <label for="model-test-preset" class="mb-1.5 block text-sm font-medium">{{ t('admin.accountModelTest.preset') }}</label>
          <select id="model-test-preset" :value="selectedKey" class="input" @change="setPreset">
            <option v-if="selectedKey !== 'custom' && !currentPresetExists" :value="selectedKey" disabled>{{ selectedPresetName || selectedKey }} · {{ t('admin.accountModelTest.presetUnavailable') }}</option>
            <option v-for="preset in presets" :key="preset.preset_key" :value="preset.preset_key">{{ preset.preset_key === selectedKey && selectedPresetName ? selectedPresetName : preset.name }}</option>
            <option value="custom">{{ t('admin.accountModelTest.custom') }}</option>
          </select>
          <button v-if="currentPresetExists" type="button" class="mt-1.5 text-xs text-primary-600 hover:underline dark:text-primary-400" @click="emit('selectPreset', selectedKey)">{{ t('admin.accountModelTest.applyLatestPreset') }}</button>
        </div>
      </div>
      <div>
        <label for="model-test-prompt" class="mb-1.5 block text-sm font-medium">{{ t('admin.accountModelTest.promptContent') }}</label>
        <textarea id="model-test-prompt" :value="draft.prompt" class="input min-h-24 resize-y" rows="3" maxlength="16000" @input="setPrompt" />
        <p v-if="draft.expected_answer" class="mt-1.5 whitespace-pre-wrap break-words text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.expectedAnswer') }}：{{ draft.expected_answer }}</p>
        <p v-if="draft.expected_answer" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.expectedAnswerHint') }}</p>
        <p v-if="promptTooLong" role="alert" class="mt-1.5 text-xs text-red-600 dark:text-red-400">{{ t('admin.accountModelTest.invalidPrompt') }}</p>
      </div>
      <p v-if="modelError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('admin.accountModelTest.textOnly') }}</p>
    </fieldset>
    <p v-if="ready && presets.length" class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.presetRefreshHint') }}</p>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accountModelTest.costNotice') }}</p>
  </section>
</template>
