<script setup lang="ts">
// A long input or output inside a tool's details, folded like a long command: two lines
// and the top half of the third show (a list: four rows and half the fifth), the top
// stays put and the bottom edge fades. A line cut through says there is more, where a
// fold on a whole line reads as the end. Only the reader opens it: its caller keeps the
// state with useInnerFold.
//
// Text keeps its toggle in the corner, its width kept clear of the text
// (--fold-reserve); a list has it below, as the long-content toggle.
import { computed, ref } from 'vue'
import { ChevronDown, ChevronUp } from '@/shared/icons'
import { useHeightFold } from '../useHeightFold'
import { useToolInnerFoldForceOpen } from '../useToolAutoDisclosure'

const props = withDefaults(
  defineProps<{
    collapsible: boolean
    /** The folded height, cutting through the last line shown. */
    foldedHeight: string
    toggle?: 'corner' | 'below'
    pin?: 'top' | 'bottom'
  }>(),
  { toggle: 'corner', pin: 'top' }
)

const open = defineModel<boolean>('open', { required: true })
const forceOpen = useToolInnerFoldForceOpen()
const content = ref<HTMLElement>()
const fold = useHeightFold(content)
const effectiveCollapsible = computed(() => props.collapsible && !forceOpen.value)
const folded = computed(() => effectiveCollapsible.value && !open.value)
const clipped = computed(() => folded.value || fold.moving.value)
const corner = computed(() => effectiveCollapsible.value && props.toggle === 'corner')
const mask = computed(() => {
  if (!effectiveCollapsible.value) return {}
  const openness = fold.openness.value
  const edge = openness === undefined ? (folded.value ? 0 : 1) : openness
  if (edge >= 1) return {}
  const direction = props.pin === 'bottom' ? 'to top' : 'to bottom'
  // Only the line cut through fades: the whole lines on the pinned side stay legible.
  const gradient = `linear-gradient(${direction}, black calc(100% - 0.5rem), rgb(0 0 0 / ${+edge.toFixed(3)}) 100%)`
  return { maskImage: gradient, WebkitMaskImage: gradient }
})
const toggleFold = () => fold.toggle(() => (open.value = !open.value))
</script>

<template>
  <div :class="corner ? 'relative' : ''">
    <!-- The folded height is a class: the fold's motion writes and clears inline heights. -->
    <div
      ref="content"
      :data-fold-pin="pin"
      :class="[
        folded ? 'max-h-(--fold-height)' : '',
        clipped ? 'overflow-hidden' : '',
        clipped && pin === 'bottom' ? 'flex flex-col justify-end [&>*]:shrink-0' : '',
      ]"
      :style="[
        { '--fold-height': foldedHeight },
        corner ? { '--fold-reserve': '3.5rem' } : {},
        mask,
      ]"
    >
      <!-- Folded and at rest, a list need only mount what shows. -->
      <slot :resting-folded="folded && !fold.moving.value" />
    </div>
    <button
      v-if="effectiveCollapsible"
      type="button"
      data-share-ui="true"
      class="flex cursor-pointer items-center gap-0.5 text-xs text-ink-3 hover:text-ink-soft"
      :class="
        corner
          ? [
              'absolute right-0 z-10 h-[1.2rem] rounded-sm bg-fill-1 pl-1 pr-0.5 leading-none',
              pin === 'bottom' ? 'top-0' : 'bottom-0',
            ]
          : 'mt-1'
      "
      :aria-expanded="open"
      :aria-label="open ? '收起内容' : '展开全部内容'"
      @click="toggleFold"
    >
      <template v-if="corner && pin === 'bottom'">
        <ChevronUp v-if="!open" class="h-3.5 w-3.5" />
        <ChevronDown v-else class="h-3.5 w-3.5" />
      </template>
      <template v-else>
        <ChevronDown v-if="!open" class="h-3.5 w-3.5" />
        <ChevronUp v-else class="h-3.5 w-3.5" />
      </template>
      {{ open ? '收起' : '展开' }}
    </button>
  </div>
</template>
