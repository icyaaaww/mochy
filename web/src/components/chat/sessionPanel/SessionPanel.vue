<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  Activity,
  ArrowLeft,
  BarChart3,
  Bookmark,
  Eye,
  Folder,
  Laptop,
  Layers,
  Settings,
  Share2,
  SlidersHorizontal,
  X,
} from '@/shared/icons'
import { useEventListener } from '@/shared/composables/useEventListener'
import Collapse from '@/shared/ui/Collapse.vue'
import { useFollowHeight } from '@/shared/ui/useFollowHeight'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { useConversationMount } from './conversationMount'
import type { DraftConfig, ToolOption, WorkMode } from '@/features/agent/sessionTypes'
import { formatPercent, formatTokens, type ConversationUsage } from '@/features/chat/usage'
import type { SessionPanelLayout } from '@/shared/stores/preferenceStore'
import SessionTile from './SessionTile.vue'
import SessionComingSoon from './SessionComingSoon.vue'
import SessionPanelSections, { type PanelSection } from './SessionPanelSections.vue'
import type { SessionResource } from './sessionResources'
import type { MonitorRow } from './sessionMonitors'

// The session's own corner: quick switches, what it holds, what it has used.
// drawer = a side column (a page on phones); tiles = a control-center popover.
const props = defineProps<{
  draft: DraftConfig
  layout: SessionPanelLayout
  open: boolean
  /** Absent until the conversation has a reply that reported usage. */
  usage?: ConversationUsage
  canCompact?: boolean
  compacting?: boolean
  canShare: boolean
  conversationId?: string | null
  mode: WorkMode
  tools: ToolOption[]
  skills: { name: string; description: string }[]
  running: SessionResource[]
  ended: SessionResource[]
  monitors: { active: MonitorRow[]; ended: MonitorRow[] }
  /** The 管理 button's text, naming what it opens: 管理 Agent, 管理模型. */
  manageLabel: string
}>()
const emit = defineEmits<{
  close: []
  share: []
  save: []
  manage: []
  compact: []
  stop: [item: SessionResource]
  open: [item: SessionResource]
  'cancel-monitor': [row: MonitorRow]
  'update-tools': [tools: string[]]
  'update-skills': [skills: string[]]
}>()

const machines = useMachineStore()
const { mounted } = useConversationMount(() => props.conversationId)
// With one place to work or none there is no computer to choose: the tile
// stays where it is, its value veiled under why. Until the devices and the
// sandbox are read it shows as usual.
const machineNote = computed(() => {
  if (!machines.loaded || machines.sandbox === null || machines.choosesMount) return undefined
  if (machines.hostId) return '仅本机'
  return machines.machines.length ? '仅一台设备' : '没有设备'
})

const tiles = computed(() => ({
  machine: {
    icon: Laptop,
    label: '电脑',
    // Without a sandbox no machine is not a choice: the conversation has yet
    // to pick one.
    value: mounted.value ? mounted.value.name : machines.sandbox ? '不使用' : '未选择',
    note: machineNote.value,
    on: !!mounted.value,
    lamp: mounted.value ? (mounted.value.online ? ('ok' as const) : ('off' as const)) : undefined,
  },
  tools: {
    icon: SlidersHorizontal,
    label: '能力',
    value: `${props.draft.tools.length} 项已开`,
    on: props.draft.tools.length > 0,
  },
  skills: {
    icon: Layers,
    label: 'Skills',
    value: props.draft.skills.length ? `${props.draft.skills.length} 个已开` : '未开启',
    on: props.draft.skills.length > 0,
  },
  running: {
    icon: Activity,
    label: '运行中',
    value: props.running.length
      ? `${props.running[0]!.title}${props.running.length > 1 ? ` 等 ${props.running.length} 个` : ''}`
      : '无',
    on: props.running.length > 0,
    lamp: props.running.length ? ('run' as const) : undefined,
  },
  monitor: {
    icon: Eye,
    label: 'Monitor',
    // A half-width tile: a description would crowd out the count.
    value: props.monitors.active.length ? `${props.monitors.active.length} 个运行中` : '无',
    on: props.monitors.active.length > 0,
    lamp: props.monitors.active.length ? ('run' as const) : undefined,
  },
  usage: {
    icon: BarChart3,
    label: '上下文',
    value:
      props.usage?.context === undefined
        ? '—'
        : props.usage.share === undefined
          ? formatTokens(props.usage.context)
          : `${formatTokens(props.usage.context)} · ${formatPercent(props.usage.share)}`,
    on: false,
  },
}))
const sectionProps = computed(() => ({
  draft: props.draft,
  conversationId: props.conversationId,
  tools: props.tools,
  skills: props.skills,
  usage: props.usage,
  canCompact: props.canCompact,
  compacting: props.compacting,
  running: props.running,
  ended: props.ended,
  monitors: props.monitors,
}))
const quickIdleNote = 'Chat 模式只对话，电脑、能力和 Skills 不生效。'
// Areas planned but not built yet: shown as such, so they are not forgotten.
const comingSoon = [
  {
    key: 'files',
    title: '文件',
    icon: Folder,
    preview: '5 个',
    rows: [
      { title: 'timeout-report.md', detail: '生成 · 云空间 · 4.2 KB' },
      { title: 'gateway.yaml', detail: '读取 · MacBook Pro · 1.1 KB' },
    ],
  },
]

