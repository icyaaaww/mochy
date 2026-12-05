<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  Check,
  ChevronDown,
  Code2,
  Eye,
  FileText,
  Globe2,
  Image,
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
import type { MonitorRow } from './sessionMonitors'

export type PanelSection = 'machine' | 'tools' | 'skills' | 'running' | 'monitor' | 'usage'

const props = defineProps<{
  draft: DraftConfig
  section: PanelSection
  conversationId?: string | null
  tools: ToolOption[]
  skills: { name: string; description: string }[]
  imageModels?: { id: string; name: string }[]
  selectedImageModel?: string
  usage?: ConversationUsage
  canCompact?: boolean
  compacting?: boolean
  running: SessionResource[]
  ended: SessionResource[]
  monitors: { active: MonitorRow[]; ended: MonitorRow[] }
}>()
const emit = defineEmits<{
  stop: [item: SessionResource]
  open: [item: SessionResource]
  'cancel-monitor': [row: MonitorRow]
  'update-tools': [tools: string[]]
  'update-skills': [skills: string[]]
  compact: []
  'select-image-model': [modelId: string]
}>()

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
  const nextTools = props.draft.tools.includes(id)
    ? props.draft.tools.filter((t) => t !== id)
    : props.tools.filter((t) => [...props.draft.tools, id].includes(t.id)).map((t) => t.id)
  emit('update-tools', nextTools)
}
function toggleSkill(name: string) {
  const nextSkills = props.draft.skills.includes(name)
    ? props.draft.skills.filter((s) => s !== name)
    : [...props.draft.skills, name]
  emit('update-skills', nextSkills)
}
const kindIcon: Record<SessionResource['kind'], unknown> = {
  task: TerminalSquare,
  agent: AgentSymbol,
}
const showEnded = ref(false)
const imageModelMenuOpen = ref(false)
const activeImageModelId = computed(() => props.selectedImageModel ?? props.draft.imageModel)
const activeImageModelName = computed(() => {
  const id = activeImageModelId.value
  if (!id) return '未选择'
  return props.imageModels?.find((m) => m.id === id)?.name ?? id
})
function chooseImageModel(id: string) {
  imageModelMenuOpen.value = false
  emit('select-image-model', id)
}
const toolIcon = (id: string) =>
  id === 'web' ? Globe2 : id === 's3' ? FileText : id === 'image' ? Image : Code2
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
      <span class="ms-lamp ms-lamp-ok" aria-hidden="true" />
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
      <span class="ms-lamp" :class="m.online ? 'ms-lamp-ok' : 'ms-lamp-off'" aria-hidden="true" />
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
    <template v-for="tool in tools" :key="tool.id">
      <button
        type="button"
        role="switch"
        class="row"
        :data-cap="tool.id"
        :aria-checked="draft.tools.includes(tool.id)"
        @click="toggleTool(tool.id)"
      >
        <component :is="toolIcon(tool.id)" :size="16" class="row-icon" />
        <span class="row-main"
          ><strong>{{ tool.name }}</strong
          ><small>{{ tool.description }}</small></span
        >
        <span class="ui-switch ui-switch--sm" aria-hidden="true" />
      </button>
      <div
        v-if="tool.id === 'image' && draft.tools.includes('image')"
        class="pl-7 pr-1 pb-1"
        data-testid="session-image-model"
      >
        <button
          type="button"
          class="row !min-h-9"
          data-testid="session-image-model-trigger"
          :aria-expanded="imageModelMenuOpen"
          aria-label="选择画图模型"
          @click="imageModelMenuOpen = !imageModelMenuOpen"
        >
          <span class="row-main">
            <strong>画图模型 · {{ activeImageModelName }}</strong>
          </span>
          <ChevronDown
            :size="14"
            class="row-icon transition-transform"
            :class="{ 'rotate-180': imageModelMenuOpen }"
          />
        </button>
        <Collapse :open="imageModelMenuOpen" lazy>
          <div
            v-if="imageModels?.length || activeImageModelId"
            class="section-list pt-0.5"
            role="radiogroup"
            aria-label="可用画图模型"
          >
            <button
              v-for="m in [{ id: '', name: '未选择' }, ...(imageModels ?? [])]"
              :key="m.id"
              type="button"
              role="radio"
              class="row !min-h-9"
              :data-image-model="m.id"
              :aria-checked="activeImageModelId === m.id"
              @click="chooseImageModel(m.id)"
            >
              <span class="row-main"
                ><strong>{{ m.name }}</strong></span
              >
              <Check v-if="activeImageModelId === m.id" :size="14" class="row-check" />
            </button>
          </div>
          <p v-else class="note">还没有可用的画图模型，请先在模型设置中启用。</p>
        </Collapse>
      </div>
    </template>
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
      <span class="ui-switch ui-switch--sm" aria-hidden="true" />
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

  <!-- Monitor: the conversation's timed checks, its sub-agents' included -->
  <div v-else-if="section === 'monitor'" class="section-list">
    <p v-if="!monitors.active.length" class="note">没有运行中的 Monitor。</p>
    <div v-for="row in monitors.active" :key="row.id" class="row is-static" :data-monitor="row.id">
      <span class="kind-icon kind-monitor"><Eye :size="14" /></span>
      <span class="row-main"
        ><strong>{{ row.title }}</strong
        ><small>{{ row.schedule }}</small
        ><small :class="{ 'is-error': row.cancelFailed }">{{ row.detail }}</small
        ><small v-if="row.error" class="is-error" :title="row.error">{{ row.error }}</small></span
      >
      <button
        type="button"
        class="row-action is-stop"
        :aria-label="`取消 ${row.title}`"
        :disabled="row.stopping"
        @click="emit('cancel-monitor', row)"
      >
        <Loader2 v-if="row.stopping" :size="12" class="animate-spin" /><Square v-else :size="12" />
      </button>
    </div>
    <button
      v-if="monitors.ended.length"
      type="button"
      class="expander"
      :aria-expanded="showEnded"
      @click="showEnded = !showEnded"
    >
      已结束 {{ monitors.ended.length }}
      <ChevronDown :size="12" :class="{ 'rotate-180': showEnded }" />
    </button>
    <Collapse :open="showEnded" lazy>
      <div class="section-list">
        <div
          v-for="row in monitors.ended"
          :key="row.id"
          class="row is-static is-ended"
          :data-monitor="row.id"
        >
          <span class="kind-icon"><Eye :size="14" /></span>
          <span class="row-main"
            ><strong>{{ row.title }}</strong
            ><small>{{ row.schedule }}</small
            ><small>{{ row.detail }}</small
            ><small v-if="row.error" class="is-error" :title="row.error">{{
              row.error
            }}</small></span
          >
        </div>
      </div>
    </Collapse>
  </div>

  <div v-else-if="section === 'usage'" class="usage-box">
    <UsageDetails
      v-if="usage"
      :usage="usage"
      :show-compact="!!conversationId"
      :can-compact="canCompact"
      :compacting="compacting"
      @compact="emit('compact')"
    />
    <p v-else class="note">还没有用量数据。</p>
  </div>
</template>

<style scoped src="./sessionPanelRows.css"></style>
