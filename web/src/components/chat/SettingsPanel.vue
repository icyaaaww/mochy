<template>
  <!-- One settings detail section. On mobile this is a full-page layer slid into
       the content area (standalone: own back button + safe-area inset). On desktop
       it's the right column of the master-detail shell (no back button — the list
       is always visible alongside). -->
  <div
    class="h-full min-h-0 flex flex-col overflow-hidden relative"
    :class="
      standalone
        ? fullBleed
          ? 'workspace-material workspace-material-flat'
          : 'workspace-material rounded-2xl border'
        : ''
    "
  >
    <!-- Header: back (mobile only) + section title. 渠道, 模型 and Agent draw their own
         header (their pages have titles and actions of their own), back button included. -->
    <PageHeader
      v-if="!ownHeader"
      :title="sectionTitle"
      :show-back="standalone"
      :safe-top="standalone && fullBleed"
      @back="emit('back')"
    />

    <!-- Content -->
    <div class="flex-1 min-h-0 flex flex-col relative z-20 overflow-hidden">
      <!-- 渠道, 模型 and Agent: pages of their own, each with its header. -->
      <SettingsPages
        v-if="paged"
        :key="paged"
        :section="paged"
        :sub="sub"
        :mobile="standalone"
        :safe-top="standalone && fullBleed"
        class="flex-1 min-h-0"
        @back="emit('back')"
      />

      <div v-else class="flex-1 overflow-y-auto">
        <div class="mx-auto w-full max-w-2xl px-4 md:px-6">
          <!-- Usage statistics (admin-only) -->
          <UsageStatsView v-if="section === 'usage'" />

          <!-- Paired user machines -->
          <DevicesView v-else-if="section === 'devices'" />

          <!-- How WebSearch searches -->
          <WebSearchSettings v-else-if="section === 'search'" />

          <!-- Features -->
          <div v-else-if="section === 'features'" class="py-5 md:py-6">
            <template v-for="item in featureItems" :key="item.key">
              <div class="features-row">
                <div class="min-w-0">
                  <span class="text-sm" :class="item.veil ? 'text-ink-3' : 'text-ink'">{{
                    item.label
                  }}</span>
                  <p v-if="item.veil" class="text-xs text-ink-3 mt-1 max-w-md">
                    {{ item.veil }}
                  </p>
                  <p v-else-if="item.description" class="text-xs text-ink-2 mt-1 max-w-md">
                    {{ item.description }}
                  </p>
                </div>
                <NotificationSwitch
                  v-if="item.key === 'notifications'"
                  :label="item.label"
                  :checked="item.value.value"
                  :prompt="notificationPrompt"
                  @toggle="item.setter"
                  @dismiss="dismissNotificationPrompt"
                />
                <button
                  v-else-if="!item.options"
                  type="button"
                  role="switch"
                  class="ui-switch"
                  :aria-checked="item.value.value"
                  :aria-label="item.label"
                  @click="item.setter(!item.value.value)"
                />
                <PillToggle
                  v-else
                  :ref="(el) => setPillToggleRef(item.key, el)"
                  class="settings-toggle"
                  :aria-label="item.label"
                  :model-value="item.value.value"
                  :options="item.options"
                  :disabled="!!item.veil"
                  :data-veiled="item.veil ? 'true' : undefined"
                  @update:model-value="item.setter($event as boolean)"
                />
              </div>
              <div v-if="item.key === 'memory'" class="features-row">
                <MemoryModelSetting @save="saveFeature" />
              </div>
              <RoutingPolicySection v-if="item.key === 'channelSwitch'" />
            </template>
            <!-- A row pads only 4px below its content; the notice adds 8px so it reads as a
                 paragraph of its own, not a note on the row above it. -->
            <p v-if="featureError" role="alert" class="mt-2 text-sm text-danger-ink">
              {{ featureError }}
            </p>
            <p v-if="recordingError" role="alert" class="mt-2 text-sm text-danger-ink">
              {{ recordingError }}
            </p>
            <div v-if="isAdmin" class="features-row">
              <span class="min-w-0 text-sm text-ink">Motion Lab 开发分析工具</span>
              <RouterLink
                to="/chat/experience"
                class="inline-flex items-center gap-1 h-6 px-2 shrink-0 rounded-md bg-fill-1 hover:bg-fill-2 text-xs font-medium text-ink transition-colors duration-150"
                >打开<ChevronRight class="w-3.5 h-3.5"
              /></RouterLink>
            </div>
          </div>

          <!-- Display: related preferences share a compact group, not another glass layer. -->
          <div v-else-if="section === 'display'" class="settings-display">
            <section
              v-for="group in displayGroups"
              :key="group.id"
              class="display-group"
              :aria-labelledby="`display-${group.id}`"
            >
              <h3 :id="`display-${group.id}`" class="display-group-title">{{ group.label }}</h3>
              <div v-if="group.id === 'appearance'" class="display-row">
                <span class="text-sm text-ink">主题</span>
                <PillToggle
                  :ref="(el) => setPillToggleRef('theme', el)"
                  class="settings-toggle"
                  aria-label="主题"
                  :model-value="theme"
                  :options="themeOptions"
                  @update:model-value="setTheme($event as ThemeMode)"
                >
                  <template #option="{ option }">
                    <span class="flex items-center gap-1.5">
                      <component :is="(option as ThemeOption).icon" class="w-3.5 h-3.5" />
                      {{ option.label }}
                    </span>
                  </template>
                </PillToggle>
              </div>
              <div v-if="group.id === 'appearance'" class="display-row">
                <span id="accent-preset-label" class="text-sm text-ink">主题色</span>
                <div
                  role="radiogroup"
                  aria-labelledby="accent-preset-label"
                  class="accent-swatches"
                >
                  <label
                    v-for="option in accentOptions"
                    :key="option.id"
                    class="accent-swatch"
                    :title="option.name"
                  >
                    <input
                      type="radio"
                      name="accent-preset"
                      class="sr-only"
                      :value="option.id"
                      :checked="accentPreset === option.id"
                      :aria-label="option.name"
                      @change="preferenceStore.setAccentPreset(option.id)"
                    />
                    <span class="accent-swatch-dot" :style="{ background: option.color }" />
                  </label>
                </div>
              </div>
              <div
                v-for="item in group.items"
                :key="item.key"
                class="display-row"
                :class="{ 'display-row-switch': !item.options }"
              >
                <div class="min-w-0">
                  <span class="text-sm text-ink">{{ item.label }}</span>
                  <p v-if="item.description" class="display-description">{{ item.description }}</p>
                </div>
                <button
                  v-if="!item.options"
                  type="button"
                  role="switch"
                  class="ui-switch"
                  :aria-checked="item.value.value"
                  :aria-label="item.label"
                  @click="item.setter(!item.value.value)"
                />
                <PillToggle
                  v-else
                  :ref="(el) => setPillToggleRef(item.key, el)"
                  class="settings-toggle"
                  :aria-label="item.label"
                  :model-value="item.value.value"
                  :options="item.options"
                  @update:model-value="item.setter($event as boolean)"
                />
              </div>
            </section>
          </div>

          <!-- Account -->
          <div
            v-else-if="section === 'account'"
            class="py-8 md:py-10 flex flex-col items-center gap-3"
          >
            <!-- Auth disabled (single-tenant) -->
            <template v-if="!isAuthEnabled">
              <div
                class="w-16 h-16 rounded-full bg-fill-1 flex items-center justify-center text-ink-3"
              >
                <User :size="28" />
              </div>
              <span class="text-sm font-medium text-ink">本地用户</span>
              <span class="text-xs text-ink-2 -mt-1">多用户认证未启用</span>
            </template>

            <!-- Loading state -->
            <div v-else-if="authLoading" class="py-8 flex justify-center">
              <Loader2 :size="24" class="animate-spin text-ink-3" />
            </div>

            <!-- Not logged in -->
            <template v-else-if="!user">
              <p class="text-sm text-ink-2">未登录</p>
              <button class="ms-btn ms-btn-quiet mt-2" @click="login">登录</button>
            </template>

            <!-- User info -->
            <template v-else>
              <input
                ref="fileInputRef"
                type="file"
                accept="image/png,image/jpeg,image/gif,image/webp"
                class="hidden"
                @change="handleAvatarUpload"
              />
              <button
                class="relative w-16 h-16 rounded-full group cursor-pointer"
                :disabled="uploading"
                @click="fileInputRef?.click()"
              >
                <img
                  v-if="avatarUrl && !avatarFailed"
                  :src="avatarUrl"
                  :alt="userDisplayName"
                  class="w-16 h-16 rounded-full object-cover border border-edge"
                  @error="avatarFailed = true"
                />
                <div
                  v-else
                  class="w-16 h-16 rounded-full bg-accent-fill-1 flex items-center justify-center text-primary text-base font-semibold"
                >
                  {{ userInitials }}
                </div>
                <div
                  class="absolute inset-0 rounded-full bg-black/40 flex items-center justify-center opacity-0 group-hover:opacity-100 transition-opacity duration-150"
                >
                  <Loader2 v-if="uploading" :size="20" class="animate-spin text-white" />
                  <Camera v-else :size="20" class="text-white" />
                </div>
              </button>

              <span v-if="uploadError" class="text-xs text-danger-ink -mt-1">
                {{ uploadError }}
              </span>

              <span class="text-sm font-medium text-ink">{{ userDisplayName }}</span>

              <span v-if="user.email" class="text-xs text-ink-2 -mt-1">
                {{ user.email }}
              </span>

              <button
                class="mt-4 w-full max-w-xs py-2.5 rounded-lg bg-danger-soft text-danger-ink hover:bg-danger/18 transition-colors duration-200 text-sm font-medium flex items-center justify-center gap-2 disabled:opacity-50"
                :disabled="loggingOut"
                @click="handleLogout"
              >
                <Loader2 v-if="loggingOut" :size="14" class="animate-spin" />
                <LogOut v-else :size="14" />
                退出登录
              </button>
            </template>
          </div>
        </div>
      </div>
    </div>
    <StoreSyncOverlay
      :top="standalone && fullBleed ? 'calc(env(safe-area-inset-top) + 52px)' : '52px'"
    />
  </div>
