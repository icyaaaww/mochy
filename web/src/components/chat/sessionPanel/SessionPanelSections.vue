<script setup lang="ts">
import { ref } from 'vue'
import {
  Check,
  ChevronDown,
  Code2,
  FileText,
  Globe2,
  Loader2,
  Square,
  TerminalSquare,
} from '@/shared/icons'
import AgentSymbol from '../AgentSymbol.vue'
import UsageDetails from '../UsageDetails.vue'
import Collapse from '@/shared/ui/Collapse.vue'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { useConversationMount } from './conversationMount'
import type { DraftConfig, ToolOption } from '@/features/agent/sessionTypes'
import type { ConversationUsage } from '@/features/chat/usage'
import type { SessionResource } from './sessionResources'

export type PanelSection = 'machine' | 'tools' | 'skills' | 'running' | 'usage'

const draft = defineModel<DraftConfig>({ required: true })
const props = defineProps<{
  section: PanelSection
  conversationId?: string | null
  tools: ToolOption[]
  skills: { name: string; description: string }[]
  usage?: ConversationUsage
  running: SessionResource[]
  ended: SessionResource[]
}>()
const emit = defineEmits<{ stop: [item: SessionResource]; open: [item: SessionResource] }>()

const machines = useMachineStore()
const {
  isNew,
  mountedId: mounted,
  error: mountError,
  choose,
} = useConversationMount(() => props.conversationId)
const mounting = ref(false)
async function mount(id: string) {
  if (mounting.value) return
  mounting.value = true
  try {
    await choose(id)
  } finally {
    mounting.value = false
  }
}
function toggleTool(id: string) {
  draft.value.tools = draft.value.tools.includes(id)
    ? draft.value.tools.filter((t) => t !== id)
    : props.tools.filter((t) => [...draft.value.tools, id].includes(t.id)).map((t) => t.id)
}
function toggleSkill(name: string) {
  draft.value.skills = draft.value.skills.includes(name)
    ? draft.value.skills.filter((s) => s !== name)
    : [...draft.value.skills, name]
}
const kindIcon: Record<SessionResource['kind'], unknown> = {
  task: TerminalSquare,
  agent: AgentSymbol,
}
const showEnded = ref(false)
</script>

