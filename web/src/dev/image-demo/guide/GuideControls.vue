<script setup lang="ts">
import { Moon, RefreshCw, RotateCcw, Sun, Trash2 } from '@/shared/icons'
import type { DemoFault } from '../protocol'
import ChoiceGroup from './ChoiceGroup.vue'
import { DEVICES, FAULTS, ROUTES, ROUTE_LABELS, type DeviceId } from './types'
import { BUTTON } from './ui'

defineProps<{
  ready: boolean
  fault: DemoFault
  device: DeviceId
  frameWidth: number
  dark: boolean
}>()
const emit = defineEmits<{
  open: [path: string]
  fault: [fault: DemoFault]
  device: [device: DeviceId]
  theme: []
  restart: []
  reload: []
  clearMemory: []
}>()

const quickOpen = [
  { path: ROUTES.draw, label: '画图' },
  { path: ROUTES.history, label: '历史图片' },
  { path: ROUTES.agent, label: 'Agent 工具' },
  { path: ROUTES.list, label: '对话列表' },
  { path: ROUTES.agentSettings, label: 'Agent 设置' },
]
</script>

<template>
  <section aria-labelledby="guide-controls" class="flex flex-col gap-3">
    <h2 id="guide-controls" class="sr-only">演示控制</h2>
    <div role="group" aria-labelledby="guide-quick-open" class="flex flex-col gap-1">
      <span id="guide-quick-open" class="text-xs text-ink-2">打开</span>
      <div class="flex flex-wrap gap-1">
        <button
          v-for="entry in quickOpen"
          :key="entry.path"
          type="button"
          :class="BUTTON"
          :disabled="!ready"
          :title="ROUTE_LABELS[entry.path]"
          @click="emit('open', entry.path)"
        >
          {{ entry.label }}
        </button>
      </div>
    </div>

    <ChoiceGroup
      legend="下一次生成"
      name="guide-fault"
      :options="FAULTS"
      :model-value="fault"
      :disabled="!ready"
      @update:model-value="emit('fault', $event)"
    >
      <p class="mt-1 text-meta text-ink-3">只影响下一次生成，用完自动回到「正常」。</p>
    </ChoiceGroup>

    <ChoiceGroup
      legend="应用宽度"
      name="guide-device"
      :options="DEVICES"
      :model-value="device"
      @update:model-value="emit('device', $event)"
    >
      <p class="mt-1 text-meta tabular-nums text-ink-3">实际 {{ frameWidth }}px</p>
    </ChoiceGroup>

    <div class="flex flex-wrap gap-1">
      <button type="button" :class="BUTTON" :aria-pressed="dark" @click="emit('theme')">
        <Moon v-if="dark" class="h-4 w-4" aria-hidden="true" />
        <Sun v-else class="h-4 w-4" aria-hidden="true" />
        深色
      </button>
      <button
        type="button"
        :class="BUTTON"
        :disabled="!ready"
        title="像浏览器刷新一样重新载入应用页，停在当前页面；模拟后端保留对话、文件和排队消息（进行中的生成不保留）"
        @click="emit('reload')"
      >
        <RefreshCw class="h-4 w-4" aria-hidden="true" />
        刷新页面
      </button>
      <button
        type="button"
        :class="BUTTON"
        title="重新载入应用，模拟后端回到初始数据"
        @click="emit('restart')"
      >
        <RotateCcw class="h-4 w-4" aria-hidden="true" />
        重新开始
      </button>
      <button
        type="button"
        :class="BUTTON"
        title="清掉演示里的应用记住的一切（模式、模型、画图模型、各模型的画图参数、未保存的 Agent 修改、显示偏好），再重新开始；本页的勾选和同源开发应用的数据都不动"
        @click="emit('clearMemory')"
      >
        <Trash2 class="h-4 w-4" aria-hidden="true" />
        清空记忆
      </button>
    </div>
  </section>
</template>
