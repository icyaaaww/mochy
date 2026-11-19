<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onUnmounted, defineAsyncComponent } from 'vue'
import { storeToRefs } from 'pinia'
import { useChatShell, useSidebarResize } from '@/features/chat'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import ChatSidebar from '@/components/chat/ChatSidebar.vue'
import { HIDDEN_SIDEBAR_WIDTH } from '@/shared/theme/shell'
import {
  collapsedConversationSidebarWidth,
  collapsedWorkspaceSidebarWidth,
} from '@/components/chat/conversationListDisplay'
import ActionToast from '@/components/ActionToast.vue'
import SidebarNavBar from '@/components/chat/SidebarNavBar.vue'
import ChatCard from '@/components/chat/AgentChatCard.vue'
import { whenIdle } from '@/shared/lib/mermaidLoader'
import { useMediaQuery } from '@/shared/composables/useMediaQuery'
import { useDestinationNav, type SettingsSection } from '@/shared/composables/useDestinationNav'
import { useConversationRoute } from '@/features/chat/composables/useConversationRoute'
import { useNativeTraversal } from '@/shared/composables/useNativeTraversal'
import { useHistoryLayer } from '@/shared/composables/useHistoryLayer'
import {
  useModelCatalogStore,
  useOfficialChannelStore,
  useProviderStore,
} from '@/features/provider'
import {
  useFilePreviewResize,
  useFilePreviewStore,
  useWorkspaceReveal,
} from '@/features/file-preview'
import { useContainerTerminalStore } from '@/features/container-terminal'
import { springValue } from '@/shared/motion/springValue'
import { MOTION } from '@/shared/motion/tokens'

// Neither the list nor a conversation renders these on its first screen, so they stay
// out of the boot chunk (they are precached all the same, see vite.config.ts). Each
// loads once the first screen has settled: by the time one is shown its module is in
// hand and it renders in the same frame as a static import would.
const lazyPanes = {
  settingsView: () => import('@/components/chat/SettingsView.vue'),
  settingsList: () => import('@/components/chat/SettingsList.vue'),
  cloudSpaceSidebar: () => import('@/components/chat/CloudSpaceSidebar.vue'),
  containerInspectorSidebar: () => import('@/components/chat/ContainerInspectorSidebar.vue'),
  filePreviewPane: () => import('@/components/file-preview/FilePreviewPane.vue'),
  containerTerminalPane: () => import('@/components/container-terminal/ContainerTerminalPane.vue'),
}
const SettingsView = defineAsyncComponent(lazyPanes.settingsView)
const SettingsList = defineAsyncComponent(lazyPanes.settingsList)
const CloudSpaceSidebar = defineAsyncComponent(lazyPanes.cloudSpaceSidebar)
const ContainerInspectorSidebar = defineAsyncComponent(lazyPanes.containerInspectorSidebar)
const FilePreviewPane = defineAsyncComponent(lazyPanes.filePreviewPane)
const ContainerTerminalPane = defineAsyncComponent(lazyPanes.containerTerminalPane)
onMounted(() =>
  whenIdle(() => {
    for (const load of Object.values(lazyPanes)) {
      // A failed load is reported (stale-build recovery) and retried when the pane opens.
      load().catch(() => {})
    }
  })
)

const { immersiveChat, conversationListCompact, conversationPeek } =
  storeToRefs(usePreferenceStore())
const catalogStore = useModelCatalogStore()
const providerStore = useProviderStore()
const officialChannelStore = useOfficialChannelStore()
const storeInitError = ref(false)
const filePreviewStore = useFilePreviewStore()
const { currentFile: previewFile } = storeToRefs(filePreviewStore)
const terminalStore = useContainerTerminalStore()
const { hasTabs: hasTerminalTabs, activationToken: terminalActivationToken } =
  storeToRefs(terminalStore)
const activeWorkspace = ref<'file' | 'terminal' | null>(null)
const workspaceOpen = computed(
  () =>
    (activeWorkspace.value === 'file' && !!previewFile.value) ||
    (activeWorkspace.value === 'terminal' && hasTerminalTabs.value)
)

watch(
  previewFile,
  (file) => {
    if (file) activeWorkspace.value = 'file'
    else if (activeWorkspace.value === 'file') {
      activeWorkspace.value = hasTerminalTabs.value ? 'terminal' : null
    }
  },
  { immediate: true }
)
watch(terminalActivationToken, () => {
  if (hasTerminalTabs.value) activeWorkspace.value = 'terminal'
})
watch(hasTerminalTabs, (hasTabs) => {
  if (!hasTabs && activeWorkspace.value === 'terminal') {
    activeWorkspace.value = previewFile.value ? 'file' : null
  }
})

onMounted(async () => {
  try {
    await Promise.all([
      catalogStore.loadFromApi(),
      providerStore.loadFromApi(),
      officialChannelStore.loadFromApi(),
      providerStore.loadRequestFormats(),
    ])
  } catch {
    storeInitError.value = true
  }
})

const {
  conversations,
  activities,
  displayMessages,
  activeConversationId,
  sendMessage,
  regenerateMessage,
  continueRun,
  editMessage,
  switchMessageBranch,
  selectMapTarget,
  createConversation,
  pinConversation,
  markConversationRead,
  deleteConversation,
  selectConversation,
  isLoadingMessages,
  isConversationStreaming,
  isConversationRunning,
  stopStreaming,
  showChatSidebar,
  sidebarView,
  setSidebarView,
  activityFeed,
} = useChatShell()

const sessionActionPendingId = ref<string | null>(null)
const sessionActionError = ref('')
const runSessionAction = async (id: string, action: () => Promise<void>) => {
  if (sessionActionPendingId.value) return
  sessionActionPendingId.value = id
  sessionActionError.value = ''
  try {
    await action()
  } catch {
    sessionActionError.value = '操作失败，请重试'
  } finally {
    sessionActionPendingId.value = null
  }
}

// Conversation identity lives in the URL (/chat/c/:id) so the history stack
// carries a conversation layer for PWA back-gesture support. openConversation /
// goBack replace the old direct activeConversationId mutations.
const { openConversation, goBack: navigateBack } = useConversationRoute(
  activeConversationId,
  selectConversation
)

// Our list button starts its slide in this interaction, before history.back resolves.
const programmaticBack = ref(false)
const goBack = () => {
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
  setSidebarView('conversations')
  programmaticBack.value = true
  navigateBack()
}

