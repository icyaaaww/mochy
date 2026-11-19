<template>
  <!-- A warning under a list row's name that is a control of its own: it sits above the
       row's stretched link, as the row's switch does, and opens where it is fixed. -->
  <button type="button" class="row-warn">
    <AlertCircle :size="12" class="shrink-0" aria-hidden="true" /><span class="truncate"
      ><slot
    /></span>
  </button>
</template>

<script setup lang="ts">
import { AlertCircle } from '@/shared/icons'
</script>

<style scoped>
.row-warn {
  position: relative;
  z-index: 1;
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  min-width: 0;
  border-radius: 4px;
  color: var(--warn-ink);
}
.row-warn:hover {
  text-decoration: underline;
  text-underline-offset: 2px;
}
.row-warn:focus-visible {
  outline: 2px solid var(--mark);
  outline-offset: 2px;
}
/* A coarse pointer gets a taller target than the 16px line: down into the row's padding,
   not up over the name above it, which is the row's own link. */
@media (pointer: coarse) {
  .row-warn::after {
    content: '';
    position: absolute;
    inset: 0 -4px -12px;
  }
}
</style>
