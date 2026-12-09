<script setup lang="ts">
import { requestTurnsAPI, type TurnSourceContent } from '@/api/admin/requestTurns'
import type { ContentDirection } from '@/api/admin/requestRecords'
import RequestContentPanel from './RequestContentPanel.vue'

const props = defineProps<{ turnId: string; contentVersion: number; direction: ContentDirection; source: TurnSourceContent; title?: string }>()
const emit = defineEmits<{ expired: []; changed: [] }>()
async function loadPage(cursor: string, signal: AbortSignal) {
  const result = await requestTurnsAPI.contents(props.turnId, props.direction, props.source.record_id, cursor, signal, props.contentVersion)
  if (result.record_id !== props.source.record_id) throw new Error('CONTENT_SOURCE_CHANGED')
  return result.page
}
</script>
<template>
  <RequestContentPanel :key="turnId + ':' + contentVersion + ':' + source.record_id" :record-id="source.record_id" :direction="direction" :initial="source.page" :title="title" :load-page="loadPage" @expired="emit('expired')" @reload="emit('changed')" />
</template>