const {
  isSettings,
  isDestination,
  settingsSection,
  settingsSub,
  leaveDestination,
  toggleSettings,
  goToSettings,
  leaveSettingsSection,
} = useDestinationNav(activeConversationId)

// An OS back/forward (edge swipe) already animated a page snapshot. For that
// navigation the mobile track, sheet, list stagger and bottom nav land on their end
// state, so none of them replays under the snapshot.
const nativeTraversal = useNativeTraversal()

// A sidebar nav click is the natural way to leave any destination:
// switch the view AND route back to chat so the content area is no longer stuck.
const handleNavigate = async (view: 'conversations' | 'cloud-space' | 'containers') => {
  sidebarHidden.value = false
  const before = sidebarView.value
  setSidebarView(view)
  // A settings page with unsaved edits may keep the user there: the tab stays as it was.
  if (isDestination.value && (await leaveDestination())) setSidebarView(before)
}

// Creating a chat is a user navigation action, unlike cold-start restore. Route
// explicitly so settings pages are left behind even though store→route sync stays
// silent on destination routes.
const handleCreateConversation = () => {
  createConversation()
  if (activeConversationId.value) openConversation(activeConversationId.value)
}

const isMobile = useMediaQuery('(max-width: 767.98px)')
// Desktop has no slide to skip.
const instantBack = computed(() => isMobile.value && nativeTraversal.value)
// File preview follows the shell's one layout boundary: once the sidebar and chat
// are side by side, preview is the third column. Only the real mobile layout overlays.
const isPreviewDesktop = computed(() => !isMobile.value)
// Farewell animation flag (desktop→mobile): see the breakpoint watcher below. Declared
// here so fullBleed can stay false during the farewell (keep desktop chat padding so
// it doesn't jump while the sidebar slides out).
const slideOut = ref(false)
// `fullBleed` gates internal mobile layout (safe-area insets, scroll padding). It stays
// guarded by `!slideOut` so those don't jump mid-animation.
const fullBleed = computed(() => isMobile.value && immersiveChat.value && !slideOut.value)
// `chatImmersive` is the TARGET immersive state, NOT guarded by slideOut — so it flips
// exactly at the crossing (= the slide start). It drives the chat frame morph (border /
// radius / shadow / outer padding), which then transitions over the same 300ms as the
// sidebar slide, instead of snapping after it.
const chatImmersive = computed(() => isMobile.value && immersiveChat.value)

// On mobile the settings LIST lives inside the sidebar panel like the other tabs
// (bottom nav stays visible, switch away instead of a back button). It stays
// mounted in the sidebar for the WHOLE settings flow — including while a detail
// section is open — so that drilling in/out slides the sidebar out/in showing the
// settings list underneath, never flashing the chat list. On desktop the whole
// master-detail shell is a content-area page.
const mobileSettings = computed(() => isSettings.value && isMobile.value)
// Mobile settings ROOT: the list with no section open — renders in-place without
// sliding the track. Drilling into a section (settingsSection set) does slide.
const mobileSettingsRoot = computed(() => mobileSettings.value && !settingsSection.value)
// Mobile detail layer: a settings section open below the mobile breakpoint.
const settingsSectionMobile = computed(() => mobileSettings.value && !!settingsSection.value)

// Keep the outgoing detail and its route data until the track has left the screen.
// Switching to the parked conversation layout mid-slide otherwise sends ChatCard
// across the viewport in place of the settings page.
const exitingSettings = ref<{ section: SettingsSection; sub: string[] } | null>(null)
const settlingSettingsExit = ref(false)
let settingsExitTimer: ReturnType<typeof setTimeout> | undefined
const clearSettingsExit = () => {
  if (settingsExitTimer !== undefined) clearTimeout(settingsExitTimer)
  settingsExitTimer = undefined
  exitingSettings.value = null
}
const finishSettingsExit = () => {
  if (!exitingSettings.value) return
  // Both layouts are now offscreen. Suppress the sheet transition during this swap.
  settlingSettingsExit.value = true
  clearSettingsExit()
  afterPaint(() => {
    settlingSettingsExit.value = false
  })
}
watch(
  [isMobile, isSettings, settingsSection, settingsSub],
  ([mobile, settings, section], [wasMobile, wasSettings, previousSection, previousSub]) => {
    clearSettingsExit()
    if (
      mobile &&
      wasMobile &&
      settings &&
      wasSettings &&
      !section &&
      previousSection &&
      !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      exitingSettings.value = { section: previousSection, sub: previousSub }
      // The track's transitionend is authoritative; this covers an interrupted slide.
      // MOTION.layout.duration is the spring's settle time; +50ms margin covers a missed frame.
      settingsExitTimer = setTimeout(finishSettingsExit, MOTION.layout.duration + 50)
    }
  }
)

// Content area is "active" (narrow sidebar on desktop, slid-in page on mobile)
// for an open conversation or for a content destination — but NOT for the mobile
// settings ROOT, which renders in-place in the sidebar without sliding the track.
// A mobile settings detail section DOES slide in (it's not the root).
const contentActive = computed(
  () =>
    // Start the button-back slide in this interaction, before the asynchronous
    // history.back/popstate round trip updates the route-owned conversation id.
    (activeConversationId.value !== null && !(isMobile.value && programmaticBack.value)) ||
    workspaceOpen.value ||
    (isDestination.value && !mobileSettingsRoot.value)
)

// Delayed collapsed state: on mobile back-navigation the slide panel needs time to
// move into view before the sidebar content enter-animations fire. Without the delay
// the animations complete while the panel is still off-screen and appear invisible.
const sidebarCollapsed = ref(false)

watch(
  () =>
    activeConversationId.value !== null &&
    // During the farewell the sidebar keeps its full desktop form (titles, not icon-
    // only) as it slides out — so don't let `isMobile` collapse it mid-animation.
    ((isMobile.value && !slideOut.value) || !showChatSidebar.value),
  (shouldCollapse) => {
    if (shouldCollapse) {
      sidebarCollapsed.value = true
    } else {
      // Leaving a conversation (back to list). Expand immediately — do NOT linger on
      // the collapsed icon-only state. The panel shows the expanded-but-empty
      // skeleton (title + search) right away; the list items animate in via their
      // own stagger, whose base delay (listEnterDelayBase below) covers the slide so
      // they begin filling only once the panel has arrived. A gesture back instead
      // snaps everything (instantBack) since iOS already animated the swipe.
      sidebarCollapsed.value = false
    }
    programmaticBack.value = false
  },
  { immediate: true }
)

