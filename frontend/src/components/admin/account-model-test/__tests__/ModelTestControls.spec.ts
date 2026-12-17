import { mount } from '@vue/test-utils'
import Select from '@/components/common/Select.vue'
import { describe, expect, it, vi } from 'vitest'
import ModelTestControls from '../ModelTestControls.vue'
import ModelTestResult from '../ModelTestResult.vue'
import type { ModelTestDraft, ModelTestJob, ModelTestReasoning } from '@/api/admin/accountModelTest'

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh-CN' } })
}))

describe('账号模型测试界面', () => {
  const controlProps = { models: ['my-model'], presets: [{ preset_key: 'math-v2', name: '数据库题目' }], reasoningOptions: ['', 'high'] as ModelTestReasoning[], ready: true, loading: false, error: '' }
  const makeDraft = (): ModelTestDraft => ({ model_id: 'my-model', prompt: '数据库题面', prompt_key: 'candy', reasoning_effort: '', preset_key: 'math-v2', expected_answer: '21' })

  it('修改预设题目后切换为自定义，不修改传入对象', async () => {
    const draft = makeDraft()
    const wrapper = mount(ModelTestControls, { props: { ...controlProps, modelValue: draft } })
    expect(wrapper.text()).toContain('21')
    await wrapper.get('textarea').setValue('我的新题目')
    expect(wrapper.emitted('update:modelValue')?.[0]?.[0]).toEqual({ ...draft, prompt_key: 'custom', prompt: '我的新题目', preset_key: undefined, expected_answer: undefined })
    expect(draft.prompt).toBe('数据库题面')
    expect(draft.expected_answer).toBe('21')
    expect(wrapper.getComponent(Select).props('options')).toEqual([{ value: 'my-model', label: 'my-model' }])
    expect(wrapper.text()).not.toContain('21')
  })

  it('候选与名称来自数据库，重复应用当前预设会发出明确事件', async () => {
    const wrapper = mount(ModelTestControls, { props: { ...controlProps, modelValue: makeDraft() } })
    expect(wrapper.get('#model-test-preset option[value="math-v2"]').text()).toBe('数据库题目')
    expect(wrapper.findAll('#model-test-reasoning option').map(option => option.attributes('value'))).toEqual(['', 'high'])
    await wrapper.get('button[title="admin.accountModelTest.presetRefreshHint"]').trigger('click')
    expect(wrapper.emitted('selectPreset')).toEqual([['math-v2']])
  })

  it('Ultra 显示为可读名称并保留原生小写参数', async () => {
    const wrapper = mount(ModelTestControls, { props: { ...controlProps, modelValue: makeDraft(), reasoningOptions: ['high', 'ultra'] } })
    expect(wrapper.get('#model-test-reasoning option[value="ultra"]').text()).toBe('admin.accountModelTest.effort.ultra')
    await wrapper.get('#model-test-reasoning').setValue('ultra')
    expect(wrapper.emitted('update:modelValue')?.[0]?.[0]).toMatchObject({ reasoning_effort: 'ultra' })
  })

  it('配置不可用时禁用输入并允许重试，空列表时允许自定义', async () => {
    const wrapper = mount(ModelTestControls, { props: { ...controlProps, modelValue: makeDraft(), ready: false, error: '读取失败' } })
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="alert"]').text()).toContain('presetsLoadFailed')
    await wrapper.get('[role="alert"] button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    await wrapper.setProps({ ready: true, error: '', presets: [] })
    expect(wrapper.get('fieldset').attributes('disabled')).toBeUndefined()
    expect(wrapper.get('[role="status"]').text()).toContain('presetsEmpty')
  })

  it('预设被停用后保留快照名称，数据库改名不会悄悄改当前选择', async () => {
    const wrapper = mount(ModelTestControls, { props: { ...controlProps, modelValue: makeDraft(), selectedPresetName: '旧题名称' } })
    expect(wrapper.get('option[value="math-v2"]').text()).toBe('旧题名称')
    await wrapper.setProps({ presets: [] })
    expect(wrapper.get('option[value="math-v2"]').text()).toContain('旧题名称')
    expect(wrapper.get('option[value="math-v2"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('21')
  })

  it('结果展示自身的参考答案快照，旧结果没有参考答案时不生成默认值', async () => {
    const job = { id: 'x', status: 'success', prompt_key: 'custom', response_text: '21', created_at: '2026-11-25T03:00:00Z', latency_ms: 12, model_id: 'my-model', prompt: '旧题面', expected_answer: '<b>旧参考答案</b>', persisted: true } as ModelTestJob
    const wrapper = mount(ModelTestResult, { props: { job, now: Date.now() } })
    expect(wrapper.text()).toContain('<b>旧参考答案</b>')
    expect(wrapper.text()).not.toContain('旧题面')
    expect(wrapper.find('b').exists()).toBe(false)
    await wrapper.setProps({ job: { ...job, expected_answer: undefined } })
    expect(wrapper.text()).toContain('admin.accountModelTest.notSet')
    expect(wrapper.text()).not.toContain('旧参考答案')
  })

  it('搜索选择和临时输入模型均只更新模型，折叠不会重置原题与答案', async () => {
    const draft = makeDraft()
    const wrapper = mount(ModelTestControls, { props: { ...controlProps, modelValue: draft } })
    const select = wrapper.getComponent(Select)
    expect(select.props('searchable')).toBe(true)
    expect(select.props('creatable')).toBe(true)
    select.vm.$emit('update:modelValue', ' custom-model ')
    expect(wrapper.emitted('update:modelValue')?.[0]?.[0]).toEqual({ ...draft, model_id: 'custom-model' })
    const toggle = wrapper.get('button[aria-controls="model-test-content"]')
    await toggle.trigger('click')
    expect(wrapper.get('#model-test-content').isVisible()).toBe(false)
    await toggle.trigger('click')
    expect(wrapper.get('#model-test-content').text()).toContain('21')
    wrapper.unmount()
  })

  it('自定义 SVG 放大时仍隔离预览，效果图不参与文本判定', async () => {
    const source = '<svg><rect width="40" height="20" /></svg>'
    const job = { id: 'svg', status: 'success', prompt_key: 'custom', response_text: source, expected_answer: source, created_at: '2026-11-24T03:00:00Z', latency_ms: 12, model_id: 'my-model', prompt: '用 SVG 画 ER 图', persisted: true } as ModelTestJob
    const wrapper = mount(ModelTestResult, { props: { job, now: Date.now() } })
    expect(wrapper.text()).toContain('admin.accountModelTest.kind.diagram')
    expect(wrapper.text()).not.toContain('admin.accountModelTest.sameText')
    await wrapper.get('[aria-label="admin.accountModelTest.enlarge"]').trigger('click')
    const modal = document.querySelector('[role="dialog"]')!
    expect(modal.querySelector('iframe')?.getAttribute('sandbox')).toBe('')
    expect(modal.textContent).toContain(job.prompt)
    expect(modal.textContent).toContain(job.expected_answer)
    wrapper.unmount()
  })

  it('预览 iframe 使用空 sandbox，源码以文本显示', async () => {
    const source = '<script>alert(1)</script><svg><circle r="10"/></svg>'
    const job = { id: 'x', status: 'success', prompt_key: 'pelican', response_text: source, created_at: '2026-11-24T03:00:00Z', latency_ms: 12, model_id: '6a', prompt: '画图', persisted: true } as ModelTestJob
    const wrapper = mount(ModelTestResult, { props: { job, now: Date.now() } })
    expect(wrapper.get('iframe').attributes('sandbox')).toBe('')
    expect(wrapper.get('iframe').attributes('srcdoc')).not.toContain('<script>')
    await wrapper.get('button').trigger('click')
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.get('pre').text()).toBe(source)
    expect(wrapper.find('script').exists()).toBe(false)
  })
})