</template>

<script setup lang="ts">
import { recordingError } from '@/shared/experience/recorder'
import {
  ref,
  computed,
  nextTick,
  onMounted,
  onScopeDispose,
  watch,
  type Ref,
  type Component,
} from 'vue'
import { ChevronRight, Sun, Moon, Monitor, Loader2, LogOut, Camera, User } from '@/shared/icons'
import { storeToRefs } from 'pinia'
import { useTheme } from '@/shared/composables/useTheme'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useEventListener } from '@/shared/composables/useEventListener'
import { hostUi, loadHostUi } from '@/shared/services/hostUi'
import NotificationSwitch from '@/components/settings/ui/NotificationSwitch.vue'
import PageHeader from '@/components/settings/ui/PageHeader.vue'
import {
  requestSystemNotificationAccess,
  systemNotificationAccess,
} from '@/shared/services/systemNotification'
import { useAuth } from '@/features/auth/composables/useAuth'
import { useUserProfile } from '@/features/auth/composables/useUserProfile'
import { uploadAvatar } from '@/shared/api/auth'
import type { ThemeMode } from '@/shared/types'
import { ACCENT_PRESETS, derivePalette } from '@/shared/theme/palette'
import type { SettingsSection } from '@/shared/composables/useDestinationNav'
import PillToggle from './PillToggle.vue'
import type { PillOption } from './PillToggle.vue'
import SettingsPages from '@/components/settings/SettingsPages.vue'
import RoutingPolicySection from '@/components/settings/RoutingPolicySection.vue'
import MemoryModelSetting from '@/components/settings/MemoryModelSetting.vue'
import StoreSyncOverlay from './StoreSyncOverlay.vue'
import UsageStatsView from './UsageStatsView.vue'
import DevicesView from '@/features/machines/components/DevicesView.vue'
import WebSearchSettings from '@/components/settings/search/WebSearchSettings.vue'

