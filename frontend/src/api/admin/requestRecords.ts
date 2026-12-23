import { apiClient } from '@/api/client'

export type RequestState = 'in_progress' | 'completed' | 'failed' | 'interrupted' | 'unknown'
export type CaptureState = 'pending' | 'complete' | 'partial' | 'unsupported' | 'failed'
export type ContentDirection = 'input' | 'output'
export type ContentType = 'text' | 'image' | 'audio' | 'video' | 'file'
export interface RequestRecord {
  turn_id?: string | null; call_role?: string; association_state?: string; association_reason?: string | null; completion_evidence?: string
  id: string; capture_id: string; request_id: string | null; client_request_id: string | null; upstream_response_id: string | null
  user_id: string; api_key_id: string; account_id: string | null; group_id: string | null
  user_name: string; api_key_name: string; account_name: string | null; group_name: string | null
  usage_log_id: string | null; usage_log_created_at: string | null; session_id: string | null; session_source: string | null
  requested_model: string | null; upstream_model: string | null; requested_reasoning_effort: string | null; reasoning_effort: string | null
  protocol: string; endpoint: string; transport: string; stream: boolean
  request_state: RequestState; capture_state: CaptureState; http_status: number | null; error_code: string | null; capture_issue_code: string | null
  started_at: string; completed_at: string | null; duration_ms: number | null; first_token_ms: number | null
  default_retention_days: number | null; retention_source: 'default' | 'override'; expires_at: string | null
  retention_version: number; retention_updated_by: string | null; schema_version: number; metadata: Record<string, unknown>
  created_at: string; updated_at: string; input_preview?: string; input_preview_has_more: boolean
}
export interface ContentPart {
  id: string; record_id: string; direction: ContentDirection; part_index: number; content_type: ContentType
  text_content: string | null; observed_chars: number | null; observed_bytes: number | null; stored_chars: number; stored_bytes: number
  is_truncated: boolean; metadata: Record<string, unknown>; created_at: string; text_offset: number; text_complete: boolean
}
export interface ContentPage { items: ContentPart[]; next_cursor: string; has_more: boolean }
export interface RequestRecordDetail { record: RequestRecord; input: ContentPage; output: ContentPage }
export interface RequestRecordList {
  items: RequestRecord[]; next_cursor: string; has_more: boolean; page_size: number
  page: number; total: number; total_pages: number; snapshot: string
}
export interface RequestRecordQuery {
  page_size: number; page?: number; snapshot?: string; cursor?: string; started_after?: string; started_before?: string
  user_id?: string; model?: string; state?: string; retention?: string; search?: string
  association?: 'linked' | 'unlinked' | 'pending' | 'conflict' | 'historical'; history?: 'all' | 'new' | 'historical'
}
export interface RequestContentConfig { version: number; enabled: boolean; retention_days: number | null; max_text_bytes?: number }
export interface RequestRecordStats {
  pending_records: number
  pending_roots: number
  pending_summaries: number
  oldest_pending_seconds: number
  backlog_sampled_at: number
  backlog_stale: 0 | 1
  backlog_alert?: 0 | 1
  backlog_growing?: 0 | 1
  backlog_stalled?: 0 | 1
  aggregation_failed: number
  dropped: number
  write_failed: number
}
export interface RequestRecordFilters { users: { id: string; name: string }[]; models: string[] }
export interface RetentionUpdate { version: number; mode: 'days' | 'date' | 'permanent' | 'default'; days?: number; expires_at?: string }
export type RetentionTarget = Pick<RequestRecord, 'id' | 'user_name' | 'requested_model' | 'retention_source' | 'expires_at' | 'retention_version'>
const base = '/admin/request-records'
export const requestRecordsAPI = {
  async list(params: RequestRecordQuery & { page: number; cursor?: never }, signal?: AbortSignal): Promise<RequestRecordList> {
    return (await apiClient.get<RequestRecordList>(base, { params, signal })).data
  },
  async detail(id: string, signal?: AbortSignal): Promise<RequestRecordDetail> {
    return (await apiClient.get<RequestRecordDetail>(`${base}/${encodeURIComponent(id)}`, { signal })).data
  },
  async contents(id: string, direction: ContentDirection, cursor: string, signal?: AbortSignal): Promise<ContentPage> {
    return (await apiClient.get<ContentPage>(`${base}/${encodeURIComponent(id)}/contents`, { params: { direction, cursor }, signal })).data
  },
  async stats(signal?: AbortSignal): Promise<RequestRecordStats> {
    return (await apiClient.get<RequestRecordStats>(`${base}/stats`, { signal })).data
  },
  async filters(signal?: AbortSignal): Promise<RequestRecordFilters> { return (await apiClient.get<RequestRecordFilters>(`${base}/filters`, { signal })).data },
  async config(signal?: AbortSignal): Promise<RequestContentConfig> { return (await apiClient.get<RequestContentConfig>(`${base}/config`, { signal })).data },
  async saveConfig(config: RequestContentConfig): Promise<RequestContentConfig> { return (await apiClient.put<RequestContentConfig>(`${base}/config`, config)).data },
  async retention(id: string, update: RetentionUpdate): Promise<RequestRecord> {
    return (await apiClient.patch<RequestRecord>(`${base}/${encodeURIComponent(id)}/retention`, update)).data
  },
  async delete(id: string): Promise<void> { await apiClient.delete(`${base}/${encodeURIComponent(id)}`) }
}
