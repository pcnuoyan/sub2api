import { describe, expect, it } from 'vitest'
import { appendContentParts, contentEmptyState, dateTimeInput, recordPeriodStart } from '../utils'
import { partFixture, recordFixture } from './fixtures'

describe('内容分页与时间筛选', () => {
  it('以 Unicode 字符偏移拼接跨页文本，不切开 emoji，也不修改原数据', () => {
    const first = partFixture({ text_content: '你好😀', text_complete: false })
    const next = partFixture({ text_content: '后续', text_offset: 3 })
    const result = appendContentParts([first], [next])
    expect(result[0]).toMatchObject({ text_content: '你好😀后续', text_offset: 0, text_complete: true })
    expect(first.text_content).toBe('你好😀')
  })

  it('重叠续页只追加新内容，媒体类型标记不重复', () => {
    const image = partFixture({ part_index: 1, content_type: 'image', text_content: null })
    const result = appendContentParts([partFixture(), image], [partFixture({ text_content: '😀后续', text_offset: 2 }), image])
    expect(result.map(item => item.text_content)).toEqual(['你好😀后续', null])
  })

  it('发现缺失、修改过的前缀或类型变化时拒绝拼出伪全文', () => {
    expect(() => appendContentParts([], [partFixture({ text_offset: 5 })])).toThrow('CONTENT_OFFSET_GAP')
    expect(() => appendContentParts([partFixture()], [partFixture({ text_offset: 4 })])).toThrow('CONTENT_OFFSET_GAP')
    expect(() => appendContentParts([partFixture()], [partFixture({ text_content: '变更', text_offset: 1 })])).toThrow('CONTENT_PREFIX_CHANGED')
    expect(() => appendContentParts([partFixture()], [partFixture({ content_type: 'image', text_content: null })])).toThrow('CONTENT_TYPE_CHANGED')
  })

  it('今天和近 7/30 天按本地自然日计算，全部不发送时间下限', () => {
    const now = new Date(2026, 11, 9, 18, 24, 51)
    expect(recordPeriodStart('today', now)).toBe(new Date(2026, 11, 9).toISOString())
    expect(recordPeriodStart('7', now)).toBe(new Date(2026, 11, 3).toISOString())
    expect(recordPeriodStart('30', now)).toBe(new Date(2026, 10, 10).toISOString())
    expect(recordPeriodStart('all', now)).toBeUndefined()
    expect(dateTimeInput(new Date(2026, 11, 9, 18, 24, 51).toISOString())).toBe('2026-12-09T18:24:51')
  })
})

describe('空正文原因解释', () => {
  it.each(['tool_continuation', 'assistant_continuation', 'empty', 'unsupported', 'parse_error'])('输入状态 %s 使用服务器明确提供的原因', state => {
    expect(contentEmptyState(recordFixture({ metadata: { input_state: state } }), 'input')).toEqual({ message: `requestRecords.inputStates.${state}.message`, hint: `requestRecords.inputStates.${state}.hint` })
  })

  it.each(['tool_only', 'no_visible_output', 'incomplete', 'parse_error'])('输出状态 %s 使用服务器明确提供的原因', state => {
    expect(contentEmptyState(recordFixture({ metadata: { output_state: state } }), 'output')).toEqual({ message: `requestRecords.outputStates.${state}.message`, hint: `requestRecords.outputStates.${state}.hint` })
  })

  it('缺失、未知或格式异常的状态不会被推测为工具续轮', () => {
    for (const state of [undefined, 'future_type', { tool: true }, ['tool_continuation']]) {
      expect(contentEmptyState(recordFixture({ metadata: { input_state: state } }), 'input')).toEqual({ message: 'requestRecords.noInput', hint: 'requestRecords.unknownContentReason' })
    }
  })
})