const props = withDefaults(
  defineProps<{
    section: SettingsSection
    // Mobile full-page layer: render own back button + safe-area inset. Desktop
    // two-column shell leaves this false (the list stays visible alongside).
    standalone?: boolean
    fullBleed?: boolean
    /** The page within the section, for the sections that have pages of their own. */
    sub?: string[]
  }>(),
  { standalone: false, fullBleed: false, sub: () => [] }
)

const emit = defineEmits<{
  (e: 'back'): void
}>()

const SECTION_TITLES: Record<SettingsSection, string> = {
  account: '账户',
  features: '功能',
  display: '显示',
  channels: '渠道',
  models: '模型',
  agents: 'Agent',
  search: '网页搜索',
  devices: '我的设备',
  usage: '用量统计',
}
const sectionTitle = computed(() => SECTION_TITLES[props.section])
// The sections with pages of their own; each draws its own header.
const PAGED = ['channels', 'models', 'agents'] as const
const paged = computed(() =>
  (PAGED as readonly string[]).includes(props.section)
    ? (props.section as (typeof PAGED)[number])
    : null
)
const ownHeader = computed(() => !!paged.value)

const { theme, setTheme } = useTheme()
const preferenceStore = usePreferenceStore()
const {
  secondaryLongContentAutoCollapse,
  reasoningShowHeader,
  hideTimestamp,
  immersiveChat,
  conversationListCompact,
  conversationRunningHalo,
  conversationPeek,
  hideSubagentConversations,
  showShadow,
  toolCallCompact,
  mergeToolCalls,
  headerFade,
  autoExpandStreamingTools,
  sessionPanelLayout,
  systemNotifications,
  openLinksInNewTab,
  memoryEnabled,
  experienceImprovementEnabled,
  manualChannelSwitch,
  accentPreset,
  isDark,
} = storeToRefs(preferenceStore)

