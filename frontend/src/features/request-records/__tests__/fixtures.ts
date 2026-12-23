import type { ContentPage, ContentPart, RequestRecord, RequestRecordList, RequestRecordStats } from '@/api/admin/requestRecords'
import type { RequestTurn, RequestTurnDetail, RequestTurnList } from '@/api/admin/requestTurns'

export function recordFixture(overrides: Partial<RequestRecord> = {}): RequestRecord {
  return {
    id: '9007199254740993', capture_id: 'capture-one', request_id: 'request-one', client_request_id: null, upstream_response_id: null,
    user_id: '1', api_key_id: '2', account_id: '3', group_id: '4', user_name: '测试用户', api_key_name: '测试 Key', account_name: '测试账号', group_name: '测试组',
    usage_log_id: null, usage_log_created_at: null, session_id: null, session_source: null,
    requested_model: 'gpt-6-astra', upstream_model: 'gpt-6-astra', requested_reasoning_effort: 'ultra', reasoning_effort: 'ultra',
    protocol: 'responses', endpoint: '/v1/responses', transport: 'http', stream: true,
    request_state: 'completed', capture_state: 'complete', http_status: 200, error_code: null, capture_issue_code: null,
    started_at: '2026-12-09T01:00:00Z', completed_at: '2026-12-09T01:00:02Z', duration_ms: 2000, first_token_ms: 350,
    default_retention_days: 30, retention_source: 'default', expires_at: '2030-01-01T00:00:00Z', retention_version: 1, retention_updated_by: null,
    schema_version: 1, metadata: {}, created_at: '2026-12-09T01:00:00Z', updated_at: '2026-12-09T01:00:02Z',
    input_preview: '仅供列表显示的输入', input_preview_has_more: true, ...overrides,
  }
}

export function partFixture(overrides: Partial<ContentPart> = {}): ContentPart {
  return {
    id: '11', record_id: '9007199254740993', direction: 'input', part_index: 0, content_type: 'text', text_content: '你好😀',
    observed_chars: 3, observed_bytes: 10, stored_chars: 3, stored_bytes: 10, is_truncated: false,
    metadata: {}, created_at: '2026-12-09T01:00:00Z', text_offset: 0, text_complete: true, ...overrides,
  }
}

export function contentFixture(overrides: Partial<ContentPage> = {}): ContentPage {
  return { items: [partFixture()], next_cursor: '', has_more: false, ...overrides }
}

export function listFixture(overrides: Partial<RequestRecordList> = {}): RequestRecordList {
  return { items: [recordFixture()], next_cursor: '', has_more: false, page_size: 20, page: 1, total: 1, total_pages: 1, snapshot: 'snapshot-one', ...overrides }
}

export function statsFixture(overrides: Partial<RequestRecordStats> = {}): RequestRecordStats {
  return {
    pending_records: 8, pending_roots: 2, pending_summaries: 3, oldest_pending_seconds: 19,
    backlog_sampled_at: 1796778000, backlog_stale: 0, aggregation_failed: 0, dropped: 0, write_failed: 0,
    ...overrides
  }
}

export function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((resolveValue, rejectValue) => { resolve = resolveValue; reject = rejectValue })
  return { promise, resolve, reject }
}

export function turnFixture(overrides: Partial<RequestTurn> = {}): RequestTurn {
  return {
    id: '9007199254740999', turn_uid: 'turn-one', user_id: '1', api_key_id: '2', user_name: '测试用户', api_key_name: '测试 Key',
    protocol: 'responses', requested_model: 'gpt-6-astra', requested_reasoning_effort: 'ultra', input_preview: '一条用户提问', input_preview_has_more: true,
    execution_state: 'completed', capture_state: 'complete', completion_evidence: 'final_phase', issue_code: null, call_count: 3, tool_call_count: 1,
    started_at: '2026-12-09T01:00:00Z', last_event_at: '2026-12-09T01:00:02Z', completed_at: '2026-12-09T01:00:02Z',
    default_retention_days: 30, retention_source: 'default', expires_at: '2030-01-01T00:00:00Z', retention_version: 1, aggregate_version: 3,
    root_record_id: '11', input_record_id: '11', final_record_id: '13', ...overrides
  }
}
export function turnListFixture(overrides: Partial<RequestTurnList> = {}): RequestTurnList {
  return { items: [turnFixture()], page: 1, page_size: 20, total: 100, total_pages: 5, snapshot: 'turn-snapshot', ...overrides }
}
export function turnDetailFixture(overrides: Partial<RequestTurnDetail> = {}): RequestTurnDetail {
  return {
    turn: turnFixture(), content_version: 3,
    input: { record_id: '11', phase: '', evidence: 'none', page: contentFixture() },
    final_output: { record_id: '13', phase: 'final_answer', evidence: 'final_phase', page: contentFixture({ items: [partFixture({ direction: 'output', record_id: '13', text_content: '明确最终回答' })] }) },
    unconfirmed_output: null, output_candidates: [], output_candidates_has_more: false, output_candidates_next_cursor: '', ...overrides
  }
}