// List-item stagger base delay. On mobile the panel slides in over 300ms; hold the
// items until it arrives so they fill the expanded-but-empty skeleton in view rather
// than off-screen. Desktop has no slide, so the items reveal promptly (80ms).
// A gesture back skips the stagger entirely (instantBack), so the value is moot there.
const LIST_SLIDE_MS = 300
const listEnterDelayBase = computed(() => (isMobile.value ? LIST_SLIDE_MS : 80))

// Mobile keeps the last conversation mounted as the sheet beside the list.
// Desktop only retains it for the outgoing transition.
const displayedConversationId = ref<string | null>(null)
// Keep expensive first-message/configuration rendering out of the entry slide.
// Mounting an empty card alone does not warm Markdown/tool views for that chat.
const initialContentPending = ref(false)
const listInsetReady = ref(false)
let initialContentTimer: ReturnType<typeof setTimeout> | undefined
const finishInitialEntry = () => {
  clearTimeout(initialContentTimer)
  initialContentPending.value = false
  if (isMobile.value && displayedConversationId.value) listInsetReady.value = true
}
const onSheetTransitionEnd = (event: TransitionEvent) => {
  if (event.target !== event.currentTarget || event.propertyName !== 'transform') return
  finishInitialEntry()
  hideParkedContent()
}
onUnmounted(() => clearTimeout(initialContentTimer))

watch(
  activeConversationId,
  (newId, previousId) => {
    if (
      newId &&
      previousId === null &&
      displayedConversationId.value === null &&
      isMobile.value &&
      !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    )
      initialContentPending.value = true
    if (initialContentPending.value) {
      clearTimeout(initialContentTimer)
      // transitionend is authoritative; the timer handles interrupted/no-paint transitions.
      initialContentTimer = setTimeout(finishInitialEntry, MOTION.layout.duration + 50)
    }
    if (newId !== null) {
      displayedConversationId.value = newId
      if (!initialContentPending.value) listInsetReady.value = true
    } else {
      // An immediate back can interrupt the very first entry before transitionend.
      if (previousId && isMobile.value) finishInitialEntry()
      // Desktop keeps it while the list widens over it (settleListWidth).
    }
  },
  { immediate: true }
)

const displayedConversation = computed(() =>
  conversations.value.find((c) => c.id === displayedConversationId.value)
)

// Prepare the same offscreen sheet on the initial list too. Switching from the
// two-panel layout to an overlay during the first click has no transition origin.
const mobileConversationStack = computed(
  () =>
    isMobile.value &&
    !slideOut.value &&
    !exitingSettings.value &&
    (!isDestination.value || mobileSettingsRoot.value) &&
    !workspaceOpen.value
)
const mobileListRevealed = computed(
  () =>
    mobileConversationStack.value &&
    conversationPeek.value &&
    !!displayedConversationId.value &&
    !contentActive.value &&
    sidebarView.value === 'conversations' &&
    !isDestination.value
)
const mobileSheetParked = computed(
  () => mobileConversationStack.value && !contentActive.value && !mobileListRevealed.value
)
// Native back already animates a page snapshot; the sheet lands without replaying it.
const sheetSnaps = computed(
  () => mobileConversationStack.value && (instantBack.value || settlingSettingsExit.value)
)
const resumeConversation = () => {
  if (displayedConversationId.value) openConversation(displayedConversationId.value)
}

// An offscreen card keeps its whole conversation in the render tree. WebKit removes
// an edge-swipe snapshot only once the live tree reaches half the size it recorded
// on leaving, so a long parked conversation left for a short one held a stale
// snapshot over a live page for its 3s watchdog. Drop the parked content's
// renderers (the component stays mounted) once the card is offscreen and painted.
const parkedContentHidden = ref(mobileSheetParked.value)
let parkedHideTimer: ReturnType<typeof setTimeout> | undefined
const hideParkedContent = () => {
  clearTimeout(parkedHideTimer)
  if (mobileSheetParked.value) parkedContentHidden.value = true
}
watch(mobileSheetParked, (parked) => {
  clearTimeout(parkedHideTimer)
  if (!parked) {
    parkedContentHidden.value = false
    return
  }
  // After a native back, the first live frame keeps the conversation just left:
  // it is what that frame is measured against before the snapshot is removed.
  if (sheetSnaps.value || window.matchMedia('(prefers-reduced-motion: reduce)').matches)
    afterPaint(hideParkedContent)
  // transitionend is authoritative; the timer covers an interrupted slide.
  else parkedHideTimer = setTimeout(hideParkedContent, 1000)
})
onUnmounted(() => clearTimeout(parkedHideTimer))
const conversationSheet = ref<HTMLElement | null>(null)
watch(mobileListRevealed, async (revealed, wasRevealed) => {
  await nextTick()
  if (revealed) sidebarEl.value?.focus({ preventScroll: true })
  else if (wasRevealed && activeConversationId.value) {
    conversationSheet.value
      ?.querySelector<HTMLButtonElement>('[aria-label="打开对话列表"]')
      ?.focus({ preventScroll: true })
  }
})

const displayedMessages = computed(() => {
  if (initialContentPending.value || !displayedConversationId.value) return []
  return displayMessages(displayedConversationId.value) ?? []
})

// Stop button is scoped to the conversation on screen: it shows only when THAT
// conversation owns the active stream, so switching sessions reflects each one's
// real state instead of pinning to whichever conversation first triggered a stream.
const displayedIsRunning = computed(() => isConversationRunning(displayedConversationId.value))
const displayedIsStreaming = computed(() => isConversationStreaming(displayedConversationId.value))

// Continuous sidebar resizing (desktop only). The seam grip drives the width state
// machine; dragging below the legible minimum flips showChatSidebar to icon-only.
const {
  sidebarWidth,
  isDragging: isDraggingHandle,
  setContainer,
  onPointerDown: onHandlePointerDown,
  nudgeWidth,
  toggleCollapse,
  hidden: sidebarHidden,
} = useSidebarResize(showChatSidebar, () => collapsedSidebarWidth.value)

// Keyboard step for arrow-key resizing of the focused seam handle (one nudge = 16px,
// matching the 4px spacing scale × 4 for a perceptible but fine-grained step).
const RESIZE_STEP = 16

