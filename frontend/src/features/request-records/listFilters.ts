import type { RequestRecordQuery } from '@/api/admin/requestRecords'
import type { RecordPeriod } from './utils'

export interface ContentListFilters {
  period: RecordPeriod; user: string; model: string; state: string; retention: string; search: string; size: number
  history: NonNullable<RequestRecordQuery['history']>
}
