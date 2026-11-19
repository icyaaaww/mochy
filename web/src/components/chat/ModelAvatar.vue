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
  sm: { box: 'w-8 h-8', cell: 'w-[18px] h-[18px]', overlap: 2, bubble: 'w-4 h-4', agent: 'lg' },
  md: {
    box: 'w-6 h-6',
    cell: 'w-[12px] h-[12px]',
    overlap: 1.5,
    bubble: 'w-3.5 h-3.5',
    agent: 'md',
  },
  title: {
    box: 'w-7 h-7',
    cell: 'w-[14px] h-[14px]',
    overlap: 1.5,
    bubble: 'w-4 h-4',
    agent: 'title',
  },
  // The assistant message label: one sender, the composer pill's 20px circle.
  message: {
    box: 'w-5 h-5',
    cell: 'w-[10px] h-[10px]',
    overlap: 1,
    bubble: 'w-3.5 h-3.5',
    agent: 'sm',
  },
} as const
const dim = computed(() => dims[props.size])

// The list's 18px cells hold the Agent avatar at the same 18px as a model cell. A compact cell
// (10-14px) would make the corner mark illegible, so there an Agent shows just its model or symbol.
type CellKind = 'agent' | 'image' | 'symbol'
function cellKind(item: AvatarItem): CellKind {
  if (item.type !== 'agent') return 'image'
  if (props.size === 'sm') return 'agent'
  return item.modelId ? 'image' : 'symbol'
}
const cellModelId = (item: AvatarItem) => (item.type === 'agent' ? item.modelId : item.id)

function cellOverlapStyle(idx: number): Record<string, string> {
  const d = dim.value.overlap
  // Each icon shifts diagonally towards center; z-index ascending clockwise for pinwheel layering
  const styles: Record<number, { transform: string; zIndex: string }> = {
    0: { transform: `translate(${d}px, ${d}px)`, zIndex: '1' },
    1: { transform: `translate(-${d}px, ${d}px)`, zIndex: '2' },
    2: { transform: `translate(${d}px, -${d}px)`, zIndex: '4' },
    3: { transform: `translate(-${d}px, -${d}px)`, zIndex: '3' },
  }
  return styles[idx] ?? {}
}
</script>

<template>
  <!-- Fallback: no items -->
  <div
    v-if="validItems.length === 0"
    :class="[
      dim.box,
      'rounded-full bg-accent-fill-1 flex items-center justify-center text-primary',
    ]"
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
      dim.box,
      'rounded-lg bg-fill-1 grid grid-cols-2 items-center justify-items-center overflow-hidden',
    ]"
  >
    <div
      v-for="(item, idx) in validItems.slice(0, 4)"
      :key="idx"
      :class="[
        dim.cell,
        'relative rounded-full flex items-center justify-center',
        cellKind(item) === 'agent'
          ? 'overflow-visible'
          : cellKind(item) === 'symbol'
            ? 'bg-fill-1 text-primary/75'
            : 'overflow-hidden bg-fill-1',
      ]"
      :style="cellOverlapStyle(idx)"
    >
      <AgentIcon v-if="cellKind(item) === 'agent'" :model-id="item.modelId" size="xs" />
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
