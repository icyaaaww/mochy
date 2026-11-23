<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { Laptop, PanelRight } from '@/shared/icons'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { useConversationMount } from './conversationMount'

// The header's way into the session panel. It also says, without opening it, the two
// things worth knowing at a glance: is a computer mounted, and how much is running.
const props = defineProps<{ conversationId?: string | null; open: boolean; running: number }>()

const machines = useMachineStore()
// Always in the header, so it is what reads the devices and this conversation's mount.
onMounted(() => machines.showMount(props.conversationId))
watch(() => props.conversationId, machines.showMount)
const conversationMount = useConversationMount(() => props.conversationId)
// A mount is worth showing only where there was a choice of where to work.
const mounted = computed(() =>
  machines.choosesMount ? conversationMount.mounted.value : undefined
)
const label = computed(() =>
  [
    '会话面板',
    mounted.value && `已挂载 ${mounted.value.name}${mounted.value.online ? '' : '（离线）'}`,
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
    class="header-chip session-capsule"
    :class="{ 'is-open': open, 'is-bare': !mounted && !running }"
    :aria-expanded="open"
    :aria-label="label"
    :title="label"
  >
    <template v-if="mounted">
      <Laptop :size="16" aria-hidden="true" />
      <span
        class="lamp"
        :class="mounted.online ? 'bg-lamp-ok' : 'border border-ink-3'"
        aria-hidden="true"
      />
    </template>
    <span v-if="mounted && running" class="divider" aria-hidden="true" />
    <span v-if="running" class="running" aria-hidden="true"
      ><span class="lamp bg-lamp-run" />{{ running }}</span
    >
    <PanelRight v-if="!mounted && !running" :size="20" aria-hidden="true" />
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
  font-size: 12px;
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
  color: hsl(var(--primary));
  background: var(--accent-fill-1);
}
.lamp {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
}
.divider {
  width: 1px;
  height: 14px;
  background: hsl(var(--border));
}
.running {
  display: flex;
  align-items: center;
  gap: 5px;
}
</style>