// Each swatch shows its accent as it would render in the current scheme.
const accentOptions = computed(() =>
  ACCENT_PRESETS.map((preset) => ({
    id: preset.id,
    name: preset.name,
    color: derivePalette(preset, isDark.value ? 'dark' : 'light')['--accent-color'],
  }))
)

const { isAuthEnabled, isAdmin, logout, login, isLoading: authLoading } = useAuth()
const { user, userDisplayName, userInitials, avatarUrl, bumpAvatarVersion } = useUserProfile()

const loggingOut = ref(false)
const avatarFailed = ref(false)
const uploading = ref(false)
const uploadError = ref('')
const fileInputRef = ref<HTMLInputElement | null>(null)

interface ThemeOption extends PillOption {
  icon: Component
}

const themeOptions: ThemeOption[] = [
  { value: 'light', label: '浅色', icon: Sun },
  { value: 'dark', label: '深色', icon: Moon },
  { value: 'system', label: '跟随系统', icon: Monitor },
]

// Yes/no items render as a switch; options are only for two named modes.
interface ToggleItem {
  description?: string
  // Why the choice does not apply here: the control stays in place, disabled,
  // and this shows instead of the description.
  veil?: string
  key: string
  label: string
  value: Readonly<Ref<boolean>>
  options?: PillOption[]
  setter: (v: boolean) => void
}

const classicLight = computed(() => preferenceStore.lightStyle === 'classic')
const sessionPanelTiles = computed(() => sessionPanelLayout.value === 'tiles')

const featureError = ref('')
// Server-backed switches: the toggle moves once the server confirms; a failure
// leaves it where it was and says so.
const saveFeature = (save: Promise<void>) => {
  featureError.value = ''
  void save.catch(() => {
    featureError.value = '设置保存失败，请重试'
  })
}
const showTimestamp = computed(() => !hideTimestamp.value)

