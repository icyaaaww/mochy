<script setup lang="ts">
import { computed } from 'vue'
import type { Message } from '@/features/chat'
import { useModelManagement } from '@/features/chat/composables/useModelManagement'
import { useAgentManagement } from '@/features/agent'
import { speakerModelOf } from '@/features/chat/utils/conversationLabels'
import { responderAvatars } from '@/features/chat/utils/responders'
import ModelAvatar from '../ModelAvatar.vue'

const props = defineProps<{
  message: Message
  animate?: boolean
}>()

const { getModelById } = useModelManagement()
const { agents } = useAgentManagement()

const agentInfo = computed(() => {
  if (props.message.mode !== 'agent') return null
  const found = agents.value.find((a) => a.id === props.message.agent)?.name
  return { name: found || props.message.agent_name || 'Agent' }
})

const senderModel = computed(() => {
  const ref = speakerModelOf(props.message)
  if (!ref) return
  const fallback = props.message.model ?? ref
  return getModelById(ref) ?? { id: fallback, name: fallback }
})

const senderAvatars = computed(() =>
  responderAvatars([
    { mode: props.message.mode, model: senderModel.value?.id, agent_id: props.message.agent },
  ])
)
</script>

<template>
  <div
    v-if="agentInfo || senderModel"
    data-message-chrome
    data-testid="message-sender"
    :class="[
      'flex max-w-full min-w-0 items-center gap-2 mb-1 ml-1',
      animate ? 'ai-label-animate' : '',
    ]"
  >
    <ModelAvatar :avatars="senderAvatars" size="message" class="shrink-0" />
    <!-- Name and model share a baseline; the model is the quieter second voice. -->
    <div class="flex min-w-0 items-baseline gap-2">
      <span class="truncate text-sm font-medium text-ink-soft">{{
        agentInfo?.name ?? senderModel?.name
      }}</span>
      <span v-if="agentInfo && senderModel?.name" class="truncate text-xs text-ink-3">{{
        senderModel.name
      }}</span>
    </div>
  </div>
</template>

<style scoped>
/* The agent's name slides in beside its bubble, on the layout spring. */
.ai-label-animate {
  animation:
    label-slide-in var(--motion-layout-duration) var(--motion-flow-layout) backwards,
    message-surface-fade var(--motion-fade-duration) var(--motion-flow-fade) backwards;
  animation-delay: var(--entry-delay, 0ms);
}

@keyframes label-slide-in {
  from {
    transform: translateX(-12px);
  }
}

@keyframes message-surface-fade {
  from {
    opacity: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .ai-label-animate {
    animation: none;
  }
}
</style>
