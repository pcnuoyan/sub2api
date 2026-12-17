<script setup lang="ts">
import type { ModelTestKind } from '@/utils/accountModelTest'

defineProps<{ kind: ModelTestKind; topic: string }>()
</script>

<template>
  <svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" aria-hidden="true">
    <g v-if="topic === 'pelican'">
      <circle cx="5.5" cy="16.5" r="4" /><circle cx="18.5" cy="16.5" r="4" />
      <path d="M5.5 16.5 9 9h7l-4.5 7.5h-6L9 9 8 6.5H6m2 0h2.5m1 10L9 9m9.5 7.5L15 5h3" />
    </g>
    <g v-else-if="topic === 'candy'" transform="rotate(-40 12 12)">
      <ellipse cx="12" cy="12" rx="6" ry="5.5" />
      <path d="m6 11-4-3 1 4-1 4 4-3m12-2 4-3-1 4 1 4-4-3M9 7.5c2 2 2 7 0 9m4-10c2 3 2 8 0 11" />
    </g>
    <path v-else-if="kind === 'diagram'" d="M9 3h6v5H9zM3 16h6v5H3zm12 0h6v5h-6zM12 8v4m-6 4v-4h12v4" />
    <g v-else-if="kind === 'svg' || kind === 'animation'">
      <rect x="3" y="3" width="18" height="18" rx="3" /><circle cx="8.5" cy="8.5" r="1.5" />
      <path d="m3 17 5-4 3 3 5-6 5 5" />
    </g>
    <path v-else d="M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H9l-5 3v-3a2 2 0 0 1-1-2V6a2 2 0 0 1 2-2Zm3 5h8m-8 4h5" />
  </svg>
</template>
