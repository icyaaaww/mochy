<script setup lang="ts">
import { computed, ref } from 'vue'
import { storeToRefs } from 'pinia'
import { ChevronDown, ChevronUp } from '@/shared/icons'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useRetainedRef } from './retainedState'
import { useHeightFold } from './useHeightFold'
import { useAppendedFade } from './useAppendedFade'

const props = defineProps<{
  text: string
  collapsible: boolean
  contentClass?: string
  /** Unique among its siblings in the tool call; keeps the reader's fold across remounts. */
  retainName: string
}>()

const { secondaryLongContentAutoCollapse } = storeToRefs(usePreferenceStore())
const initialExpanded = () => !secondaryLongContentAutoCollapse.value
// A remount renders the restored fold through the classes alone: no inline animation styles.
const expanded = useRetainedRef(`fold:${props.retainName}`, initialExpanded)
const contentEl = ref<HTMLElement>()
// The same fold as a long command's: its height on the layout spring, a toggle
// mid-flight bending from the frame on screen.
const fold = useHeightFold(contentEl)
const folded = computed(() => props.collapsible && !expanded.value)
// The edge fade comes in as the block folds and goes as it opens, with the height.
const mask = computed(() => {
  const openness = fold.openness.value
  const edge = openness === undefined ? (folded.value ? 0 : 1) : openness
  if (edge >= 1) return {}
  const gradient = `linear-gradient(to bottom, black 40%, rgb(0 0 0 / ${+edge.toFixed(3)}) 100%)`
  return { maskImage: gradient, WebkitMaskImage: gradient }
})

const toggle = () => fold.toggle(() => (expanded.value = !expanded.value))
// Text streaming in (a tool's arguments, its output) fades in as it is appended.
const shown = useAppendedFade(() => props.text)
</script>

<template>
  <div class="relative">
    <div
      ref="contentEl"
      :class="[contentClass, folded ? 'max-h-[2.9rem] overflow-hidden' : '']"
      :style="mask"
    >
      {{ shown.base
      }}<span v-for="run in shown.runs" :key="run.key" class="tool-append-fade">{{
        run.text
      }}</span>
    </div>
    <button
      v-if="collapsible"
      class="flex items-center gap-0.5 text-xs text-ink-3 hover:text-ink-soft mt-1 cursor-pointer"
      @click="toggle"
    >
      <ChevronDown v-if="!expanded" class="w-3.5 h-3.5" />
      <ChevronUp v-else class="w-3.5 h-3.5" />
      {{ expanded ? '收起' : '展开' }}
    </button>
  </div>
</template>
