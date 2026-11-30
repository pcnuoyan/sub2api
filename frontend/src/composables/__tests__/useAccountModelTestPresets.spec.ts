import { defineComponent, h, shallowRef } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ModelTestPreset } from '@/api/admin/accountModelTest'
import { useAccountModelTestPresets } from '../useAccountModelTestPresets'
import { useModelTestDraft } from '../useModelTestDraft'

const api = vi.hoisted(() => ({ listPresets: vi.fn() }))
vi.mock('@/api/admin/accountModelTest', () => ({ accountModelTestAPI: api }))

function preset(fields: Partial<ModelTestPreset> = {}): ModelTestPreset {
  return { preset_key: 'math-v2', name: '计算题', prompt_key: 'candy', model_id: 'text-model', model_options: ['text-model', 'text-alternative'], reasoning_effort: 'high', reasoning_options: ['', 'high'], prompt: '7 乘 3 是多少？', expected_answer: '21', enabled: true, is_default: true, sort_order: 1, updated_at: '2026-11-25T01:00:00Z', ...fields }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

describe('数据库测试预设与草稿', () => {
  let wrapper: VueWrapper | undefined
  let loaded: ReturnType<typeof useAccountModelTestPresets>
  let form: ReturnType<typeof useModelTestDraft>
  const adminId = shallowRef<number | undefined>(42)

  function setup() {
    wrapper = mount(defineComponent({ setup() {
      loaded = useAccountModelTestPresets(adminId)
      form = useModelTestDraft(loaded.presets, loaded.ready, adminId)
      return () => h('div')
    } }))
  }

  beforeEach(() => {
    vi.clearAllMocks()
    adminId.value = 42
    api.listPresets.mockResolvedValue([preset()])
  })

  afterEach(() => { wrapper?.unmount(); wrapper = undefined })

  it('读取完成前没有固定题目或模型，完成后选用数据库默认预设', async () => {
    const pending = deferred<ModelTestPreset[]>()
    api.listPresets.mockReturnValueOnce(pending.promise)
    setup()
    expect(loaded.ready.value).toBe(false)
    expect(form.draft.value.model_id).toBe('')
    expect(form.draft.value.prompt).toBe('')
    pending.resolve([preset({ preset_key: 'first', is_default: false }), preset()])
    await flushPromises()
    expect(loaded.ready.value).toBe(true)
    expect(form.draft.value).toEqual({ preset_key: 'math-v2', model_id: 'text-model', prompt: '7 乘 3 是多少？', prompt_key: 'candy', reasoning_effort: 'high', expected_answer: '21' })
    expect(form.reasoningOptions.value).toEqual(['', 'high'])
  })

  it('没有默认标记时选择第一项，并支持新增的任意预设 key', async () => {
    api.listPresets.mockResolvedValue([preset({ preset_key: 'custom-science', is_default: false, prompt_key: 'custom' })])
    setup()
    await flushPromises()
    expect(form.draft.value.preset_key).toBe('custom-science')
    expect(form.draft.value.prompt_key).toBe('custom')
  })

  it('完整采用数据库中的 gpt-6-astra 和 Ultra 默认参数', async () => {
    api.listPresets.mockResolvedValue([preset({ model_id: 'gpt-6-astra', model_options: ['gpt-6-astra'], reasoning_effort: 'ultra', reasoning_options: ['', 'high', 'ultra'] })])
    setup()
    await flushPromises()
    expect(form.draft.value).toMatchObject({ model_id: 'gpt-6-astra', reasoning_effort: 'ultra' })
    expect(form.reasoningOptions.value).toEqual(['', 'high', 'ultra'])
  })

  it('刷新保留修改的草稿和已应用参数，显式重选同一预设才更新整套快照', async () => {
    setup()
    await flushPromises()
    form.draft.value = { ...form.draft.value, model_id: 'manual-model', reasoning_effort: '' }
    api.listPresets.mockResolvedValue([preset({ model_id: 'new-model', prompt: '8 乘 3 是多少？', expected_answer: '24', reasoning_effort: 'low', reasoning_options: ['low'] })])
    await loaded.reload()
    expect(form.draft.value.model_id).toBe('manual-model')
    expect(form.draft.value.prompt).toBe('7 乘 3 是多少？')
    expect(form.draft.value.expected_answer).toBe('21')
    expect(form.reasoningOptions.value).toEqual(['', 'high'])
    form.selectPreset('math-v2')
    expect(form.draft.value).toMatchObject({ model_id: 'new-model', prompt: '8 乘 3 是多少？', expected_answer: '24', reasoning_effort: 'low' })
    expect(form.reasoningOptions.value).toEqual(['low'])
  })

  it('切换另一预设同时更换模型、推理、题目和答案，自定义清除来源及参考答案', async () => {
    api.listPresets.mockResolvedValue([preset(), preset({ preset_key: 'second', is_default: false, model_id: 'second-model', reasoning_effort: '', prompt: '新题', expected_answer: '新答案' })])
    setup()
    await flushPromises()
    form.selectPreset('second')
    expect(form.draft.value).toMatchObject({ preset_key: 'second', model_id: 'second-model', reasoning_effort: '', prompt: '新题', expected_answer: '新答案' })
    form.selectPreset('custom')
    expect(form.draft.value).toMatchObject({ model_id: 'second-model', prompt: '新题', prompt_key: 'custom' })
    expect(form.draft.value.preset_key).toBeUndefined()
    expect(form.draft.value.expected_answer).toBeUndefined()
  })

  it('空列表可以使用自定义输入，后来添加预设也不会覆盖已编辑草稿', async () => {
    api.listPresets.mockResolvedValue([])
    setup()
    await flushPromises()
    expect(loaded.ready.value).toBe(true)
    expect(form.draft.value).toEqual({ model_id: '', prompt: '', prompt_key: 'custom', reasoning_effort: '' })
    form.draft.value = { ...form.draft.value, model_id: 'my-model', prompt: '自定义题目' }
    api.listPresets.mockResolvedValue([preset()])
    await loaded.reload()
    expect(form.draft.value).toMatchObject({ model_id: 'my-model', prompt: '自定义题目' })
    expect(form.draft.value.preset_key).toBeUndefined()
  })

  it('读取失败不使用硬编码回退，重试成功后才允许发起测试', async () => {
    api.listPresets.mockRejectedValueOnce(new Error('不可用'))
    setup()
    await flushPromises()
    expect(loaded.ready.value).toBe(false)
    expect(loaded.error.value).toBe('不可用')
    expect(form.draft.value.prompt).toBe('')
    await loaded.reload()
    await flushPromises()
    expect(loaded.ready.value).toBe(true)
    expect(form.draft.value.expected_answer).toBe('21')
  })

  it('刷新失败会暂停测试但保留已应用草稿，恢复不会混入新答案', async () => {
    setup()
    await flushPromises()
    api.listPresets.mockRejectedValueOnce(new Error('刷新失败'))
    await loaded.reload()
    expect(loaded.ready.value).toBe(false)
    expect(form.draft.value.expected_answer).toBe('21')
    api.listPresets.mockResolvedValue([preset({ expected_answer: '新版答案' })])
    await loaded.reload()
    expect(form.draft.value.expected_answer).toBe('21')
  })

  it('已停用的预设保留当前快照，不重新应用不存在的项目', async () => {
    setup()
    await flushPromises()
    api.listPresets.mockResolvedValue([])
    await loaded.reload()
    form.selectPreset('math-v2')
    expect(form.selectedPreset.value?.name).toBe('计算题')
    expect(form.draft.value.expected_answer).toBe('21')
    expect(form.reasoningOptions.value).toEqual(['', 'high'])
  })

  it('更新管理员与离开页面会中止旧读取，晚到结果不能覆盖新状态', async () => {
    const old = deferred<ModelTestPreset[]>()
    api.listPresets.mockReturnValueOnce(old.promise)
    setup()
    const signal = api.listPresets.mock.calls[0][0] as AbortSignal
    adminId.value = 43
    await flushPromises()
    expect(signal.aborted).toBe(true)
    old.resolve([preset({ preset_key: 'old' })])
    await flushPromises()
    expect(form.draft.value.preset_key).toBe('math-v2')
    const pending = deferred<ModelTestPreset[]>()
    api.listPresets.mockReturnValueOnce(pending.promise)
    void loaded.reload()
    const lastSignal = api.listPresets.mock.lastCall![0] as AbortSignal
    wrapper!.unmount()
    wrapper = undefined
    expect(lastSignal.aborted).toBe(true)
    pending.resolve([preset({ preset_key: 'late' })])
    await flushPromises()
    expect(loaded.presets.value[0]?.preset_key).toBe('math-v2')
  })
})