const collapsedSidebarWidth = computed(() =>
  sidebarView.value === 'conversations'
    ? collapsedConversationSidebarWidth(conversationListCompact.value)
    : collapsedWorkspaceSidebarWidth
)
// The header button hides the conversation list beside an open conversation; the nav
// rail stays, and the seam grip or a rail item brings the list back.
const listHidden = computed(() => sidebarHidden.value && contentActive.value && desktopChrome.value)
const listExpanded = computed(() => showChatSidebar.value && !listHidden.value)
const sidebarFootprint = computed(() => {
  if (listHidden.value) return HIDDEN_SIDEBAR_WIDTH
  return showChatSidebar.value ? sidebarWidth.value : collapsedSidebarWidth.value
})
const {
  previewWidth,
  isDragging: isDraggingPreview,
  setRoot: setPreviewRoot,
  setSidebar: setPreviewSidebar,
  onPointerDown: onPreviewPointerDown,
  grow: growPreview,
  shrink: shrinkPreview,
} = useFilePreviewResize()

// Closing the desktop workspace keeps its pane (and what it shows) until the pane has
// slid out; `finishPreviewClose` then lets it go. Preview and terminal share it.
const previewClosing = ref(false)
// What the closing pane shows: the file, or the terminal tab being closed.
let closing: { close: () => void; terminal?: string } | null = null
const cancelPreviewClose = () => {
  previewClosing.value = false
  closing = null
}
// Let go of the content first: with it gone the workspace stays shut when the flag drops.
const finishPreviewClose = () => {
  if (!previewClosing.value) return
  closing?.close()
  cancelPreviewClose()
}
const holdWorkspaceUntilHidden = (next: NonNullable<typeof closing>) => {
  if (!isPreviewDesktop.value) {
    next.close()
    return
  }
  closing = next
  previewClosing.value = true
}
const workspaceReveal = useWorkspaceReveal(finishPreviewClose)
watch(
  () => workspaceOpen.value && isPreviewDesktop.value && !previewClosing.value,
  (shown) =>
    workspaceReveal.reveal(
      shown,
      !isPreviewDesktop.value || window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ),
  { flush: 'sync', immediate: true }
)

const handleClosePreview = () => {
  if (!previewFile.value || previewClosing.value) return
  if (hasTerminalTabs.value) {
    filePreviewStore.close()
    activeWorkspace.value = 'terminal'
    return
  }
  holdWorkspaceUntilHidden({ close: () => filePreviewStore.close() })
}

// The terminal pane asks to close with its last tab still open, so the shell shows
// while it slides out.
const handleCloseTerminalPane = () => {
  const terminal = terminalStore.activeContainerId
  if (previewClosing.value || !terminal) return
  const close = () => terminalStore.close(terminal)
  if (previewFile.value) close()
  else holdWorkspaceUntilHidden({ close, terminal })
}

// On mobile the workspace covers the whole screen, so back does what its close
// button does: the preview closes, the terminal closes its shown tab.
useHistoryLayer(
  'workspace',
  computed(() => isMobile.value && workspaceOpen.value),
  () => (activeWorkspace.value === 'file' ? handleClosePreview() : handleCloseTerminalPane())
)

// Opening something while the pane slides out turns it back in, showing the new
// content: what was closing goes now, unless it is what was opened again.
watch(previewFile, (file, previous) => {
  if (!previewClosing.value || !file || file === previous) return
  if (closing?.terminal) finishPreviewClose()
  else cancelPreviewClose()
})
watch(terminalActivationToken, () => {
  if (!previewClosing.value) return
  if (closing?.terminal === terminalStore.activeContainerId) cancelPreviewClose()
  else finishPreviewClose()
})

// The chat yields to the pane by its width and the seam, as far as the pane is in.
const previewTrackStyle = computed(() => {
  if (!workspaceOpen.value || !isPreviewDesktop.value) return undefined
  return {
    paddingRight:
      'calc((var(--file-preview-width) + var(--shell-seam)) * var(--workspace-reveal, 1))',
  }
})
const onTrackTransitionEnd = (e: TransitionEvent) => {
  if (e.propertyName === 'translate' || e.propertyName === 'transform') finishSettingsExit()
}

// Stable :ref callback for the layout root, so the ResizeObserver attaches once.
const bindRoot = (el: unknown) => {
  const element = (el as HTMLElement) ?? null
  setContainer(element)
  setPreviewRoot(element)
  workspaceReveal.setRoot(element)
}

// Crossing the mobile/desktop breakpoint is a layout-mode switch. Two properties
// would otherwise animate badly: the sidebar WIDTH (100vw ⇄ fixed px — a "balloon"
// shrink) and the slide-track TRANSFORM (the -100% means different things in each
// layout). We always suppress those. The desired effect — sidebar sliding in from
// the left while the chat contracts — is driven instead by animating the sidebar's
// margin-left: at -344px the sidebar sits fully off-screen left AND occupies no flex
// space (so the chat fills the width); animating it to 0 slides the sidebar in and
// contracts the chat in one motion. margin reflow is ~0.1ms and only runs for the
// ~300ms crossing window, so it is cheap.
const suppressBreakpointTransition = ref(false)
// `parkedOffscreen` drives the sidebar's margin (see sidebarStyle). It is toggled
// across two frames to play either crossing animation:
//   slide-IN : true on frame 1 (off-screen), false next frame → slides into view.
//   slide-OUT: false on frame 1 (in place),   true  next frame → slides off-screen.
const parkedOffscreen = ref(false)
// `slideOut` (declared above) marks the farewell (desktop→mobile): we hold the desktop-
// style layout — fixed-width sidebar + flex chat — and animate the sidebar off the left
// while the chat expands. Since md: classes are viewport-driven and already gone below
// 768px, that held layout is reproduced with explicit (non-md) classes gated on it.
//
// Completion is driven off the real `margin-left` transitionend (see finishFarewell);
// SLIDE_MS is only a safety-net fallback duration in case transitionend never fires
// (e.g. prefers-reduced-motion collapses the transition to 0ms). It must be ≥ the CSS
// duration, but a desync no longer snaps the layout early — the event wins.
const SLIDE_MS = 350
// Bound to the sidebar container so we can wait for its margin transition to end.
const sidebarEl = ref<HTMLElement | null>(null)
watch(sidebarEl, setPreviewSidebar)

