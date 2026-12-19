import {
  computed,
  nextTick,
  onUnmounted,
  reactive,
  ref,
  watch,
  type ComputedRef,
  type Ref,
} from 'vue'
import type { Virtualizer } from '@tanstack/vue-virtual'
import type { Message } from '@/features/chat/types'
import type { DisplayMessage } from '@/features/chat/groupToolCallMessages'
import { MOTION } from '@/shared/motion/tokens'
import {
  projectTodoChapters,
  type ChapterDividerState,
  type ChatVirtualRow,
  type TodoChapterStatus,
} from '@/features/chat/utils/todoChapters'
import type { ChapterFoldMode } from './useChapterFoldMotion'
import type { TodoChapterVisualPhase } from './TodoChapterRow.vue'

const COMPLETE_PULSE_TAIL_MS = Math.round(MOTION.layout.duration * 1.5)
const PLACEHOLDER_HOLD_MS = Math.round(MOTION.fade.duration * 0.9)
const REVEAL_WIPE_MS = Math.round(MOTION.layout.duration * 0.75)

export function estimateChatRowSize(
  row: ChatVirtualRow | undefined,
  measuredHeights: ReadonlyMap<string, number>
): number {
  if (!row) return 160
  const measured = measuredHeights.get(row.id)
  if (measured !== undefined) return measured
  return row.kind === 'chapter' ? 28 : 160
}

export interface UseTodoChapterViewOptions {
  scope: Ref<string>
  displayMessages: ComputedRef<DisplayMessage[]>
  superseded: ComputedRef<ReadonlySet<Message>>
  runActive: ComputedRef<boolean>
  lastRunStatus: ComputedRef<string | undefined>
  showSharePreview: Ref<boolean>
  isInitialLoad: Ref<boolean>
  historyLoading: Ref<boolean | undefined>
  reducedMotion: MediaQueryList
  atBottom: Ref<boolean>
  detachFromBottom: () => void
  dividerStateOf: (msg: Message) => ChapterDividerState | undefined
  measuredHeights: Map<string, number>
  scrollRef: Ref<HTMLDivElement | null>
  getVirtualizer: () => Virtualizer<HTMLDivElement, Element> | undefined
  viewTop: (scroller: HTMLElement) => number
  holdOffset: (delta: number) => void
  hasActiveEnter: (chapterId: string) => boolean
  hasActiveLeave: (chapterId: string) => boolean
}

