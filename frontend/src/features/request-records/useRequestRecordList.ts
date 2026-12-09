import type { Ref } from 'vue'
import { requestRecordsAPI } from '@/api/admin/requestRecords'
import { useRequestContentList } from './useRequestContentList'

export function useRequestRecordList(active: Readonly<Ref<boolean>>) {
  return useRequestContentList(active, (query, signal) => requestRecordsAPI.list(query, signal))
}