// During the farewell we keep the desktop "chrome" (vertical nav rail, no page-slide
// track transform) even though the viewport is already < 768px.
const desktopChrome = computed(() => !isMobile.value || slideOut.value)
const mobileNavVisible = computed(
  () =>
    !desktopChrome.value &&
    !workspaceOpen.value &&
    (mobileSettingsRoot.value || !contentActive.value)
)

// Let the list's return layout paint before starting the nav's short enter
// transition. Otherwise WebKit can spend most of its duration restoring the
// list/glass layers and present the nav only near its destination.
const mobileNavRevealed = ref(mobileNavVisible.value)
watch(
  [mobileNavVisible, instantBack, suppressBreakpointTransition],
  ([visible, instant, breakpoint], _previous, onCleanup) => {
    if (
      !visible ||
      instant ||
      breakpoint ||
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      mobileNavRevealed.value = visible
      return
    }
    if (mobileNavRevealed.value) return
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => {
        mobileNavRevealed.value = true
      })
    })
    onCleanup(() => cancelAnimationFrame(frame))
  },
  { flush: 'post' }
)

// Run after the browser has painted the current frame (two rAFs): the first lands
// before paint, the second after — used so a freshly-applied off-screen/in-place start
// state is committed before we flip the flag that triggers the margin transition.
const afterPaint = (fn: () => void) => requestAnimationFrame(() => requestAnimationFrame(fn))

// The desktop list changes mode (opening or leaving a conversation, collapsing to the
// rail, hiding) on the layout spring. The spring moves an offset from where the list
// was on screen to its new width, added to that width: a drag across the collapse
// threshold or a window resize still moves the list 1:1 while the step settles, and a
// mode change mid-step bends it, keeping its speed.
const listOffset = ref<number | null>(null)
// The width the list takes while leaving a conversation: the whole row.
let listFullWidth = 0
// The width the running offset is from (the mode it is heading to).
let listBase = 0
const settleListWidth = () => {
  listOffset.value = null
  // Kept on screen while the list widened over it.
  if (activeConversationId.value === null && !isMobile.value) displayedConversationId.value = null
}
const listSpring = springValue((offset) => (listOffset.value = offset), {
  motion: 'layout',
  onRest: settleListWidth,
})
watch([contentActive, showChatSidebar, listHidden], ([active]) => {
  const sidebar = sidebarEl.value
  if (
    !sidebar ||
    isMobile.value ||
    slideOut.value ||
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  ) {
    listSpring.stop()
    settleListWidth()
    return
  }
  listFullWidth = sidebar.parentElement?.clientWidth ?? 0
  const width = active ? sidebarFootprint.value : listFullWidth
  // Where the list is on screen: mid-step its offset is from the previous mode's width.
  const shown = listSpring.running ? listBase + listSpring.state().at : sidebar.offsetWidth
  const from = shown - width
  listBase = width
  // This frame already lays out the new mode: it must show where the list was.
  listOffset.value = from
  listSpring.to(0, { from })
})
onUnmounted(() => listSpring.stop())

// Expanded sidebar follows the dragged width; collapsed shows the icon-only rail; hidden
// keeps only the nav rail.
const sidebarStyle = computed(() => {
  if (!contentActive.value && listOffset.value === null) return undefined
  const width = `${(contentActive.value ? sidebarFootprint.value : listFullWidth) + (listOffset.value ?? 0)}px`

  // Real mobile, no crossing animation in flight: full-width page, no inline width.
  if (isMobile.value && !slideOut.value) return undefined

  // Both crossings stay IN the flex row and animate margin-left, so the chat (the
  // flex-1 sibling) follows automatically — symmetric with each other:
  //   slide-IN  (→desktop): margin -width→0, chat contracts as the sidebar slides in.
  //   slide-OUT (→mobile) : margin 0→-width, chat expands as the sidebar slides out.
  // Width is ALWAYS an explicit inline value, so the sidebar can never fall back to the
  // `w-full` class and balloon to 100vw, even on the frame the `md:` classes drop.
  return { width, marginLeft: parkedOffscreen.value ? `-${width}` : '0px' }
})

// Snap to the real mobile layout once the farewell slide is done. Driven by the
// sidebar's `margin-left` transitionend (authoritative), with a SLIDE_MS timer as a
// fallback for when the transition is suppressed/instant and no event arrives. The
// guard makes both paths idempotent so whichever fires first wins and the other is a
// no-op.
let farewellFallback: ReturnType<typeof setTimeout> | undefined
const finishFarewell = () => {
  if (!slideOut.value) return
  if (farewellFallback !== undefined) {
    clearTimeout(farewellFallback)
    farewellFallback = undefined
  }
  sidebarEl.value?.removeEventListener('transitionend', onFarewellTransitionEnd)
  suppressBreakpointTransition.value = true
  slideOut.value = false
  parkedOffscreen.value = false
  afterPaint(() => {
    suppressBreakpointTransition.value = false
  })
}
const onFarewellTransitionEnd = (e: TransitionEvent) => {
  if (e.target !== sidebarEl.value || e.propertyName !== 'margin-left') return
  finishFarewell()
}
const armFarewellFinish = () => {
  sidebarEl.value?.addEventListener('transitionend', onFarewellTransitionEnd)
  farewellFallback = setTimeout(finishFarewell, SLIDE_MS)
}

onUnmounted(() => {
  clearSettingsExit()
  if (farewellFallback !== undefined) clearTimeout(farewellFallback)
  sidebarEl.value?.removeEventListener('transitionend', onFarewellTransitionEnd)
  filePreviewStore.close()
  terminalStore.closeAll()
})

watch(
  isMobile,
  (mobile) => {
    if (previewClosing.value) finishPreviewClose()
    if (!mobile) {
      // → desktop: slide IN. Frame 1 parked off-screen (transition suppressed so the
      // jump to -width doesn't animate), then release → margin transitions to 0.
      suppressBreakpointTransition.value = true
      parkedOffscreen.value = true
      afterPaint(() => {
        suppressBreakpointTransition.value = false
        parkedOffscreen.value = false
      })
      return
    }
    // → mobile. With an open chat, play the farewell: hold the desktop layout and slide
    // the sidebar OUT left. Frame 1: in place (margin 0) with transition enabled; next
    // frame flip parked=true so the margin animates 0→-width (a real start frame, so no
    // full-width flash). After the slide, snap to the real mobile layout un-animated.
    if (contentActive.value) {
      slideOut.value = true
      parkedOffscreen.value = false
      afterPaint(() => {
        parkedOffscreen.value = true
      })
      // Settle once the sidebar's margin transition actually ends (self-correcting if
      // the CSS duration changes); the timer is only a fallback when no event fires.
      armFarewellFinish()
      return
    }
    // No open chat: the sidebar IS the visible page, nothing to slide out — snap.
    suppressBreakpointTransition.value = true
    afterPaint(() => {
      suppressBreakpointTransition.value = false
    })
  },
  { flush: 'sync' }
)
</script>