<template>
  <!-- Computer -->
  <div
    v-if="section === 'machine'"
    class="section-list"
    role="menu"
    aria-label="挂载的电脑"
    :aria-busy="mounting"
  >
    <!-- No machine is somewhere to work only where a sandbox runs. -->
    <button
      v-if="machines.sandbox"
      type="button"
      role="menuitemradio"
      class="row"
      :aria-checked="!mounted"
      @click="mount('')"
    >
      <span class="row-main"><strong>不使用电脑</strong></span>
      <Check v-if="!mounted" :size="14" class="row-check" />
    </button>
    <button
      v-if="machines.hostId"
      type="button"
      role="menuitemradio"
      class="row"
      :aria-checked="mounted === machines.hostId"
      @click="mount(machines.hostId)"
    >
      <span class="h-2 w-2 shrink-0 rounded-full bg-lamp-ok" />
      <span class="row-main"
        ><strong>{{ machines.machineView(machines.hostId)?.name }}</strong
        ><small>运行 Mochy 的这台电脑</small></span
      >
      <Check v-if="mounted === machines.hostId" :size="14" class="row-check" />
    </button>
    <button
      v-for="m in machines.machines"
      :key="m.id"
      type="button"
      role="menuitemradio"
      class="row"
      :aria-checked="mounted === m.id"
      :disabled="!m.online"
      @click="mount(m.id)"
    >
      <span
        class="h-2 w-2 shrink-0 rounded-full"
        :class="m.online ? 'bg-lamp-ok' : 'border border-ink-3'"
      />
      <span class="row-main"
        ><strong>{{ m.name || m.hostname }}</strong
        ><small>{{ m.online ? '在线' : '离线' }} · {{ m.os }}/{{ m.arch }}</small></span
      >
      <Check v-if="mounted === m.id" :size="14" class="row-check" />
    </button>
    <p v-if="mountError" role="alert" class="note is-error">{{ mountError }}</p>
    <p class="note">
      {{
        isNew
          ? '新会话的选择会保存为默认电脑，以后的新会话也会挂上它。'
          : '挂载后 Agent 可在这台电脑上读写文件、运行命令，仅当前会话。'
      }}
    </p>
  </div>

  <!-- Capabilities -->
  <div v-else-if="section === 'tools'" class="section-list">
    <button
      v-for="tool in tools"
      :key="tool.id"
      type="button"
      role="switch"
      class="row"
      :data-cap="tool.id"
      :aria-checked="draft.tools.includes(tool.id)"
      @click="toggleTool(tool.id)"
    >
      <component
        :is="tool.id === 'web' ? Globe2 : tool.id === 's3' ? FileText : Code2"
        :size="16"
        class="row-icon"
      />
      <span class="row-main"
        ><strong>{{ tool.name }}</strong
        ><small>{{ tool.description }}</small></span
      >
      <span class="switch" :class="{ 'is-on': draft.tools.includes(tool.id) }"><span /></span>
    </button>
  </div>

  <!-- Skills -->
  <div v-else-if="section === 'skills'" class="section-list">
    <p v-if="!skills.length" class="note">还没有可用的 Skill。</p>
    <button
      v-for="skill in skills"
      :key="skill.name"
      type="button"
      role="switch"
      class="row"
      :aria-checked="draft.skills.includes(skill.name)"
      @click="toggleSkill(skill.name)"
    >
      <span class="row-main"
        ><strong>{{ skill.name }}</strong
        ><small>{{ skill.description }}</small></span
      >
      <span class="switch" :class="{ 'is-on': draft.skills.includes(skill.name) }"><span /></span>
    </button>
  </div>

  <!-- Running: the background tasks and sub-agents this branch started -->
  <div v-else-if="section === 'running'" class="section-list">
    <p v-if="!running.length" class="note">没有运行中的后台任务或子 Agent。</p>
    <div v-for="item in running" :key="item.key" class="row is-static" :data-resource="item.key">
      <span class="kind-icon" :class="`kind-${item.kind}`"
        ><component :is="kindIcon[item.kind]" :size="14"
      /></span>
      <span class="row-main"
        ><strong>{{ item.title }}</strong
        ><small>{{ item.stopping ? '正在停止…' : item.detail }}</small></span
      >
      <button
        v-if="item.sessionId"
        type="button"
        class="row-action"
        :aria-label="`打开 ${item.title}`"
        @click="emit('open', item)"
      >
        打开
      </button>
      <!-- Nothing to stop it through until its branch is listed or it went to the background. -->
      <button
        v-if="item.taskId || item.sessionId"
        type="button"
        class="row-action is-stop"
        :aria-label="`停止 ${item.title}`"
        :disabled="item.stopping"
        @click="emit('stop', item)"
      >
        <Loader2 v-if="item.stopping" :size="12" class="animate-spin" /><Square v-else :size="12" />
      </button>
    </div>
    <button
      v-if="ended.length"
      type="button"
      class="expander"
      :aria-expanded="showEnded"
      @click="showEnded = !showEnded"
    >
      已结束 {{ ended.length }}
      <ChevronDown :size="12" :class="{ 'rotate-180': showEnded }" />
    </button>
    <Collapse :open="showEnded" lazy>
      <div class="section-list">
        <div
          v-for="item in ended"
          :key="item.key"
          class="row is-static is-ended"
          :data-resource="item.key"
        >
          <span class="kind-icon"><component :is="kindIcon[item.kind]" :size="14" /></span>
          <span class="row-main"
            ><strong>{{ item.title }}</strong
            ><small>{{ item.detail }}</small></span
          >
          <button
            v-if="item.sessionId"
            type="button"
            class="row-action"
            :aria-label="`打开 ${item.title}`"
            @click="emit('open', item)"
          >
            打开
          </button>
        </div>
      </div>
    </Collapse>
  </div>

  <div v-else-if="section === 'usage'" class="usage-box">
    <UsageDetails v-if="usage" :usage="usage" />
    <p v-else class="note">还没有用量数据。</p>
  </div>
</template>

<style scoped src="./sessionPanelRows.css"></style>
