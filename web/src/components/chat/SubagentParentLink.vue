<script setup lang="ts">
import { computed } from 'vue'
import { storeToRefs } from 'pinia'
import { ArrowLeft } from '@/shared/icons'
import type { Conversation } from '@/features/chat'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useRouter } from 'vue-router'
import { subagentStarter } from './conversationListDisplay'

// A sub-agent conversation links back to the conversation that started it.
const props = defineProps<{ conversation?: Conversation | null }>()
const { conversations } = storeToRefs(useChatStore())
const router = useRouter()

const parentId = computed(() => props.conversation?.origin?.parent_session_id ?? '')
const label = computed(
  () => (props.conversation && subagentStarter(props.conversation, conversations.value)) || '父会话'
)
const hint = computed(() => `返回父会话：${label.value}`)
</script>

<template>
  <button
    v-if="parentId"
    type="button"
    data-parent-conversation
    class="header-chip parent-link"
    :aria-label="hint"
    :title="hint"
    @click="router.push({ name: 'conversation', params: { id: parentId } })"
  >
    <ArrowLeft class="h-4 w-4 shrink-0" />
    <span class="truncate">{{ label }}</span>
  </button>
</template>

<style scoped>
/* Same chip as the conversation map toggle beside it. */
.parent-link {
  display: flex;
  align-items: center;
  gap: 7px;
  max-width: 16rem;
  border-radius: 22px;
  height: 36px;
  padding: 0 12px;
  font-size: 12px;
}
.parent-link:hover {
  color: hsl(var(--primary));
  background: var(--accent-fill-1);
}
@media (max-width: 600px) {
  .parent-link {
    padding: 0 8px;
  }
  .parent-link span {
    display: none;
  }
}
</style>