const sectionTitle: Record<PanelSection, string> = {
  machine: '电脑',
  tools: '能力',
  imageModel: '默认画图模型',
  skills: 'Skills',
  running: '运行中',
  monitor: 'Monitor',
  usage: '用量',
}

// Drawer: which quick tile is unfolded. Tiles: which page is drilled into.
const expanded = ref<'machine' | 'tools' | 'imageModel' | 'skills' | null>(null)
const page = ref<PanelSection | null>(null)
const pageDepth = (p: PanelSection | null) => (p === 'imageModel' ? 2 : p ? 1 : 0)
const backPage = () => {
  page.value = page.value === 'imageModel' ? 'tools' : null
}
// Drilling in slides the page in from the right; going back, from the left.
const drill = ref<'in' | 'out'>('in')
watch(page, (next, last) => (drill.value = pageDepth(next) >= pageDepth(last) ? 'in' : 'out'))

// A swap of what is shown (a page drilled into, another quick tile unfolded) moves the
// box to its new height on the layout spring; a list growing inside a page does not.
let swapping = false
const markSwap = () => {
  swapping = true
  requestAnimationFrame(() => requestAnimationFrame(() => (swapping = false)))
}
watch([page, expanded], markSwap, { flush: 'sync' })
const tilesBox = ref<HTMLElement>()
const tilesStage = ref<HTMLElement>()
useFollowHeight(
  tilesBox,
  () => tilesStage.value,
  () => swapping
)
const detailBox = ref<HTMLElement>()
const detailStage = ref<HTMLElement>()
useFollowHeight(
  detailBox,
  () => detailStage.value,
  () => swapping
)
// Computer, tools and skills only act in Agent mode: in Chat their tiles rest, as one.
const quickIdle = computed(() => props.mode === 'chat')
watch(quickIdle, (idle) => {
  if (idle) expanded.value = null
})
// The computer section closes when there stops being a choice of where to work.
watch(
  () => machines.choosesMount,
  (chooses) => {
    if (chooses) return
    if (expanded.value === 'machine') expanded.value = null
    if (page.value === 'machine') page.value = null
  }
)
watch(
  () => props.open,
  (open) => {
    if (!open) {
      page.value = null
      if (expanded.value === 'imageModel') expanded.value = 'tools'
    }
    // Online state and default machine can be stale; refresh each time the panel opens.
    else {
      void machines.load()
      void machines.loadDefault()
    }
  }
)
useEventListener(
  () => document,
  'keydown',
  (event: KeyboardEvent) => {
    if (event.key !== 'Escape' || !props.open) return
    // Consumed: closing this is not the first press of the double-Esc stop.
    event.preventDefault()
    if (page.value) backPage()
    else if (expanded.value === 'imageModel') expanded.value = 'tools'
    else emit('close')
  }
)
// The popover closes on a click elsewhere; the capsule toggles it itself. Read from
// the click's path: a tile that drills in is gone from the page by the time it lands.
const inside = (event: Event) =>
  event
    .composedPath()
    .some(
      (node) => node instanceof Element && node.matches('.session-panel, [data-session-capsule]')
    )
useEventListener(
  () => document,
  'click',
  (event: MouseEvent) => {
    if (props.layout === 'tiles' && props.open && !inside(event)) emit('close')
  }
)
</script>

