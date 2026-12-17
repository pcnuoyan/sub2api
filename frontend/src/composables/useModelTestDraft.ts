import { computed, shallowRef, watch, type Ref } from 'vue'
import type { ModelTestDraft, ModelTestPreset } from '@/api/admin/accountModelTest'
import { MODEL_TEST_REASONING } from '@/utils/accountModelTest'

type PresetSnapshot = Readonly<Omit<ModelTestPreset, 'model_options' | 'reasoning_options'>> & {
  readonly model_options: readonly string[]
  readonly reasoning_options: readonly ModelTestPreset['reasoning_effort'][]
}

export function useModelTestDraft(
  presets: Readonly<Ref<readonly PresetSnapshot[]>>,
  ready: Readonly<Ref<boolean>>,
  adminId: Readonly<Ref<number | undefined>>
) {
  const draft = shallowRef<ModelTestDraft>(emptyDraft())
  const appliedPreset = shallowRef<PresetSnapshot | null>(null)
  let initialized = false
  const selectedPreset = computed(() => appliedPreset.value?.preset_key === draft.value.preset_key ? appliedPreset.value : null)
  const modelOptions = computed(() => {
    const all = presets.value.flatMap(item => [item.model_id, ...item.model_options])
    const current = selectedPreset.value
    return current ? [current.model_id, ...current.model_options, ...all] : all
  })
  const reasoningOptions = computed(() => selectedPreset.value?.reasoning_options ?? MODEL_TEST_REASONING)

  function emptyDraft(): ModelTestDraft {
    return { model_id: '', prompt: '', prompt_key: 'custom', reasoning_effort: '' }
  }

  function selectPreset(key: string) {
    if (key === 'custom') {
      appliedPreset.value = null
      draft.value = { ...draft.value, prompt_key: 'custom', preset_key: undefined, expected_answer: undefined }
      return
    }
    const preset = presets.value.find(item => item.preset_key === key)
    if (!preset) return
    // 已应用预设保留独立快照，列表刷新不会改变当前题面、答案及可选参数。
    appliedPreset.value = { ...preset, model_options: [...preset.model_options], reasoning_options: [...preset.reasoning_options] }
    draft.value = {
      model_id: preset.model_id, prompt: preset.prompt, prompt_key: preset.prompt_key,
      reasoning_effort: preset.reasoning_effort, preset_key: preset.preset_key, expected_answer: preset.expected_answer
    }
  }

  watch(adminId, () => {
    initialized = false
    appliedPreset.value = null
    draft.value = emptyDraft()
  }, { flush: 'sync' })

  watch(ready, value => {
    if (!value || initialized) return
    initialized = true
    const preset = presets.value.find(item => item.is_default) ?? presets.value[0]
    if (preset) selectPreset(preset.preset_key)
  }, { immediate: true })

  return { draft, selectedPreset, modelOptions, reasoningOptions, selectPreset }
}
