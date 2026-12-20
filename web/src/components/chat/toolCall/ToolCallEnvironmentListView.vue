<script setup lang="ts">
import { computed } from 'vue'
import { Laptop, Server } from '@/shared/icons'
import type {
  FriendlyEnvironmentListView,
  FriendlyEnvironmentState,
} from './environmentTools/environmentToolView'

const props = defineProps<{
  list: FriendlyEnvironmentListView
}>()

const MAX_VISIBLE = 8

const STATE_LABELS: Record<Exclude<FriendlyEnvironmentState, ''>, string> = {
  offline: '离线',
  mounted: '已挂载',
  unmounted: '未挂载',
}

const visible = computed(() => {
  const { environments, currentId } = props.list
  const rows = environments.slice(0, MAX_VISIBLE)
  if (!currentId || rows.some((env) => env.id === currentId)) return rows
  const current = environments.find((env) => env.id === currentId)
  return current ? [current, ...rows.slice(0, MAX_VISIBLE - 1)] : rows
})
const hiddenCount = computed(() => props.list.environments.length - visible.value.length)
</script>

<template>
  <div class="mt-2 space-y-1 text-xs">
    <div v-if="list.environments.length === 0" class="text-ink-3">
      {{ list.allSessions ? '还没有任何环境' : '这个会话还没有环境' }}
    </div>
    <template v-else>
      <ul class="space-y-0.5">
        <li
          v-for="env in visible"
          :key="env.id"
          class="flex min-w-0 items-center gap-1.5 px-0.5 text-ink-3"
        >
          <component
            :is="env.isMachine ? Laptop : Server"
            class="h-3 w-3 shrink-0 text-ink-3"
            aria-hidden="true"
          />
          <span class="min-w-0 shrink truncate text-ink-soft" :title="env.id">
            {{ env.name || env.id }}
          </span>
          <span v-if="list.currentId && list.currentId === env.id" class="shrink-0 text-primary"
            >当前</span
          >
          <span v-if="env.platform" class="min-w-0 truncate font-mono" :title="env.platform">
            {{ env.platform }}
          </span>
          <span
            v-if="env.state"
            class="ml-auto shrink-0 rounded-sm bg-fill-1 px-1 py-0.5 text-xs leading-none"
            :class="env.state === 'mounted' ? 'text-ink-soft' : 'text-ink-2'"
          >
            {{ STATE_LABELS[env.state] }}
          </span>
        </li>
      </ul>
      <div class="px-0.5 text-meta text-ink-3">
        {{ hiddenCount > 0 ? `...+${hiddenCount}，` : '' }}共 {{ list.environments.length }} 个
      </div>
    </template>
  </div>
</template>