export function useTodoChapterView(options: UseTodoChapterViewOptions) {
  // Reader manual overrides keyed by durable chapter id (`todo-ch:${callId}` or partial alias).
  // Cleared on conversation scope switch, preserved across virtualizer unmounts and goesOnAs.
  const overrides = ref<Map<string, boolean>>(new Map())

  // Per-patch transient sets read synchronously by <EnterGroup> hooks during the DOM patch,
  // then cleared on nextTick so virtualizer scroll unmounts/remounts never replay fold motion.
  const expandingChapterIds = reactive(new Set<string>())
  const collapsingChapterIds = new Set<string>()
  const extrudingChapterIds = reactive(new Set<string>())
  const manualTogglingIds = new Set<string>()
  const foldSuppressedMessageIds = new Set<string>()
  const wrappedInFlightChapterIds = new Set<string>()
  const stowing = reactive(new Map<string, TodoChapterStatus>())
  const phases = reactive(new Map<string, TodoChapterVisualPhase>())
  const timers = new Map<string, ReturnType<typeof setTimeout>>()

  const projection = computed(() =>
    projectTodoChapters({
      displayMessages: options.displayMessages.value,
      superseded: options.superseded.value,
      overrides: overrides.value,
      runActive: options.runActive.value,
      lastRunStatus: options.lastRunStatus.value,
      dividerStateOf: options.dividerStateOf,
    })
  )

  const clearPhase = (id: string) => {
    clearTimeout(timers.get(id))
    timers.delete(id)
    phases.delete(id)
  }

  const clearChapter = (id: string) => {
    clearPhase(id)
    stowing.delete(id)
  }

  const flushChoreography = () => {
    for (const id of timers.keys()) clearPhase(id)
    stowing.clear()
  }

  const playPhase = (id: string, phase: TodoChapterVisualPhase, duration: number) => {
    clearPhase(id)
    phases.set(id, phase)
    timers.set(
      id,
      setTimeout(() => {
        if (phase === 'placeholder') playPhase(id, 'revealing', REVEAL_WIPE_MS)
        else clearPhase(id)
      }, duration)
    )
  }

  const isChapterAboveViewport = (chapterId: string): boolean => {
    if (options.atBottom.value) return false
    const scroller = options.scrollRef.value
    const instance = options.getVirtualizer()
    if (!scroller || !instance) return false
    const top = options.viewTop(scroller)
    const headerItem = instance.measurementsCache.find((item) => String(item.key) === chapterId)
    return !!headerItem && headerItem.end <= top
  }

  const holdAboveViewportFold = (memberIds: readonly string[]) => {
    let removedAbove = 0
    for (const msgId of memberIds) {
      removedAbove += options.measuredHeights.get(msgId) ?? 160
    }
    if (removedAbove > 0) options.holdOffset(-removedAbove)
  }

  const notifyFoldLeaveSettled = (id: string) => {
    if (!stowing.delete(id)) return
    if (projection.value.chapters.get(id)?.status === 'completed') {
      playPhase(id, 'completing', COMPLETE_PULSE_TAIL_MS)
    }
  }

  watch(options.scope, () => {
    overrides.value = new Map()
    expandingChapterIds.clear()
    collapsingChapterIds.clear()
    extrudingChapterIds.clear()
    manualTogglingIds.clear()
    foldSuppressedMessageIds.clear()
    wrappedInFlightChapterIds.clear()
  })

  // HUD 动效只改变标题的呈现。消息始终跟随原来的流式队列，同一条消息跨章节保留节点。
  watch(
    () =>
      [
        options.scope.value,
        projection.value,
        options.isInitialLoad.value,
        options.historyLoading.value,
        options.showSharePreview.value,
      ] as const,
    (
      [scope, next, initial, history, sharing],
      [prevScope, prev, wasInitial, wasHistory, wasSharing]
    ) => {
      if (
        scope !== prevScope ||
        initial ||
        history ||
        sharing ||
        wasInitial ||
        wasHistory ||
        wasSharing
      ) {
        flushChoreography()
        return
      }
      const animate =
        !options.reducedMotion.matches && typeof Element.prototype.animate === 'function'
      for (const id of prev.chapters.keys()) {
        if (!next.chapters.has(id)) {
          clearChapter(id)
          wrappedInFlightChapterIds.delete(id)
        }
      }
      for (const row of next.rows) {
        if (row.kind !== 'chapter' || manualTogglingIds.has(row.id)) continue
        const { id, chapter } = row
        const old = prev.chapters.get(id)
        if (!old) {
          if (prev.rows.some((r) => r.id === row.labelSource.id)) wrappedInFlightChapterIds.add(id)
          if (animate && chapter.status === 'in_progress') {
            extrudingChapterIds.add(id)
            playPhase(id, 'placeholder', PLACEHOLDER_HOLD_MS)
            void nextTick(() => extrudingChapterIds.delete(id))
          }
          continue
        }
        if (old.expanded && !chapter.expanded) {
          clearPhase(id)
          if (isChapterAboveViewport(id)) {
            holdAboveViewportFold(old.memberMessageIds)
          } else if (animate) {
            collapsingChapterIds.add(id)
            stowing.set(id, old.status)
            void nextTick(() => {
              collapsingChapterIds.delete(id)
              if (!options.hasActiveLeave(id)) notifyFoldLeaveSettled(id)
            })
          }
        } else if (animate && old.status === 'in_progress' && chapter.status === 'completed') {
          playPhase(id, 'completing', COMPLETE_PULSE_TAIL_MS)
        }
      }
    }
  )

  const visibleRows = computed<ChatVirtualRow[]>(() => {
    const rows = projection.value.rows
    if (!stowing.size) return rows
    return rows.map((row) => {
      const status = stowing.get(row.id)
      return status && row.kind === 'chapter'
        ? { ...row, chapter: { ...row.chapter, status } }
        : row
    })
  })

  const visualPhaseOf = (id: string): TodoChapterVisualPhase => phases.get(id) ?? 'idle'

  const setChapterExpanded = (chapterId: string, expanded: boolean) => {
    clearChapter(chapterId)
    const chapter = projection.value.chapters.get(chapterId)
    const next = new Map(overrides.value)
    next.set(chapterId, expanded)
    if (chapter) {
      for (const alias of chapter.aliases) next.delete(alias)
    }
    overrides.value = next
  }

  const isMessageSuppressingEnter = (row: ChatVirtualRow): boolean =>
    row.kind === 'message' &&
    (foldSuppressedMessageIds.has(row.msg.id) ||
      (!!row.chapterId && expandingChapterIds.has(row.chapterId)))

  const isRowActivelyExpanding = (row: ChatVirtualRow): boolean =>
    (row.kind === 'chapter' &&
      (extrudingChapterIds.has(row.id) || options.hasActiveEnter(row.id))) ||
    (row.kind === 'message' &&
      !!row.chapterId &&
      (expandingChapterIds.has(row.chapterId) || options.hasActiveEnter(row.chapterId)))

  const enterFoldOf = (
    el: HTMLElement
  ): { groupKey: string; mode: ChapterFoldMode } | undefined => {
    const chRowId = el.dataset.chapterRowId
    if (chRowId && extrudingChapterIds.has(chRowId)) {
      return { groupKey: chRowId, mode: 'extrude' }
    }
    const chId = el.dataset.chapterId
    if (chId && expandingChapterIds.has(chId)) {
      return { groupKey: chId, mode: 'tuck' }
    }
    return undefined
  }

  const leaveFoldOf = (el: HTMLElement): string | undefined => {
    const msgId = el.dataset.messageId
    const chId =
      el.dataset.chapterId || (msgId ? projection.value.chapterIdByMessageId.get(msgId) : undefined)
    if (chId && collapsingChapterIds.has(chId)) return chId
    return undefined
  }

  const wasLabelSourceAlreadyRendered = (chapterId: string): boolean =>
    wrappedInFlightChapterIds.has(chapterId)

  const toggleChapter = (chapterId: string, triggerEl: HTMLElement | null) => {
    if (options.showSharePreview.value) return
    const chapter = projection.value.chapters.get(chapterId)
    if (!chapter || chapter.forceExpanded) return
    clearChapter(chapterId)

    const nextExpanded = !chapter.expanded
    // Stop stick-to-bottom from yanking the clicked chapter header away from the reader's cursor.
    if (options.atBottom.value) options.detachFromBottom()

    const scroller = options.scrollRef.value
    const beforeTop = triggerEl?.getBoundingClientRect().top

    manualTogglingIds.add(chapterId)
    if (nextExpanded) {
      for (const id of chapter.memberMessageIds) {
        foldSuppressedMessageIds.add(id)
      }
      expandingChapterIds.add(chapterId)
    } else {
      collapsingChapterIds.add(chapterId)
    }

    const next = new Map(overrides.value)
    next.set(chapterId, nextExpanded)
    for (const alias of chapter.aliases) next.delete(alias)
    overrides.value = next

    void nextTick(() => {
      if (triggerEl?.isConnected && scroller && beforeTop !== undefined) {
        const drift = triggerEl.getBoundingClientRect().top - beforeTop
        if (Math.abs(drift) > 0.5) scroller.scrollTop += drift
      }
      manualTogglingIds.delete(chapterId)
      expandingChapterIds.delete(chapterId)
      collapsingChapterIds.delete(chapterId)
    })
  }

  options.reducedMotion.addEventListener?.('change', flushChoreography)
  onUnmounted(() => {
    options.reducedMotion.removeEventListener?.('change', flushChoreography)
    flushChoreography()
  })

  return {
    projection,
    visibleRows,
    visualPhaseOf,
    wipeDuration: REVEAL_WIPE_MS,
    notifyFoldLeaveSettled,
    setChapterExpanded,
    toggleChapter,
    isMessageSuppressingEnter,
    isRowActivelyExpanding,
    enterFoldOf,
    leaveFoldOf,
    wasLabelSourceAlreadyRendered,
  }
}