// On only while this browser or host also allows it; the permission can change
// in the browser's or OS's own settings, so it is read again whenever the page
// regains focus.
const notificationFocusTick = ref(0)
const notificationAccess = computed(() => {
  void notificationFocusTick.value
  return systemNotificationAccess()
})
useEventListener(window, 'focus', () => {
  notificationFocusTick.value++
  if (hostUi.available) void loadHostUi()
})
const notificationsOn = computed(
  () => systemNotifications.value && notificationAccess.value === 'granted'
)
// While the system asks the person, the switch says to answer there; once
// allowed it shows so for a moment, then the switch is simply on. Giving up
// the wait leaves it off even if the system is answered later.
const notificationPrompt = ref<'asking' | 'granted' | null>(null)
const GRANTED_SHOWN_MS = 1200
let notificationAsk = 0
let notificationGrantTimer: ReturnType<typeof setTimeout> | undefined
const clearNotificationGrantTimer = () => {
  if (notificationGrantTimer !== undefined) {
    clearTimeout(notificationGrantTimer)
    notificationGrantTimer = undefined
  }
}
const dismissNotificationPrompt = () => {
  notificationAsk++
  clearNotificationGrantTimer()
  notificationPrompt.value = null
}
onScopeDispose(dismissNotificationPrompt)
const setNotifications = async (value: boolean) => {
  featureError.value = ''
  dismissNotificationPrompt()
  // Off until the system says yes, so an earlier choice cannot come back on
  // by itself once access is given after the wait was given up.
  preferenceStore.setSystemNotifications(false)
  if (!value) return
  const ask = notificationAsk
  if (notificationAccess.value === 'default') notificationPrompt.value = 'asking'
  // Asked from inside the click: a browser ignores a request made later. A
  // request that fails answers null.
  const access = await requestSystemNotificationAccess().catch(() => null)
  notificationFocusTick.value++
  if (ask !== notificationAsk) return
  if (access === 'granted') {
    preferenceStore.setSystemNotifications(true)
    if (notificationPrompt.value === 'asking') {
      notificationPrompt.value = 'granted'
      clearNotificationGrantTimer()
      notificationGrantTimer = setTimeout(() => {
        notificationGrantTimer = undefined
        notificationPrompt.value = null
      }, GRANTED_SHOWN_MS)
    }
    return
  }
  // Closing the prompt without choosing ('default') is no refusal: the next
  // press asks again, so there is nothing to explain.
  notificationPrompt.value = null
  if (access === null) featureError.value = '请求通知权限失败，请重试'
  else if (access === 'unsupported')
    featureError.value = hostUi.available
      ? '这台电脑发不了系统通知'
      : '这个浏览器不支持通知；iPhone 上需先添加到主屏幕'
  else if (access === 'denied')
    featureError.value = hostUi.available
      ? '系统未允许通知，请在系统设置的“通知”里允许 Mochy'
      : '浏览器未允许通知，请在浏览器的网站设置里允许'
}

const featureItems = computed<ToggleItem[]>(() => [
  {
    key: 'experience',
    label: '参与体验改进计划',
    description: '开启后，将长期保存会话的模型请求、响应和聊天流原文，用于问题分析与体验改进。',
    value: experienceImprovementEnabled,
    setter: (value: boolean) => saveFeature(preferenceStore.setExperienceImprovementEnabled(value)),
  },
  {
    key: 'memory',
    label: 'Agent 记忆',
    value: memoryEnabled,
    setter: (value: boolean) => saveFeature(preferenceStore.setMemoryEnabled(value)),
  },
  {
    key: 'channelSwitch',
    label: '渠道切换',
    description: '请求失败先在当前渠道重试，重试用完后换下一个渠道。',
    value: manualChannelSwitch,
    options: [
      { value: false, label: '自动' },
      { value: true, label: '手动' },
    ],
    setter: (value: boolean) => saveFeature(preferenceStore.setManualChannelSwitch(value)),
  },
  {
    key: 'notifications',
    label: '系统通知',
    description:
      '任务完成、提问或请求授权时通知你；正在看这个会话时不通知。只对这台设备生效，页面需保持打开。',
    value: notificationsOn,
    setter: (value: boolean) => void setNotifications(value),
  },
  {
    key: 'externalLinks',
    label: '外部链接',
    description: '点开指向其他网站的链接时，在新标签页打开还是替换当前页面。只对这台设备生效。',
    // Where the server's own host has a screen, links open in its browser
    // whatever this says.
    veil: hostUi.available ? '这个窗口里，其他网站的链接都用电脑的默认浏览器打开。' : undefined,
    value: openLinksInNewTab,
    options: [
      { value: true, label: '新标签页' },
      { value: false, label: '当前页' },
    ],
    setter: preferenceStore.setOpenLinksInNewTab,
  },
])

