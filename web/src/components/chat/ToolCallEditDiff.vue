<script setup lang="ts">
import { computed } from 'vue'
import type { FriendlyEditItem, FriendlyEditLine } from './toolCallFriendly'

// The edit's diff as the hover preview shows it: removed lines red with "-", added green with "+".
const props = defineProps<{ edits: FriendlyEditItem[] }>()

interface DiffGroup {
  id: string
  kind: 'old' | 'new'
  sign: '-' | '+'
  lines: FriendlyEditLine[]
}

// Lines that arrive after it is on screen (an edit streaming in) fade in. Keyed by
// place, not text: the line being typed grows in place instead of mounting anew.
const mounted = new Set<string>()
const diffGroupsByEditId = computed<Record<string, DiffGroup[]>>(() => {
  return Object.fromEntries(
    props.edits.map((item) => {
      const groups: DiffGroup[] = []
      if (item.oldLines.length) {
        groups.push({
          id: `${item.id}-old`,
          kind: 'old',
          sign: '-',
          lines: item.oldLines,
        })
      }
      if (item.newLines.length) {
        groups.push({
          id: `${item.id}-new`,
          kind: 'new',
          sign: '+',
          lines: item.newLines,
        })
      }
      return [item.id, groups]
    })
  )
})
const lineKey = (group: DiffGroup, index: number) => `${group.id}:${index}`
// The lines it has when it mounts show as they are; one arriving later is new.
for (const groups of Object.values(diffGroupsByEditId.value))
  for (const group of groups) group.lines.forEach((_, index) => mounted.add(lineKey(group, index)))
</script>

<template>
  <div class="space-y-1.5">
    <div v-for="item in edits" :key="item.id" class="min-w-0">
      <div class="grid gap-1 overflow-hidden rounded-md bg-fill-1 p-1">
        <div
          v-for="group in diffGroupsByEditId[item.id]"
          :key="group.id"
          class="overflow-hidden rounded"
          :class="group.kind === 'old' ? 'bg-destructive/10' : 'bg-emerald-500/10'"
          :data-diff="group.kind"
        >
          <div
            v-for="(line, index) in group.lines"
            :key="lineKey(group, index)"
            class="grid min-h-4 grid-cols-[2.5rem_1rem_minmax(0,1fr)] gap-1.5"
            :class="mounted.has(lineKey(group, index)) ? '' : 'tool-append-fade'"
          >
            <span class="pt-0.5 text-right font-mono text-meta leading-4 text-ink-3">
              {{ line.lineNumber || ' ' }}
            </span>
            <span
              class="pt-0.5 text-right font-mono text-meta leading-4"
              :class="group.kind === 'old' ? 'text-destructive/70' : 'text-emerald-600'"
            >
              {{ group.sign }}
            </span>
            <span
              class="block whitespace-pre-wrap px-2 py-0 font-mono text-xs leading-4 text-ink-soft [overflow-wrap:anywhere]"
            >
              {{ line.text || ' ' }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