<template>
  <!-- Drawer -->
  <aside
    v-if="layout === 'drawer'"
    class="session-panel session-drawer workspace-popover"
    :class="{ 'is-open': open }"
    :inert="!open"
    :aria-hidden="!open"
    aria-label="会话"
  >
    <div class="drawer-inner">
      <header class="panel-head">
        <h2>会话</h2>
        <button type="button" class="icon-btn" aria-label="关闭" @click="emit('close')">
          <X :size="18" />
        </button>
      </header>
      <div class="panel-body">
        <div class="quick-row">
          <SessionTile
            v-for="key in ['machine', 'tools', 'skills'] as const"
            :key="key"
            v-bind="tiles[key]"
            :disabled="quickIdle"
            :selected="expanded === key || (key === 'tools' && expanded === 'imageModel')"
            @click="
              expanded =
                expanded === key || (key === 'tools' && expanded === 'imageModel') ? null : key
            "
          />
        </div>
        <p v-if="quickIdle" class="quick-note">{{ quickIdleNote }}</p>
        <Collapse :open="!!expanded" :hold="expanded" lazy>
          <template #default="{ held }">
            <!-- The box takes the height; the card's padding is inside it. -->
            <div ref="detailBox" class="quick-detail-box">
              <div ref="detailStage" class="quick-detail">
                <div v-if="held === 'imageModel'" class="sub-head">
                  <button
                    type="button"
                    class="icon-btn !h-7 !w-7"
                    aria-label="返回能力"
                    @click="expanded = 'tools'"
                  >
                    <ArrowLeft :size="14" />
                  </button>
                  <span>{{ sectionTitle.imageModel }}</span>
                </div>
                <Transition name="detail-swap">
                  <SessionPanelSections
                    v-if="held"
                    :key="held"
                    :section="held"
                    v-bind="sectionProps"
                    @update-tools="emit('update-tools', $event)"
                    @update-skills="emit('update-skills', $event)"
                    @open-image-model="expanded = 'imageModel'"
                  />
                </Transition>
              </div>
            </div>
          </template>
        </Collapse>
        <section>
          <h3 class="section-head">
            {{ sectionTitle.running }}
            <span v-if="props.running.length" class="count">{{ props.running.length }}</span>
          </h3>
          <SessionPanelSections
            section="running"
            v-bind="sectionProps"
            @stop="emit('stop', $event)"
            @open="emit('open', $event)"
          />
        </section>
        <section v-for="soon in comingSoon" :key="soon.key" :data-coming-soon="soon.key">
          <h3 class="section-head">{{ soon.title }}</h3>
          <SessionComingSoon :rows="soon.rows" />
        </section>
        <section>
          <h3 class="section-head">
            {{ sectionTitle.monitor }}
            <span v-if="monitors.active.length" class="count">{{ monitors.active.length }}</span>
          </h3>
          <SessionPanelSections
            section="monitor"
            v-bind="sectionProps"
            @cancel-monitor="emit('cancel-monitor', $event)"
          />
        </section>
        <section>
          <h3 class="section-head">{{ sectionTitle.usage }}</h3>
          <SessionPanelSections section="usage" v-bind="sectionProps" @compact="emit('compact')" />
        </section>
      </div>
      <footer class="panel-foot">
        <button type="button" class="foot-btn" :disabled="!canShare" @click="emit('share')">
          <Share2 :size="14" />截图分享
        </button>
        <button v-if="mode === 'agent'" type="button" class="foot-btn" @click="emit('save')">
          <Bookmark :size="14" />存为 Agent
        </button>
        <button type="button" class="foot-btn" @click="emit('manage')">
          <Settings :size="14" />{{ manageLabel }}
        </button>
      </footer>
    </div>
  </aside>

  <!-- Tiles -->
  <Transition v-else name="session-pop">
    <div
      v-if="open"
      class="session-panel session-tiles workspace-popover"
      role="dialog"
      aria-label="会话"
    >
      <div ref="tilesBox" class="tiles-box">
        <div ref="tilesStage" class="tiles-stage">
          <Transition :name="`drill-${drill}`">
            <div v-if="!page" key="grid" class="tiles-view">
              <div class="tile-grid">
                <SessionTile
                  v-for="key in ['machine', 'tools', 'skills'] as const"
                  :key="key"
                  v-bind="tiles[key]"
                  :disabled="quickIdle"
                  @click="page = key"
                />
                <SessionTile
                  :icon="Share2"
                  label="截图"
                  value="分享对话"
                  :disabled="!canShare"
                  @click="emit('share')"
                />
                <SessionTile
                  v-for="key in ['running', 'usage'] as const"
                  :key="key"
                  v-bind="tiles[key]"
                  class="tile-wide"
                  @click="page = key"
                />
                <SessionTile
                  v-for="soon in comingSoon"
                  :key="soon.key"
                  :icon="soon.icon"
                  :label="soon.title"
                  :value="soon.preview"
                  :data-coming-soon="soon.key"
                  note="开发中"
                />
                <SessionTile v-bind="tiles.monitor" @click="page = 'monitor'" />
              </div>
              <p v-if="quickIdle" class="quick-note">{{ quickIdleNote }}</p>
              <div class="tiles-foot">
                <button
                  v-if="mode === 'agent'"
                  type="button"
                  class="link-btn"
                  @click="emit('save')"
                >
                  存为 Agent
                </button>
                <button type="button" class="link-btn" @click="emit('manage')">
                  {{ manageLabel }}
                </button>
              </div>
            </div>
            <div v-else :key="page" class="tiles-view">
              <header class="page-head">
                <button type="button" class="icon-btn" aria-label="返回" @click="backPage">
                  <ArrowLeft :size="16" />
                </button>
                <h2>{{ sectionTitle[page] }}</h2>
              </header>
              <div class="page-body">
                <SessionPanelSections
                  :section="page"
                  v-bind="sectionProps"
                  @stop="emit('stop', $event)"
                  @open="emit('open', $event)"
                  @cancel-monitor="emit('cancel-monitor', $event)"
                  @update-tools="emit('update-tools', $event)"
                  @update-skills="emit('update-skills', $event)"
                  @compact="emit('compact')"
                  @open-image-model="page = 'imageModel'"
                />
              </div>
            </div>
          </Transition>
        </div>
      </div>
    </div>
  </Transition>
</template>

<style scoped src="./sessionPanel.css"></style>