<template>
  <ActionToast v-model:message="sessionActionError" />
  <div
    :ref="bindRoot"
    class="h-app w-full overflow-hidden text-ink relative z-[1] bg-muted/20 md:bg-transparent"
    :class="{ 'is-resizing': isDraggingHandle || isDraggingPreview }"
  >
    <!-- Settings/workspaces slide between full-width mobile panels. Conversations
         use a stationary list underneath the independently sliding sheet.
         Desktop uses no transform: even translate: 0 makes fixed material backgrounds
         restart inside each panel instead of sampling the shared window lighting. -->
    <div
      class="file-preview-track flex h-full md:!translate-none"
      :class="[
        {
          'mobile-conversation-stack': mobileConversationStack,
          'mobile-list-revealed': mobileListRevealed,
          'mobile-sheet-parked': mobileSheetParked,
          'mobile-native-back': sheetSnaps,
        },
        isMobile && !suppressBreakpointTransition && !instantBack
          ? 'transition-transform ease-layout duration-(--motion-layout-duration)'
          : 'transition-none',
        isMobile && contentActive && !slideOut ? '-translate-x-full' : '',
        slideOut ? '!translate-x-0' : '',
      ]"
      :style="previewTrackStyle"
      @transitionend.self="onTrackTransitionEnd"
    >
      <!-- Sidebar -->
      <div
        ref="sidebarEl"
        tabindex="-1"
        :inert="(mobileConversationStack && contentActive) || undefined"
        class="w-full shrink-0 h-full relative sidebar-container z-30 flex md:flex-row md:gap-[var(--shell-seam)] md:py-[var(--shell-edge)] md:pl-[var(--shell-edge)]"
        :class="[
          contentActive ? 'md:pr-0' : 'md:pr-[var(--shell-edge)]',
          // Farewell: the sidebar stays IN the flex row and slides out via margin (see
          // sidebarStyle), so reproduce the desktop row layout explicitly here since the
          // md: classes are gone < 768px.
          slideOut
            ? '!flex-row gap-[var(--shell-seam)] py-[var(--shell-edge)] pl-[var(--shell-edge)] pr-0 transition-[width,margin] duration-300 ease-in-out'
            : suppressBreakpointTransition
              ? 'transition-none'
              : // margin animates the breakpoint slide-in; width moves on listSpring.
                'transition-[margin] duration-300 ease-in-out',
        ]"
        :style="sidebarStyle"
      >
        <SidebarNavBar
          v-if="desktopChrome"
          aria-label="主导航"
          class="w-10 shrink-0"
          orientation="vertical"
          :active-view="sidebarView"
          :settings-active="isSettings"
          @navigate="handleNavigate"
          @settings="toggleSettings"
        />
        <!-- Mobile: the settings LIST renders in-place like a 4th tab (bottom nav
             stays visible); tapping a row drills into a detail layer (below). It
             stays mounted for the whole settings flow — including while a section
             is open and sliding in/out — so the slide reveals the settings list
             underneath rather than flashing the chat list. -->
        <SettingsList
          v-if="mobileSettings"
          embedded
          :full-bleed="fullBleed"
          :active-section="settingsSection"
          class="flex-1 min-w-0 min-h-0"
          @select="goToSettings"
        />
        <ChatSidebar
          v-if="sidebarView === 'conversations'"
          v-show="!mobileSettings"
          class="flex-1 min-w-0 min-h-0 transition-opacity duration-150"
          :class="{
            'mobile-message-list': mobileConversationStack && conversationPeek && listInsetReady,
            // Out before the width squeeze reflows the rows; back in once it has room.
            'opacity-0 overflow-hidden': listHidden,
            'delay-150': !listHidden,
          }"
          :inert="listHidden || undefined"
          :conversations="conversations"
          :activities="activities"
          :active-id="mobileConversationStack ? displayedConversationId : activeConversationId"
          :collapsed="mobileConversationStack ? false : sidebarCollapsed"
          :skip-enter-animation="mobileConversationStack || instantBack"
          :action-pending-id="sessionActionPendingId"
          :enter-delay-base="listEnterDelayBase"
          :collapsible="desktopChrome && !!activeConversationId"
          :feed-state="activityFeed.state.value"
          :sync="isMobile ? activityFeed.sync : undefined"
          @hide="sidebarHidden = true"
          @pin="(id, pinned) => runSessionAction(id, () => pinConversation(id, pinned))"
          @read="(id, read) => runSessionAction(id, () => markConversationRead(id, read))"
          @delete="(id) => runSessionAction(id, () => deleteConversation(id))"
          @select="openConversation"
          @create="handleCreateConversation"
        />
        <CloudSpaceSidebar
          v-if="!mobileSettings && sidebarView === 'cloud-space'"
          class="flex-1 min-w-0 min-h-0"
          :collapsed="sidebarCollapsed"
        />
        <ContainerInspectorSidebar
          v-if="!mobileSettings && sidebarView === 'containers'"
          class="flex-1 min-w-0 min-h-0"
          :collapsed="sidebarCollapsed"
        />

        <!-- Resize handle: a slim scrollbar-like grip sitting in the seam between
             sidebar and content. Drag to resize; click to collapse/expand, or to bring
             a hidden list back. -->
        <div
          v-if="activeConversationId"
          class="resize-handle hidden md:flex absolute top-0 -right-3 w-3 h-full z-50 items-center justify-center cursor-col-resize touch-none select-none focus-visible:outline-none"
          :class="{ 'is-dragging': isDraggingHandle }"
          role="separator"
          aria-orientation="vertical"
          tabindex="0"
          :aria-label="listExpanded ? '调整侧边栏宽度' : '展开侧边栏'"
          :aria-expanded="listExpanded"
          :aria-valuenow="listExpanded ? Math.round(sidebarWidth) : undefined"
          :title="listExpanded ? '拖动调整宽度，点击收起' : '展开侧边栏'"
          @pointerdown="onHandlePointerDown"
          @keydown.left.prevent="nudgeWidth(-RESIZE_STEP)"
          @keydown.right.prevent="nudgeWidth(RESIZE_STEP)"
          @keydown.enter.prevent="toggleCollapse"
          @keydown.space.prevent="toggleCollapse"
        >
          <span class="resize-grip w-1 h-12 rounded-full transition-colors duration-200" />
        </div>
      </div>

      <!-- Content Area: chat or settings destination -->
      <div
        ref="conversationSheet"
        :inert="(!contentActive && !mobileListRevealed) || undefined"
        class="conversation-sheet w-full shrink-0 md:flex-1 md:min-w-0 min-h-0 flex flex-col h-full relative"
        :class="[
          // Outer inset: animated via inline padding below for an active chat so the
          // frame morphs in sync with the sidebar slide; class fallback otherwise.
          contentActive ? 'transition-[padding] duration-300 ease-in-out' : 'md:p-0 p-3',
          // Farewell: behave as the desktop flex child (md: classes are gone < 768px).
          slideOut ? '!flex-1 !shrink min-w-0' : '',
        ]"
        :style="
          contentActive || exitingSettings
            ? {
                padding: chatImmersive
                  ? '0px'
                  : 'var(--shell-edge) var(--shell-edge) var(--shell-edge) var(--shell-seam)',
              }
            : undefined
        "
        @transitionend.self="onSheetTransitionEnd"
      >
        <!-- Share one settings instance across breakpoints so inline drafts survive. -->
        <SettingsView
          v-if="isSettings && (!isMobile || settingsSectionMobile || exitingSettings)"
          :retained-section="exitingSettings?.section"
          :retained-sub="exitingSettings?.sub"
          :mobile="isMobile"
          :full-bleed="fullBleed"
          class="w-full h-full"
          @back="leaveSettingsSection"
        />

        <div
          v-if="storeInitError"
          class="absolute top-3 left-1/2 -translate-x-1/2 z-40 px-3 py-1.5 text-xs text-destructive bg-destructive/10 rounded-md"
        >
          数据加载失败，部分功能可能不可用
        </div>
        <div
          v-if="
            (displayedConversationId || mobileConversationStack) &&
            (!isDestination || mobileConversationStack)
          "
          v-show="!parkedContentHidden"
          class="conversation-content w-full h-full min-h-0"
          :inert="mobileListRevealed || !displayedConversationId || undefined"
          :aria-hidden="mobileListRevealed || !displayedConversationId || undefined"
        >
          <ChatCard
            :configuration-active="
              !isDestination && !!displayedConversationId && !initialContentPending
            "
            :connected="activityFeed.state.value === 'live'"
            :conversation="displayedConversation"
            :messages="displayedMessages"
            :history-loading="initialContentPending || isLoadingMessages"
            :reading-active="!mobileListRevealed && !isDestination && !!displayedConversationId"
            :conversation-title="displayedConversation?.title"
            :is-streaming="displayedIsStreaming"
            :is-running="displayedIsRunning"
            :conversation-id="displayedConversationId"
            :full-bleed="fullBleed"
            :immersive="chatImmersive"
            class="w-full h-full"
            @map-target="
              (target) =>
                displayedConversationId && selectMapTarget(displayedConversationId, target)
            "
            @send="
              ({ text, model, thinking, attachments, agent, systemPrompt, agentConfig, mode }) =>
                sendMessage(
                  text,
                  model,
                  thinking,
                  attachments,
                  agent,
                  systemPrompt,
                  agentConfig,
                  mode
                )
            "
            @regenerate="
              ({ messageId, model, thinking, agent, systemPrompt, agentConfig, mode }) =>
                displayedConversationId &&
                regenerateMessage(displayedConversationId, messageId, {
                  model,
                  thinking,
                  agent,
                  systemPrompt,
                  agentConfig,
                  mode,
                })
            "
            @continue="
              ({ switchChannel, channel, ...settings }) =>
                displayedConversationId &&
                continueRun(displayedConversationId, settings, { switchChannel, channel })
            "
            @edit-message="
              ({
                messageId,
                text,
                attachments,
                model,
                thinking,
                agent,
                systemPrompt,
                agentConfig,
                mode,
              }) =>
                displayedConversationId &&
                editMessage(
                  displayedConversationId,
                  messageId,
                  text,
                  {
                    model,
                    thinking,
                    agent,
                    systemPrompt,
                    agentConfig,
                    mode,
                  },
                  attachments
                )
            "
            @switch-branch="
              (sessionId) =>
                displayedConversationId && switchMessageBranch(displayedConversationId, sessionId)
            "
            @stop="displayedConversationId && stopStreaming(displayedConversationId)"
            @back="goBack"
            @open-settings="goToSettings"
          />
        </div>
        <button
          v-if="mobileListRevealed"
          type="button"
          class="conversation-resume absolute inset-0 z-50 cursor-pointer rounded-[inherit] focus-visible:-outline-offset-4"
          aria-label="回到当前对话"
          @click="resumeConversation"
        />
      </div>
    </div>

    <!-- Global navigation floats above both layers instead of shrinking with the list. -->
    <!-- Keep the mobile glass layer rendered offscreen between visits. Restoring
         display:none can defer its first paint until the return slide has ended. -->
    <div
      v-show="!desktopChrome"
      class="mobile-nav-shell absolute inset-x-3 bottom-[max(0.75rem,env(safe-area-inset-bottom))] z-[60]"
      :class="{
        'mobile-nav-hidden': !mobileNavRevealed,
        'mobile-nav-instant': suppressBreakpointTransition || instantBack,
      }"
      :inert="!mobileNavRevealed || undefined"
      :aria-hidden="!mobileNavRevealed || undefined"
    >
      <SidebarNavBar
        aria-label="主导航"
        class="relative w-full"
        orientation="horizontal"
        :active-view="sidebarView"
        :settings-active="isSettings"
        @navigate="handleNavigate"
        @settings="toggleSettings"
      />
    </div>

    <div
      v-if="workspaceOpen && isPreviewDesktop"
      class="file-preview-resize-handle absolute top-[var(--shell-edge)] bottom-[var(--shell-edge)] z-50 hidden w-3 translate-x-1/2 touch-none select-none cursor-col-resize items-center justify-center md:flex focus-visible:outline-none"
      :class="[{ 'is-dragging': isDraggingPreview }, { 'pointer-events-none': previewClosing }]"
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize file preview"
      :aria-valuenow="Math.round(previewWidth)"
      tabindex="0"
      @pointerdown="onPreviewPointerDown"
      @keydown.left.prevent="growPreview"
      @keydown.right.prevent="shrinkPreview"
    >
      <span class="resize-grip h-12 w-1 rounded-full transition-colors" />
    </div>
    <FilePreviewPane
      v-if="previewFile && activeWorkspace === 'file'"
      :closing="previewClosing"
      @close="handleClosePreview"
    />
    <ContainerTerminalPane
      v-if="hasTerminalTabs"
      v-show="activeWorkspace === 'terminal'"
      :closing="previewClosing"
      @close="handleCloseTerminalPane"
    />
  </div>
