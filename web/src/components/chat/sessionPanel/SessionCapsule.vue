<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { Laptop, Lock, PanelRight } from '@/shared/icons'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { useConversationMount } from './conversationMount'

// The header's way into the session panel. Calm and neutral by default; shows
// mounted computer status or running count, and a subtle accent lock state only
// when environment lock is enabled.
const props = defineProps<{
  conversationId?: string | null
  open: boolean
  running: number
  envLocked?: boolean
  isolated?: boolean
}>()

const machines = useMachineStore()
// Always in the header, so it is what reads the devices and this conversation's mount.
onMounted(() => machines.showMount(props.conversationId))
watch(() => props.conversationId, machines.showMount)
const conversationMount = useConversationMount(
  () => props.conversationId,
  () => Boolean(props.envLocked ?? props.isolated)
)
const isLocked = conversationMount.envLocked
// A mount is worth showing only where there was a choice of where to work.
const mounted = computed(() =>
  machines.choosesMount ? conversationMount.mounted.value : undefined
)
const focusName = conversationMount.focusLabel
const label = computed(() =>
  [
    '会话面板',
    isLocked.value ? `已锁定环境 · ${focusName.value}` : undefined,
    !isLocked.value &&
      mounted.value &&
      `已挂载 ${mounted.value.name}${mounted.value.online ? '' : '（离线）'}`,
    props.running && `${props.running} 个运行中`,
  ]
    .filter(Boolean)
    .join('，')
)
</script>

<template>
  <button
    type="button"
    data-session-capsule
    :data-state="isLocked ? 'locked' : undefined"
    class="header-chip session-capsule"
    :class="{ 'is-open': open, 'is-bare': !isLocked && !mounted && !running }"
    :aria-expanded="open"
    :aria-label="label"
    :title="label"
  >
    <template v-if="isLocked">
      <Lock :size="15" aria-hidden="true" />
      <span class="capsule-locked-text">{{ focusName }}</span>
    </template>
    <template v-else-if="mounted">
      <Laptop :size="16" aria-hidden="true" />
      <span
        class="ms-lamp"
        :class="mounted.online ? 'ms-lamp-ok' : 'ms-lamp-off'"
        aria-hidden="true"
      />
    </template>
    <span v-if="(isLocked || mounted) && running" class="divider" aria-hidden="true" />
    <span v-if="running" class="running" aria-hidden="true"
      ><span class="ms-lamp ms-lamp-run" />{{ running }}</span
    >
    <PanelRight v-if="!isLocked && !mounted && !running" :size="20" aria-hidden="true" />
  </button>
</template>

<style scoped>
.session-capsule {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 44px;
  padding: 0 14px;
  border-radius: 22px;
  font-size: var(--text-xs);
  font-weight: 500;
  font-variant-numeric: tabular-nums;
  transition:
    color 160ms ease,
    background-color 160ms ease;
}
.session-capsule.is-bare {
  width: 44px;
  padding: 0;
  justify-content: center;
}
.session-capsule:hover,
.session-capsule.is-open {
  color: var(--ink);
  background: var(--fill-1);
}
.session-capsule.is-open {
  color: var(--accent-ink);
  background: var(--accent-fill-1);
}
.divider {
  width: 1px;
  height: 14px;
  background: var(--line);
}
.running {
  display: flex;
  align-items: center;
  gap: 5px;
}
.session-capsule[data-state='locked'] {
  color: var(--accent-ink);
  background: var(--accent-fill-1);
}
.session-capsule[data-state='locked']:hover,
.session-capsule[data-state='locked'].is-open {
  background: var(--accent-fill-2);
}
.capsule-locked-text {
  white-space: nowrap;
}
</style>
