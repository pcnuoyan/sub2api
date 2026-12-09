import { apiClient } from '@/api/client'
import type { CaptureState, ContentDirection, ContentPage, RequestRecordFilters, RequestRecordList, RequestRecordQuery, RequestState, RetentionUpdate } from './requestRecords'

export type TurnExecutionState = RequestState | 'waiting_tool'
export type CompletionEvidence = 'final_phase' | 'protocol_end' | 'single_response' | 'none'
export interface RequestTurn {
  id: string; turn_uid: string; user_id: string; api_key_id: string; user_name: string; api_key_name: string
  protocol: string; requested_model: string | null; requested_reasoning_effort: string | null
  input_preview: string; input_preview_has_more: boolean
  execution_state: TurnExecutionState; capture_state: CaptureState; completion_evidence: CompletionEvidence; issue_code: string | null
  call_count: number; tool_call_count: number; started_at: string; last_event_at: string; completed_at: string | null
  default_retention_days: number | null; retention_source: 'default' | 'override'; expires_at: string | null
  retention_version: number; aggregate_version: number; root_record_id: string | null; input_record_id: string | null; final_record_id: string | null
}
export type RequestTurnQuery = Omit<RequestRecordQuery, 'cursor' | 'association' | 'history'>
export interface RequestTurnList { items: RequestTurn[]; page: number; page_size: number; total: number; total_pages: number; snapshot: string }
export interface TurnSourceContent { record_id: string; phase: string; evidence: CompletionEvidence; page: ContentPage }
export interface TurnOutputCandidate { record_id: string; phase: string; evidence: CompletionEvidence; request_state: RequestState; completed_at: string | null }
export interface TurnOutputCandidates { items: TurnOutputCandidate[]; next_cursor: string; has_more: boolean }
export interface RequestTurnDetail {
  turn: RequestTurn; input: TurnSourceContent | null; final_output: TurnSourceContent | null; unconfirmed_output: TurnSourceContent | null
  output_candidates: TurnOutputCandidate[]; output_candidates_next_cursor?: string; output_candidates_has_more?: boolean; content_version: number
}
const base = '/admin/request-turns'
export const requestTurnsAPI = {
  async list(params: RequestTurnQuery & { page: number }, signal?: AbortSignal): Promise<RequestTurnList> {
    return (await apiClient.get<RequestTurnList>(base, { params, signal })).data
  },
  async filters(signal?: AbortSignal): Promise<RequestRecordFilters> { return (await apiClient.get<RequestRecordFilters>(base + '/filters', { signal })).data },
  async detail(id: string, signal?: AbortSignal): Promise<RequestTurnDetail> { return (await apiClient.get<RequestTurnDetail>(base + '/' + encodeURIComponent(id), { signal })).data },
  async contents(id: string, direction: ContentDirection, recordId: string, cursor = '', signal?: AbortSignal, contentVersion?: number): Promise<TurnSourceContent> {
    return (await apiClient.get<TurnSourceContent>(base + '/' + encodeURIComponent(id) + '/contents', { params: { direction, record_id: recordId, cursor, content_version: contentVersion }, signal })).data
  },
  async candidates(id: string, cursor: string, signal?: AbortSignal): Promise<TurnOutputCandidates> {
    return (await apiClient.get<TurnOutputCandidates>(base + '/' + encodeURIComponent(id) + '/output-candidates', { params: { cursor }, signal })).data
  },
  async calls(id: string, page: number, pageSize: number, signal?: AbortSignal): Promise<RequestRecordList> {
    return (await apiClient.get<RequestRecordList>(base + '/' + encodeURIComponent(id) + '/calls', { params: { page, page_size: pageSize }, signal })).data
  },
  async retention(id: string, update: RetentionUpdate): Promise<RequestTurn> { return (await apiClient.patch<RequestTurn>(base + '/' + encodeURIComponent(id) + '/retention', update)).data },
  async delete(id: string): Promise<void> { await apiClient.delete(base + '/' + encodeURIComponent(id)) }
}
