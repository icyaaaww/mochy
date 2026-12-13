<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { storeToRefs } from 'pinia'
import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronRight,
  Code2,
  Eye,
  FileText,
  Globe2,
  Image,
  Info,
  Loader2,
  Square,
  TerminalSquare,
} from '@/shared/icons'
import AgentSymbol from '../AgentSymbol.vue'
import ModelAvatar from '../ModelAvatar.vue'
import UsageDetails from '../UsageDetails.vue'
import Collapse from '@/shared/ui/Collapse.vue'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useModelWorld } from '@/features/settings/models/useModelWorld'
import { sendProblem } from '@/features/settings/models/modelRules'
import { modelNameOf } from '@/features/settings/agents/agentRules'
import { outputsImage } from '@/shared/models/imageCapabilities'
import { useConversationMount } from './conversationMount'
import type { DraftConfig, ToolOption } from '@/features/agent/sessionTypes'
import type { ConversationUsage } from '@/features/chat/usage'
import type { SessionResource } from './sessionResources'
import type { MonitorRow } from './sessionMonitors'

export type PanelSection =
  | 'machine'
  | 'tools'
  | 'imageModel'
  | 'skills'
  | 'running'
  | 'monitor'
  | 'usage'

const props = defineProps<{
  draft: DraftConfig
  section: PanelSection
  conversationId?: string | null
  tools: ToolOption[]
  skills: { name: string; description: string }[]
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
  'open-image-model': []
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
const openInfoId = ref<string | null>(null)
watch(
  () => props.section,
  () => {
    openInfoId.value = null
  }
)
const toggleToolInfo = (id: string) => {
  openInfoId.value = openInfoId.value === id ? null : id
}
const preferenceStore = usePreferenceStore()
const { defaultImageModel } = storeToRefs(preferenceStore)
const world = useModelWorld()
const imageModelOptions = computed(() =>
  world.value.catalog.filter(outputsImage).map((m) => ({
    id: m.id,
    name: m.name,
    problem: sendProblem(world.value, m.id),
  }))
)
const defaultImageModelName = computed(() =>
  defaultImageModel.value ? modelNameOf(world.value, defaultImageModel.value) : '自动'
)
const savingImageModel = ref(false)
const imageModelError = ref('')
async function chooseGlobalImageModel(id: string) {
  if (id === defaultImageModel.value || savingImageModel.value) return
  imageModelError.value = ''
  savingImageModel.value = true
  try {
    await preferenceStore.setDefaultImageModel(id)
  } catch {
    imageModelError.value = '保存默认画图模型失败，请重试'
  } finally {
    savingImageModel.value = false
  }
}
const toolIcon = (id: string) =>
  id === 'agent'
    ? AgentSymbol
    : id === 'web'
      ? Globe2
      : id === 's3'
        ? FileText
        : id === 'image'
          ? Image
          : Code2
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
      <div class="row cap-row" :data-cap="tool.id" @click="toggleTool(tool.id)">
        <component :is="toolIcon(tool.id)" :size="16" class="row-icon" />
        <span class="row-main">
          <span class="cap-title-line">
            <strong>{{ tool.name }}</strong>
            <button
              v-if="tool.description"
              type="button"
              class="cap-info-btn"
              :data-cap-info="tool.id"
              :aria-expanded="openInfoId === tool.id"
              :aria-label="`查看 ${tool.name} 说明`"
              :title="tool.description"
              @click.stop="toggleToolInfo(tool.id)"
            >
              <Info :size="13" aria-hidden="true" />
            </button>
          </span>
          <button
            v-if="tool.id === 'image' && draft.tools.includes('image')"
            type="button"
            class="cap-sub-link"
            data-testid="session-image-model-trigger"
            aria-label="选择默认画图模型"
            @click.stop="emit('open-image-model')"
          >
            <span class="truncate">全局默认 · {{ defaultImageModelName }}</span>
            <ChevronRight :size="12" class="shrink-0" aria-hidden="true" />
          </button>
        </span>
        <button
          type="button"
          role="switch"
          class="ui-switch ui-switch--sm"
          :aria-checked="draft.tools.includes(tool.id)"
          :aria-label="tool.name"
          @click.stop="toggleTool(tool.id)"
        />
      </div>
      <Collapse v-if="tool.description" :open="openInfoId === tool.id" lazy>
        <p class="cap-info-note" :data-cap-desc="tool.id">{{ tool.description }}</p>
      </Collapse>
    </template>
  </div>

  <!-- Global default image model (Level 3) -->
  <div
    v-else-if="section === 'imageModel'"
    class="section-list"
    role="menu"
    aria-label="默认画图模型"
    :aria-busy="savingImageModel || undefined"
  >
    <p class="note">全局默认，所有 Agent 共用；留空则自动选用首个可用模型。</p>
    <p v-if="imageModelError" role="alert" class="note is-error">{{ imageModelError }}</p>
    <button
      type="button"
      role="menuitemradio"
      class="row"
      data-image-model=""
      :aria-checked="!defaultImageModel"
      :disabled="savingImageModel"
      @click="chooseGlobalImageModel('')"
    >
      <span class="image-auto-avatar" aria-hidden="true">
        <Image :size="13" />
      </span>
      <span class="row-main">
        <strong>自动</strong>
        <small>自动选用首个可用的画图模型</small>
      </span>
      <Check v-if="!defaultImageModel" :size="14" class="row-check" />
    </button>
    <button
      v-for="m in imageModelOptions"
      :key="m.id"
      type="button"
      role="menuitemradio"
      class="row"
      :data-image-model="m.id"
      :aria-checked="defaultImageModel === m.id"
      :disabled="savingImageModel"
      @click="chooseGlobalImageModel(m.id)"
    >
      <ModelAvatar :avatars="[{ id: m.id, type: 'model' }]" size="message" class="shrink-0" />
      <span class="row-main">
        <strong>{{ m.name }}</strong>
        <small v-if="m.problem" class="is-warn">
          <AlertCircle :size="11" class="inline-block shrink-0 align-[-1px]" aria-hidden="true" />
          {{ m.problem }}
        </small>
      </span>
      <Check v-if="defaultImageModel === m.id" :size="14" class="row-check" />
    </button>
    <p v-if="!imageModelOptions.length" class="note">
      还没有可用的画图模型，请先在模型设置中启用。
    </p>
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
