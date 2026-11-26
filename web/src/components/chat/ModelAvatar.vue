<script setup lang="ts">
import { computed } from 'vue'
import { MessageSquare } from '@/shared/icons'
import type { AvatarItem } from '@/features/chat/types'
import AgentIcon from './AgentIcon.vue'
import AgentAvatar from './agent/AgentAvatar.vue'
import AgentSymbol from './AgentSymbol.vue'
import type { AgentState } from './agentState'

const props = withDefaults(
  defineProps<{
    avatars?: AvatarItem[]
    /** sm: list 32px, md: compact list 24px, title: conversation title 28px, message: 20px. */
    size?: 'sm' | 'md' | 'title' | 'message'
    /** A single Agent avatar shows the run's state; grid cells are too small and stay at rest. */
    state?: AgentState
  }>(),
  {
    avatars: undefined,
    size: 'sm',
    state: 'rest',
  }
)

const validItems = computed(() => props.avatars?.filter((m) => m && m.id) ?? [])

const dims = {
  // the conversation list's avatar: the prototype's 32px
  sm: { px: 32, bubble: 'w-4 h-4', agent: 'lg' },
  md: { px: 24, bubble: 'w-3.5 h-3.5', agent: 'md' },
  title: { px: 28, bubble: 'w-4 h-4', agent: 'title' },
  // The assistant message label: one sender, the composer pill's 20px circle.
  message: { px: 20, bubble: 'w-3.5 h-3.5', agent: 'sm' },
} as const
const dim = computed(() => dims[props.size])

// The group's geometry scales with the box (32px: 20px cells, 2px shift, 10px corners). A cell
// is 5/8 of the box and shifts box/16 towards the centre, so the cells reach the box edge with
// no gap and each covers the centre; the box's corners take the cells' radius, so no cell is cut.
const cells = computed(() => validItems.value.slice(0, 4))
const cellPx = computed(() => (dim.value.px * 5) / 8)
const boxSize = computed(() => ({ width: `${dim.value.px}px`, height: `${dim.value.px}px` }))
const boxStyle = computed(() => ({ ...boxSize.value, borderRadius: `${cellPx.value / 2}px` }))

// The list's 20px cells hold the Agent avatar at the same 20px as a model cell. A compact cell
// would make the corner mark illegible, so there an Agent shows just its model or symbol.
type CellKind = 'agent' | 'image' | 'symbol'
function cellKind(item: AvatarItem): CellKind {
  if (item.type !== 'agent') return 'image'
  if (props.size === 'sm') return 'agent'
  return item.modelId ? 'image' : 'symbol'
}
const cellModelId = (item: AvatarItem) => (item.type === 'agent' ? item.modelId : item.id)

function cellStyle(idx: number): Record<string, string> {
  const d = dim.value.px / 16
  // Two members share one centred row and close in sideways only.
  const dy = cells.value.length === 2 ? 0 : d
  // Each icon shifts diagonally towards center; z-index ascending clockwise for pinwheel layering
  const styles: Record<number, { transform: string; zIndex: string }> = {
    0: { transform: `translate(${d}px, ${dy}px)`, zIndex: '1' },
    1: { transform: `translate(-${d}px, ${dy}px)`, zIndex: '2' },
    2: { transform: `translate(${d}px, -${dy}px)`, zIndex: '4' },
    3: { transform: `translate(-${d}px, -${dy}px)`, zIndex: '3' },
  }
  const size = `${cellPx.value}px`
  return { width: size, height: size, ...styles[idx] }
}
</script>

<template>
  <!-- Fallback: no items -->
  <div
    v-if="validItems.length === 0"
    class="rounded-full bg-accent-fill-1 flex items-center justify-center text-primary"
    :style="boxSize"
  >
    <MessageSquare :class="dim.bubble" />
  </div>

  <!-- Single item: one circle for both; only an Agent carries the corner mark. -->
  <AgentIcon
    v-else-if="validItems.length === 1"
    :model-id="validItems[0]!.type === 'agent' ? validItems[0]!.modelId : validItems[0]!.id"
    :size="dim.agent"
    :mark="validItems[0]!.type === 'agent'"
    :state="state"
  />

  <!-- 2-4 items: 2x2 grid -->
  <div
    v-else
    :class="[
      cells.length === 2 ? 'grid-rows-1' : 'grid-rows-2',
      'bg-fill-1 grid grid-cols-2 items-center justify-items-center overflow-hidden',
    ]"
    :style="boxStyle"
  >
    <div
      v-for="(item, idx) in cells"
      :key="idx"
      :class="[
        'relative rounded-full flex items-center justify-center',
        cellKind(item) === 'agent'
          ? 'overflow-visible'
          : cellKind(item) === 'symbol'
            ? 'bg-fill-1 text-primary/75'
            : 'overflow-hidden bg-fill-1',
      ]"
      :style="cellStyle(idx)"
    >
      <AgentIcon v-if="cellKind(item) === 'agent'" :model-id="item.modelId" size="sm" />
      <AgentSymbol v-else-if="cellKind(item) === 'symbol'" :size="10" />
      <AgentAvatar
        v-else
        :model-id="cellModelId(item)"
        size="fill"
        :mark="false"
        class="w-full h-full"
      />
    </div>
  </div>
</template>