</template>

<style scoped>
@media (max-width: 767.98px) {
  .mobile-nav-shell {
    /* Preserve both the transition origin and the glass compositing layer. */
    transform: translate3d(0, 0, 0);
    will-change: transform;
    transition: transform 360ms cubic-bezier(0.22, 0.61, 0.36, 1);
  }

  .mobile-nav-hidden {
    transform: translate3d(0, calc(100% + max(12px, env(safe-area-inset-bottom)) + 8px), 0);
    transition: transform 220ms cubic-bezier(0.4, 0, 1, 1);
    pointer-events: none;
  }

  .mobile-nav-instant {
    transition: none;
  }

  .mobile-conversation-stack {
    --mobile-list-width: calc(100% - 56px);
    position: relative;
    translate: none !important;
  }

  .mobile-conversation-stack > .sidebar-container {
    width: 100%;
    outline: none;
  }

  .mobile-message-list {
    /* Keep the material behind the sheet's curved corner; only inset the content. */
    /* Retain this inset underneath the open sheet, avoiding a list-wide reflow
       when revealing a long conversation list. */
    padding-right: 56px;
  }

  .mobile-conversation-stack > .conversation-sheet {
    position: absolute;
    inset: 0;
    z-index: 40;
    overflow: hidden;
    /* Full screen as before; peeking over the list, one tier up (below). */
    background-color: hsl(var(--background));
    /* Keep a compositor layer ready before tapping the retained sheet. */
    will-change: transform;
    transform: translate3d(0, 0, 0);
    box-shadow: var(--elev-peek);
    /* A changing clipping radius makes WebKit repaint the retained conversation
       during every slide frame. Keep the motion on its transform layer; the backing
       eases between the full-screen and the peeking tier with it. */
    transition:
      transform var(--motion-layout-duration) var(--motion-layout),
      background-color var(--motion-layout-duration) var(--motion-layout);
  }

  .mobile-conversation-stack > .conversation-sheet :deep(.chat-frame) {
    /* This sheet already has an opaque backing. Re-blurring that backing and
       sampling a window-fixed light field during its slide wastes full-screen
       paints in WebKit. Keep the same material attached to the moving card. */
    --glass-filter: none;
    background-attachment: scroll, scroll;
    box-shadow: none;
  }

  .mobile-list-revealed > .conversation-sheet {
    transform: translate3d(var(--mobile-list-width), 0, 0);
    border-radius: 32px 0 0 32px;
    padding: 0 !important;
    /* Peeking over the list it is the raised layer: one material tier above the list's plate. */
    background-color: var(--raised-solid);
  }

  /* Other bottom tabs use the full width; only Messages retains the edge. */
  .mobile-sheet-parked > .conversation-sheet {
    transform: translate3d(calc(100% + 32px), 0, 0);
    border-radius: 32px 0 0 32px;
    padding: 0 !important;
    transition: transform 180ms cubic-bezier(0.4, 0, 1, 1);
  }

  /* Native back already animates a page snapshot; do not replay it on commit. */
  .mobile-native-back > .conversation-sheet {
    transition: none;
  }

  html.no-shadow .mobile-conversation-stack > .conversation-sheet {
    box-shadow: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .mobile-conversation-stack > .conversation-sheet,
  .mobile-nav-shell {
    transition: none;
  }
}

/* Seam resize handle: neutral-gray grip like a scrollbar thumb — subtle at rest,
   slightly more visible on hover/drag, never a harsh dark bar. */
.resize-grip {
  background-color: hsl(var(--muted-foreground) / 0.1);
}

.resize-handle:hover .resize-grip,
.resize-handle.is-dragging .resize-grip {
  background-color: hsl(var(--muted-foreground) / 0.4);
}

.file-preview-resize-handle:hover .resize-grip,
.file-preview-resize-handle.is-dragging .resize-grip {
  background-color: hsl(var(--muted-foreground) / 0.4);
}

/* Centred in the seam between the sheet and the pane, wherever the pane is on its way
   in or out (--workspace-reveal, useWorkspaceReveal). */
.file-preview-resize-handle {
  /* Midway between the chat's edge, r·(width + seam) + edge in from the window, and
     the pane's, r·(width + edge). */
  right: calc(
    var(--shell-edge) / 2 + var(--workspace-reveal, 1) *
      (var(--file-preview-width) + (var(--shell-seam) + var(--shell-edge)) / 2)
  );
  opacity: var(--workspace-reveal, 1);
}

/* While dragging the sidebar seam, the chat panel and sidebar (both ~1000×776px
   glass surfaces) would otherwise re-run their backdrop blur every frame as their
   width and backdrop change — ~1M px² of Gaussian blur per frame, the real source
   of drag jank (layout reflow itself measures ~0.1ms). Suspend backdrop-filter for
   the duration of the drag; it's a transient interaction and the blur returns
   instantly on release.

   Crucially also kill `transition` here: many of these glass elements carry
   `transition-all duration-300/500`, which animates the backdrop-filter PROPERTY too.
   Without this, setting it to `none` eases from blur(12px)→0 over 300–500ms — the
   blur keeps repainting for half a second into the drag, read by the eye as a laggy,
   non-1:1 seam. Forcing transition:none makes the suspend (and its restoration on
   release) instantaneous, so the seam tracks the pointer exactly.

   The list keeps its own transitions: on desktop it draws no glass, and crossing the
   collapse threshold mid-drag morphs its header and rows along with its width. */
.is-resizing :deep(*) {
  backdrop-filter: none !important;
}
.is-resizing :deep(:not(.sidebar-container, .sidebar-container *)) {
  transition: none !important;
}
</style>