const displayItems = computed<ToggleItem[]>(() => [
  {
    key: 'reasoning',
    label: '次要长内容',
    description: '控制思考过程等辅助内容的展开方式',
    value: secondaryLongContentAutoCollapse,
    options: [
      { value: false, label: '始终展开' },
      { value: true, label: '自动折叠' },
    ],
    setter: preferenceStore.setSecondaryLongContentAutoCollapse,
  },
  {
    key: 'header',
    label: '思考标题',
    value: reasoningShowHeader,
    options: [
      { value: false, label: '简洁' },
      { value: true, label: '带标题' },
    ],
    setter: preferenceStore.setReasoningShowHeader,
  },
  {
    key: 'timestamp',
    label: '消息时间',
    value: showTimestamp,
    setter: (value: boolean) => preferenceStore.setHideTimestamp(!value),
  },
  {
    key: 'lightStyle',
    label: '浅色风格',
    value: classicLight,
    options: [
      { value: false, label: '清透' },
      { value: true, label: '经典' },
    ],
    setter: (classic: boolean) => preferenceStore.setLightStyle(classic ? 'classic' : 'clear'),
  },
  {
    key: 'shadow',
    label: '界面阴影',
    value: showShadow,
    setter: preferenceStore.setShowShadow,
  },
  {
    key: 'immersive',
    label: '移动端样式',
    value: immersiveChat,
    options: [
      { value: true, label: '沉浸' },
      { value: false, label: '卡片' },
    ],
    setter: preferenceStore.setImmersiveChat,
  },
  {
    key: 'headerFade',
    label: '标题栏下的消息',
    description: '滚到标题栏下时淡出，或透过标题栏的毛玻璃继续可见',
    value: headerFade,
    options: [
      { value: true, label: '淡出' },
      { value: false, label: '透过毛玻璃' },
    ],
    setter: preferenceStore.setHeaderFade,
  },
  {
    key: 'conversationListCompact',
    label: '会话列表',
    description: '紧凑模式下，每项仅显示一行',
    value: conversationListCompact,
    options: [
      { value: false, label: '标准' },
      { value: true, label: '紧凑' },
    ],
    setter: preferenceStore.setConversationListCompact,
  },
  {
    key: 'hideSubagentConversations',
    label: '子任务会话',
    description: '由 Agent 启动的会话是否出现在会话列表',
    value: hideSubagentConversations,
    options: [
      { value: false, label: '显示' },
      { value: true, label: '隐藏' },
    ],
    setter: preferenceStore.setHideSubagentConversations,
  },
  {
    key: 'conversationRunningHalo',
    label: '运行状态样式',
    description: '会话运行时使用头像光圈或普通转圈提示',
    value: conversationRunningHalo,
    options: [
      { value: true, label: '光圈' },
      { value: false, label: '普通转圈' },
    ],
    setter: preferenceStore.setConversationRunningHalo,
  },
  {
    key: 'conversationPeek',
    label: '右侧悬停会话',
    description: '手机上回到会话列表时，当前会话停在右侧，点一下回去',
    value: conversationPeek,
    setter: preferenceStore.setConversationPeek,
  },
  {
    key: 'sessionPanelLayout',
    label: '会话面板样式',
    description: '右上角会话面板以侧栏或磁贴浮层打开',
    value: sessionPanelTiles,
    options: [
      { value: false, label: '侧栏' },
      { value: true, label: '磁贴' },
    ],
    setter: (tiles: boolean) => preferenceStore.setSessionPanelLayout(tiles ? 'tiles' : 'drawer'),
  },
  {
    key: 'toolCallCompact',
    label: '工具调用样式',
    value: toolCallCompact,
    options: [
      { value: true, label: '简洁' },
      { value: false, label: '经典' },
    ],
    setter: preferenceStore.setToolCallCompact,
  },
  {
    key: 'mergeToolCalls',
    label: '合并工具调用',
    description: '连续调用以一组摘要展示',
    value: mergeToolCalls,
    setter: preferenceStore.setMergeToolCalls,
  },
  {
    key: 'autoExpandStreamingTools',
    label: '流式工具自动展开',
    description: '展开末尾连续运行中的工具，各自完成或出现其他消息后自动收起',
    value: autoExpandStreamingTools,
    setter: preferenceStore.setAutoExpandStreamingTools,
  },
])

