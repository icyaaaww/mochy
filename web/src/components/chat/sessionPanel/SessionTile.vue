<script setup lang="ts">
import type { Component } from 'vue'

// One quick tile: icon, a label, and the value that says the current state.
defineProps<{
  icon: Component
  label: string
  value: string
  /** Lit: the thing it stands for is on (a computer mounted, tools enabled). */
  on?: boolean
  /** Its detail is the one shown below / drilled into. */
  selected?: boolean
  lamp?: 'ok' | 'off' | 'run'
  /** The value shows blurred under this note: "开发中" for what is not built
   *  yet, or why there is nothing to choose. A noted tile does not open. */
  note?: string
  disabled?: boolean
}>()
const lampClass = { ok: 'bg-lamp-ok', off: 'border border-ink-3', run: 'bg-lamp-run' }
</script>

<template>
  <button
    type="button"
    class="session-tile"
    :class="{ 'is-on': on, 'is-selected': selected, 'is-veiled': !!note }"
    :disabled="disabled || !!note"
    :aria-expanded="selected"
  >
    <span class="tile-icon"><component :is="icon" :size="16" /></span>
    <span class="tile-text">
      <span class="tile-label">{{ label }}</span>
      <span v-if="note" class="tile-value tile-veiled"
        ><span class="veil-blur" aria-hidden="true">{{ value }}</span
        ><span class="veil-note">{{ note }}</span></span
      >
      <span v-else class="tile-value">
        <span v-if="lamp" class="tile-lamp" :class="lampClass[lamp]" aria-hidden="true" />{{
          value
        }}
      </span>
    </span>
  </button>
</template>

<style scoped>
.session-tile {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 10px;
  border-radius: 12px;
  text-align: left;
  background: var(--fill-1);
  transition:
    background-color 160ms ease,
    box-shadow 160ms ease;
}
.session-tile:hover {
  background: var(--fill-2);
}
.session-tile:disabled {
  opacity: 0.45;
  pointer-events: none;
}
.session-tile.is-selected {
  box-shadow: inset 0 0 0 1px hsl(var(--primary) / 0.45);
}
.tile-icon {
  display: grid;
  place-items: center;
  flex-shrink: 0;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  color: var(--ink-3);
  background: hsl(var(--background) / 0.6);
}
.session-tile.is-on .tile-icon {
  color: hsl(var(--primary));
  background: var(--accent-fill-1);
}
.tile-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.tile-label {
  font-size: 11px;
  color: var(--ink-2);
}
.tile-value {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tile-veiled {
  /* The preview and the label share one cell: the wider of the two sizes it. */
  display: grid;
  overflow: visible;
}
.tile-veiled > span {
  grid-area: 1 / 1;
}
.veil-blur {
  filter: blur(3px);
  opacity: 0.6;
  user-select: none;
}
.veil-note {
  font-weight: 500;
  color: var(--ink-2);
}
/* Not dimmed like a disabled tile: the blur says it, the label stays readable. */
.session-tile.is-veiled:disabled {
  opacity: 1;
}
.session-tile.is-veiled .tile-icon {
  filter: blur(1.5px);
}
.tile-lamp {
  width: 7px;
  height: 7px;
  flex-shrink: 0;
  border-radius: 50%;
}
</style>
