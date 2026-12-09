import type { ContentDirection, ContentPart, RequestRecord } from '@/api/admin/requestRecords'

export type RecordPeriod = 'today' | '7' | '30' | 'all'

// 仅解释服务器明确提供的状态；旧记录不能从空正文反推工具调用或采集失败。
export function contentEmptyState(record: Pick<RequestRecord, 'metadata'>, direction: ContentDirection): { message: string; hint?: string } {
  const state = record.metadata?.[`${direction}_state`]
  const states = direction === 'input'
    ? ['tool_continuation', 'assistant_continuation', 'empty', 'unsupported', 'parse_error']
    : ['tool_only', 'no_visible_output', 'incomplete', 'parse_error']
  if (typeof state === 'string' && states.includes(state)) {
    const prefix = `requestRecords.${direction}States.${state}`
    return { message: `${prefix}.message`, hint: `${prefix}.hint` }
  }
  return { message: `requestRecords.${direction === 'input' ? 'noInput' : 'noOutput'}`, hint: state === 'captured' ? undefined : 'requestRecords.unknownContentReason' }
}

// 自然日筛选使用浏览器展示时区；保留期则由服务器按连续24小时计算。
export function recordPeriodStart(period: RecordPeriod, now = new Date()): string | undefined {
  if (period === 'all') return undefined
  const start = new Date(now)
  start.setHours(0, 0, 0, 0)
  start.setDate(start.getDate() - (period === 'today' ? 0 : Number(period) - 1))
  return start.toISOString()
}
export function recordDate(value: string | null, locale = 'zh'): string {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? new Intl.DateTimeFormat(locale === 'zh' ? 'zh-CN' : 'en-US', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false
  }).format(date) : '—'
}
export function dateTimeInput(value: string): string {
  const d = new Date(value), pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}
export function errorStatus(error: unknown): number | undefined {
  return (error as { status?: number; response?: { status?: number } })?.status ?? (error as { response?: { status?: number } })?.response?.status
}
export function requestReason(error: unknown): string | undefined {
  const value = error as { reason?: unknown; response?: { data?: { reason?: unknown } } }
  const reason = value?.reason ?? value?.response?.data?.reason
  return typeof reason === 'string' ? reason : undefined
}
export function managedTurnId(error: unknown): string | null {
  if (requestReason(error) !== 'TURN_MANAGED') return null
  const value = error as { metadata?: { turn_id?: unknown }; response?: { data?: { metadata?: { turn_id?: unknown } } } }
  const id = value?.metadata?.turn_id ?? value?.response?.data?.metadata?.turn_id
  return typeof id === 'string' && id ? id : null
}
export function recordTurnId(record: RequestRecord): string | null {
  const id = record.turn_id ?? record.metadata?.turn_id
  return typeof id === 'string' && id ? id : null
}
export function requestError(error: unknown, fallback: string): string {
  const message = (error as { message?: string })?.message
  return typeof message === 'string' && message ? message : fallback
}

// 按Unicode字符偏移拼接长块；拒绝缺口，避免把不完整正文误当作连续全文。
export function appendContentParts(current: ContentPart[], incoming: ContentPart[]): ContentPart[] {
  const result = current.map(part => ({ ...part }))
  for (const part of incoming) {
    const index = result.findIndex(item => item.part_index === part.part_index)
    if (index < 0) {
      if (part.content_type === 'text' && part.text_offset !== 0) throw new Error('CONTENT_OFFSET_GAP')
      result.push({ ...part })
      continue
    }
    const previous = result[index]
    if (previous.content_type !== part.content_type) throw new Error('CONTENT_TYPE_CHANGED')
    if (part.content_type !== 'text') continue
    const text = Array.from(previous.text_content ?? ''), addition = Array.from(part.text_content ?? '')
    if (part.text_offset > text.length) throw new Error('CONTENT_OFFSET_GAP')
    const overlap = text.length - part.text_offset
    if (text.slice(part.text_offset, part.text_offset + Math.min(overlap, addition.length)).join('') !== addition.slice(0, overlap).join('')) throw new Error('CONTENT_PREFIX_CHANGED')
    result[index] = { ...part, text_content: text.join('') + addition.slice(overlap).join(''), text_offset: 0 }
  }
  return result.sort((a, b) => a.part_index - b.part_index)
}
