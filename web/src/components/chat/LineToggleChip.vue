<script setup lang="ts">
import { ChevronDown } from '@/shared/icons'

// A line row's branch count: the visible toggle and the space the row keeps
// for it render this same chip, so the two cannot drift apart. `branches` are
// the ones under the row; the chip counts the row too.
defineProps<{ branches: number; expanded: boolean }>()
</script>

<template>
  <span class="line-toggle-chip">
    <span class="tabular-nums">{{ branches + 1 }}</span
    ><span>枝</span>
    <ChevronDown
      class="line-toggle-chevron"
      :class="{ 'is-expanded': expanded }"
      aria-hidden="true"
    />
  </span>
</template>

<style scoped>
.line-toggle-chip {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  height: 16px;
  padding: 0 4px 0 6px;
  border: 1px solid var(--line);
  border-radius: 9999px;
  font-size: 10px;
  line-height: 1;
  white-space: nowrap;
  color: var(--ink-2);
  transition:
    color 150ms,
    background-color 150ms,
    border-color 150ms;
}
.line-toggle-chevron {
  width: 10px;
  height: 10px;
  transition: rotate 200ms ease;
}
.line-toggle-chevron.is-expanded {
  rotate: 180deg;
}
@media (prefers-reduced-motion: reduce) {
  .line-toggle-chip,
  .line-toggle-chevron {
    transition: none;
  }
}
</style>
