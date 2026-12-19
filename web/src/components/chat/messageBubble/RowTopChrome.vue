<script setup lang="ts">
import CompactionDivider from '../compaction/CompactionDivider.vue'
import { revealCompactionDivider } from '../compaction/compactionDividerMotion'
import type { CompactionDividerState } from '../compaction/useCompactionDividerState'
import MessageTimeSeparator from '../MessageTimeSeparator.vue'
import { useFlowEnterMotion } from '../useFlowEnterMotion'

const props = defineProps<{
  rowKey: string
  timestamp: number
  sharing?: boolean
  showTimeSeparator?: boolean
  animateTimeSeparator?: boolean
  dividerState?: CompactionDividerState
  dividerSummary?: string
  animateDivider?: boolean
}>()

const emit = defineEmits<{
  'divider-entered': []
}>()

// A time separator on a newly arriving row opens its space on the layout spring and
// fades in, rather than snapping in at full height.
const timeEntry = useFlowEnterMotion({ clip: true, fade: true })
// The compaction divider opens in layout on the layout spring while keeping a pinned
// viewport anchored frame-by-frame. Only a cancelled/failed pending divider plays a collapse leave.
const dividerEntry = useFlowEnterMotion({ clip: true, fade: true, pin: true })
const enterDivider = (el: Element, done: () => void) => {
  dividerEntry.enter(el, done)
  if ((el as HTMLElement).dataset.flowEnter !== 'false') revealCompactionDivider(el)
}
const leaveDivider = (el: Element, done: () => void) => {
  if ((el as HTMLElement).dataset.dividerState === 'compacting' && !props.sharing) {
    dividerEntry.leave(el, done)
  } else {
    done()
  }
}
</script>

<template>
  <Transition
    :css="false"
    :appear="animateDivider"
    @before-enter="dividerEntry.beforeEnter"
    @enter="enterDivider"
    @enter-cancelled="dividerEntry.cancel"
    @after-enter="emit('divider-entered')"
    @leave="leaveDivider"
    @leave-cancelled="dividerEntry.cancel"
  >
    <CompactionDivider
      v-if="dividerState"
      :state="dividerState"
      :summary="dividerState === 'completed' ? dividerSummary : undefined"
      :row-key="rowKey"
      :data-flow-enter="animateDivider ? 'true' : 'false'"
      :class="{ hidden: sharing }"
    />
  </Transition>
  <Transition
    :css="false"
    :appear="animateTimeSeparator"
    @before-enter="timeEntry.beforeEnter"
    @enter="timeEntry.enter"
    @enter-cancelled="timeEntry.cancel"
  >
    <div
      v-if="showTimeSeparator"
      class="flow-root"
      :data-flow-enter="animateTimeSeparator ? 'true' : 'false'"
    >
      <MessageTimeSeparator :timestamp="timestamp" />
    </div>
  </Transition>
</template>
