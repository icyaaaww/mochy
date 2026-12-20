<script setup lang="ts">
import type { Component } from 'vue'

defineProps<{
  icon: Component
  iconSize?: number
  name: string
  chip?: string
  lampClass?: string
  subline?: string
  selected?: boolean
  collapsed?: boolean
}>()

const emit = defineEmits<{
  select: []
}>()
</script>

<template>
  <button
    type="button"
    class="nav-row env-row flex min-h-11 w-full items-start gap-2.5 rounded-md px-2.5 py-2 text-left text-ink transition-colors duration-150"
    :class="{ 'nav-selected': selected, 'justify-center': collapsed }"
    :aria-current="selected ? 'page' : undefined"
    :title="collapsed ? name : undefined"
    @click="emit('select')"
  >
    <span class="nav-icon mt-0.5 grid h-5 w-5 shrink-0 place-items-center text-ink-3">
      <component :is="icon" :size="iconSize ?? 18" aria-hidden="true" />
    </span>
    <span v-if="!collapsed" class="flex min-w-0 flex-1 flex-col">
      <span class="flex min-w-0 items-center gap-1.5">
        <span class="truncate text-sm text-ink">{{ name }}</span>
        <span v-if="chip" class="ms-chip">{{ chip }}</span>
      </span>
      <span class="mt-0.5 flex min-w-0 items-center gap-1.5 text-xs text-ink-3">
        <span v-if="lampClass" class="ms-lamp" :class="lampClass" aria-hidden="true" />
        <slot name="sub">
          <span class="truncate">{{ subline }}</span>
        </slot>
      </span>
    </span>
  </button>
</template>