const displayGroups = computed(() =>
  [
    {
      id: 'appearance',
      label: '外观',
      keys: [
        'lightStyle',
        'shadow',
        'immersive',
        'headerFade',
        'conversationListCompact',
        'hideSubagentConversations',
        'conversationRunningHalo',
        'conversationPeek',
        'sessionPanelLayout',
      ],
    },
    {
      id: 'reading',
      label: '消息阅读',
      keys: ['reasoning', 'header', 'timestamp'],
    },
    {
      id: 'tools',
      label: '工具调用',
      keys: ['toolCallCompact', 'mergeToolCalls', 'autoExpandStreamingTools'],
    },
  ].map((group) => ({
    ...group,
    items: displayItems.value.filter((item) => group.keys.includes(item.key)),
  }))
)

// --- PillToggle refs: re-measure their sliding pills once visible. A toggle that
// mounted inside a hidden section measures offsetWidth=0; refreshing on mount /
// section change lets it re-measure against the real box. ---
const pillToggleRefs = ref<Record<string, { refreshRefs: () => void } | null>>({})

const setPillToggleRef = (key: string, el: unknown) => {
  pillToggleRefs.value[key] = el as { refreshRefs: () => void } | null
}

const refreshAllPills = () => {
  for (const instance of Object.values(pillToggleRefs.value)) {
    instance?.refreshRefs()
  }
}

const MAX_AVATAR_SIZE = 5 * 1024 * 1024 // 5 MB
const ALLOWED_TYPES = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp'])

const clearUploadError = () => {
  uploadError.value = ''
}

const handleAvatarUpload = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = '' // reset so same file can be re-selected
  if (!file) return

  if (!ALLOWED_TYPES.has(file.type)) {
    uploadError.value = '仅支持 PNG、JPEG、GIF、WebP 格式'
    setTimeout(clearUploadError, 4000)
    return
  }
  if (file.size > MAX_AVATAR_SIZE) {
    uploadError.value = '文件大小不能超过 5MB'
    setTimeout(clearUploadError, 4000)
    return
  }

  uploading.value = true
  uploadError.value = ''
  try {
    await uploadAvatar(file)
    bumpAvatarVersion()
    avatarFailed.value = false
  } catch {
    uploadError.value = '上传失败，请重试'
    setTimeout(clearUploadError, 4000)
  } finally {
    uploading.value = false
  }
}

const handleLogout = async () => {
  loggingOut.value = true
  try {
    await logout()
  } finally {
    loggingOut.value = false
  }
}

// Re-measure pills when the section becomes the display/features view (the toggles
// only exist then) and on mount.
watch(
  () => props.section,
  () => nextTick(refreshAllPills)
)

onMounted(() => {
  avatarFailed.value = false
  uploadError.value = ''
  uploading.value = false
  nextTick(refreshAllPills)
})
</script>

<style scoped>
.settings-display {
  padding: 12px 0 24px;
  container-type: inline-size;
}
.display-group + .display-group {
  margin-top: 28px;
}
.display-group-title {
  margin: 4px 0;
  color: var(--ink-3);
  font-size: var(--text-xs);
  line-height: var(--text-xs--line-height);
}
/* One setting per row: its label on the left, its control on the right. A row is not a
   control itself, so it has no hover. */
.display-row,
.features-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  min-height: 44px;
  padding: 4px 0;
}
.display-description {
  margin: 2px 0 0;
  font-size: var(--text-xs);
  color: var(--ink-2);
}
:deep(.settings-toggle) {
  flex-shrink: 0;
}
:deep(.settings-toggle > button) {
  min-height: 28px;
  white-space: nowrap;
}
.accent-swatches {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
.accent-swatch {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: 9999px;
  cursor: pointer;
}
.accent-swatch-dot {
  width: 20px;
  height: 20px;
  border-radius: 9999px;
  box-shadow: inset 0 0 0 1px var(--line);
}
.accent-swatch:has(input:checked) {
  box-shadow: inset 0 0 0 2px var(--ink);
}
.accent-swatch:has(input:focus-visible) {
  outline: 2px solid var(--mark);
  outline-offset: 2px;
}
@container (max-width: 420px) {
  .display-row:not(.display-row-switch) {
    align-items: flex-start;
    flex-direction: column;
    gap: 8px;
    padding: 8px 0;
  }
}
@media (pointer: coarse) {
  .display-row,
  .features-row {
    min-height: 48px;
  }
  :deep(.settings-toggle > button) {
    min-height: 44px;
  }
}
</style>
