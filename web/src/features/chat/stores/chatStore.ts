import { computed, markRaw, reactive, ref, shallowReactive, watch, onScopeDispose } from 'vue'
import { defineStore } from 'pinia'
import type {
  Conversation,
  ComposerImageAttachment,
  ImageAttachment,
  Message,
  LocalRunTiming,
  QueuedInput,
} from '@/features/chat/types'

import type { ConversationActivity, TreeActivity } from '@/shared/types'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'
import { branchToActivity, branchToConversation } from '../mappers/sessionMappers'
import { clearInboxRecovery, readInboxRecovery, writeInboxRecovery } from '../inboxRecoveryStorage'
import { clearQuestionRecovery } from '../questionRecoveryStorage'
import {
  clearComposerDrafts,
  readComposerDrafts,
  writeComposerDrafts,
} from '../composerDraftStorage'

export const useChatStore = defineStore('chat', () => {
  const conversations = ref<Conversation[]>([])
  const deletedConversationIds = new Set<string>()
  // An entry nothing on the server backs: a new chat or the demo.
  const isUnbacked = (id: string) =>
    isEphemeralConversationId(id) && !conversations.value.find((c) => c.id === id)?.sessionId
  // Activity arrives per tree; each tree's `branches` are its list entries.
  // `activities` is per entry, the shape every consumer reads.
  const treeActivities = ref<Record<string, TreeActivity>>({})
  const activities = ref<Record<string, ConversationActivity>>({})
  // Maps branch/conversation id -> tree id learned from history or activity before conv rows exist.
  const branchTreeIds = ref<Record<string, string>>({})
  const recordBranchTree = (branchId: string, treeId: string | undefined): void => {
    if (branchId && treeId) branchTreeIds.value[branchId] = treeId
  }
  const treeIdOf = (conversationId: string | null | undefined): string | undefined => {
    if (!conversationId) return undefined
    return (
      conversations.value.find((c) => c.id === conversationId)?.treeId ||
      branchTreeIds.value[conversationId]
    )
  }
  // The last run each entry's own stream saw end. The feed reports the same end a
  // moment later; until then an entry naming that run as active is not running.
  const endedRuns = new Map<string, string>()
  // The run of an entry the user stopped, by its server id, until it ends.
  const stoppedRuns = new Map<string, string>()
  const settleEnded = (id: string, activity: ConversationActivity): ConversationActivity =>
    activity.running && activity.active_run?.run_id === endedRuns.get(id)
      ? { ...activity, running: false, active_run: undefined }
      : activity
  /** The entry's stream saw `runId` end: the entry is not running it any more. */
  const endRun = (id: string, runId: string) => {
    endedRuns.set(id, runId)
    if (stoppedRuns.get(id) === runId) stoppedRuns.delete(id)
    const activity = activities.value[id]
    if (!activity) return
    const settled = settleEnded(id, activity)
    if (settled === activity) return
    activities.value[id] = settled
  }
  // Pins still saving: an update cannot flip them back before the save settles.
  const pendingPins = new Set<string>()
  // Pins an entry at once and saves it; a failed save puts the pin back.
  const pinEntry = async (id: string, pinned: boolean, save: () => Promise<void>) => {
    if (pendingPins.has(id)) return
    const previous = conversations.value.find((c) => c.id === id)?.pinned
    pendingPins.add(id)
    const set = (value: boolean | undefined) => {
      const conversation = conversations.value.find((c) => c.id === id)
      if (conversation) conversation.pinned = value
    }
    set(pinned)
    try {
      await save()
    } catch (error) {
      set(previous)
      throw error
    } finally {
      pendingPins.delete(id)
    }
  }
  const removeTree = (treeId: string) => {
    for (const conversation of conversations.value.filter((c) => c.treeId === treeId)) {
      removeConversation(conversation.id)
    }
  }
  // An entry the server no longer lists stopped being a leaf (another branch grew
  // from its tail), or was deleted. The open or streaming one stays until left.
  const keepsEntry = (id: string) => activeConversationId.value === id || !!runs.get(id)?.stream
  const applyTree = (treeId: string, activity: TreeActivity) => {
    treeActivities.value[treeId] = activity
    if (activity.deleted) {
      removeTree(treeId)
      return
    }
    const branches = activity.branches
    const listed = new Set(branches.map((branch) => branch.session_id))
    for (const branch of branches) {
      if (deletedConversationIds.has(branch.session_id)) continue
      recordBranchTree(branch.session_id, treeId)
      const mapped = branchToConversation(branch)
      activities.value[mapped.id] = settleEnded(
        mapped.id,
        branchToActivity(branch, activity.version)
      )
      const conversation = conversations.value.find((c) => c.id === mapped.id)
      if (!conversation) {
        conversations.value.push(mapped)
        continue
      }
      conversation.origin = mapped.origin
      conversation.group = mapped.group
      conversation.primary = mapped.primary
      conversation.treeId = treeId
      // A reply still streaming is not on the server yet: keep what this tab shows.
      if (mapped.avatars) conversation.avatars = mapped.avatars
      conversation.title = mapped.title
      if (!pendingPins.has(mapped.id)) conversation.pinned = mapped.pinned
      conversation.updatedAt = Math.max(conversation.updatedAt, mapped.updatedAt)
      if (!runs.get(mapped.id)?.stream) conversation.lastMessage = mapped.lastMessage
    }
    for (const conversation of conversations.value.filter((c) => c.treeId === treeId)) {
      if (listed.has(conversation.id)) continue
      const stale = activities.value[conversation.id]
      if (stale) activities.value[conversation.id] = { ...stale, running: false }
      if (!keepsEntry(conversation.id)) {
        conversations.value = conversations.value.filter((c) => c !== conversation)
      }
    }
  }
  const setEntryRead = (id: string, read: boolean) => {
    const current = activities.value[id]
    if (!current) return
    activities.value[id] = read
      ? { ...current, has_unread: false, marked_unread: false, unread_runs: [] }
      : { ...current, has_unread: true, marked_unread: true }
  }
  // Changed trees: newer versions only.
  const applyActivities = (delta: Record<string, TreeActivity>) => {
    for (const [treeId, activity] of Object.entries(delta)) {
      if (activity.version <= (treeActivities.value[treeId]?.version ?? -1)) continue
      applyTree(treeId, activity)
    }
  }
  // Another server: its trees are another set, at versions of their own.
  const forgetActivity = () => {
    treeActivities.value = {}
    activities.value = {}
  }
  const treeVersions = () =>
    new Map(Object.entries(treeActivities.value).map(([id, a]) => [id, a.version]))
  // A complete snapshot: a known tree it lacks was deleted elsewhere, unless a
  // delta newer than `base` (the versions when the snapshot was requested) brought
  // it in meanwhile; the tombstone keeps its version. Entries of trees it does not
  // list (a cache seed) go too, except the open and streaming one.
  const applySnapshot = (
    snapshot: Record<string, TreeActivity>,
    base: Map<string, number> = treeVersions()
  ) => {
    applyActivities(snapshot)
    for (const [treeId, old] of Object.entries(treeActivities.value)) {
      if (snapshot[treeId] || old.deleted || old.version !== base.get(treeId)) continue
      applyTree(treeId, { ...old, deleted: true, branches: [] })
    }
    conversations.value = conversations.value.filter(
      (c) => !c.treeId || !!treeActivities.value[c.treeId] || keepsEntry(c.id)
    )
  }
  const messages = ref<Record<string, Message[]>>({})
  // Active epoch/delta instructions SHA-256 hex digest per conversation (absent if unknown).
  const instructionsHashes = ref<Record<string, string>>({})
  const setInstructionsHash = (conversationId: string, hash: string | undefined): void => {
    if (hash) {
      instructionsHashes.value = { ...instructionsHashes.value, [conversationId]: hash }
    } else if (conversationId in instructionsHashes.value) {
      const { [conversationId]: _, ...rest } = instructionsHashes.value
      instructionsHashes.value = rest
    }
  }
  const activeConversationId = ref<string | null>(null)
  const isLoadingSessions = ref(false)
  const isLoadingMessages = ref(false)
  const isHydrated = ref(false)
  // Everything a run of an entry keeps locally, in one record per entry: its stream
  // (several entries stream at once; the open one is only the one on screen), the
  // run timing the working bar shows, the replay hold and the resume probe.
  // Renaming or removing an entry moves or drops the whole record.
  interface EntryRun {
    stream?: { controller: AbortController; requestId: number }
    timing?: LocalRunTiming
    // The replay hold: a resumed round's backlog shows once complete. Owned by a
    // token so only the follower that set it can clear it.
    hold?: symbol
    // A page-load resume shows the run as working while it probes; the probe
    // gives the indicator back to what it replaced when it finds no stream.
    probe?: { timing: LocalRunTiming; previous?: LocalRunTiming }
    // Bumped whenever the entry's stream changes owner, so a load started
    // before can tell its snapshot is stale.
    version: number
  }
  const runs = reactive(new Map<string, EntryRun>())
  const entryRun = (id: string): EntryRun => {
    if (!runs.has(id)) runs.set(id, { version: 0 })
    return runs.get(id)!
  }
  let lastRequestId = 0
  const getConversationStreamVersion = (id: string) => runs.get(id)?.version ?? 0
  const runTiming = (id: string | null): LocalRunTiming | undefined =>
    id ? runs.get(id)?.timing : undefined
  const finishLocalRun = (conversationId: string) => {
    for (const message of messages.value[conversationId] ?? []) {
      message.retryHint = undefined
      if (message.role === 'assistant') message.streamConnected = false
      for (const tool of message.tool_calls ?? []) {
        tool.awaitingResult = false
        if (tool.status === 'running') tool.status = 'done'
      }
    }
    const timing = runTiming(conversationId)
    if (timing && timing.finishedAt === undefined) {
      timing.finishedAt = Date.now()
      // A phase is a step of the run in progress (compacting).
      timing.phase = undefined
      timing.stopping = undefined
    }
  }
  let lastRunId = 0
  const createRunTiming = (
    requestId: number,
    conversationId: string,
    actorName?: string
  ): LocalRunTiming => ({
    runId: ++lastRunId,
    requestId,
    conversationId,
    startedAt: Date.now(),
    ...(actorName ? { actorName } : {}),
  })
  const startRunTiming = (conversationId: string, requestId: number, actorName?: string) => {
    const run = entryRun(conversationId)
    run.version++
    run.timing = createRunTiming(requestId, conversationId, actorName)
  }
  const beginRunProbe = (conversationId: string, actorName?: string): LocalRunTiming => {
    const run = entryRun(conversationId)
    // A probe replacing a shown one gives back what that one replaced.
    const previous = run.probe && run.probe.timing === run.timing ? run.probe.previous : run.timing
    run.timing = createRunTiming(0, conversationId, actorName)
    // The stored (reactive) object is the identity callers hand back.
    const timing = run.timing
    run.probe = { timing, previous }
    return timing
  }
  /** A probe that found no stream gives the indicator back to what it showed before. */
  const endRunProbe = (timing: LocalRunTiming): void => {
    const run = timing.conversationId ? runs.get(timing.conversationId) : undefined
    if (!run || run.probe?.timing !== timing) return
    if (run.timing === timing) run.timing = run.probe.previous
    run.probe = undefined
  }
  const drafts = ref<Record<string, string>>(readComposerDrafts())
  // Drafts change only by replacement, so the watch sees every change; a
  // failed write leaves the draft in memory for this page.
  watch(drafts, (value) => writeComposerDrafts(value), { flush: 'post' })
  // File objects cannot be serialized in inbox recovery JSON. Keep unsent images
  // here so switching conversations or remounting the composer preserves retries.
  const composerImageDrafts = shallowReactive(new Map<string, ComposerImageAttachment[]>())
  // Turns queued into a running conversation's inbox, in send order.
  const recovery = readInboxRecovery()
  const queuedInputs = ref<Record<string, QueuedInput[]>>(recovery?.queued ?? {})
  // Undelivered input handed back to the composer (withdrawn or failed to queue);
  // the composer of that conversation consumes it when shown.
  const composerRestores = ref<Record<string, { text: string; attachments?: ImageAttachment[] }[]>>(
    recovery?.restores ?? {}
  )
  // Inbox outcomes that raced ahead of their POST response, by conversation.
  const settledInbox = new Map<string, Map<number, 'delivered' | 'withdrawn'>>(
    recovery?.settled.map(([id, entries]) => [id, new Map(entries)])
  )
  const inboxRevision = ref(0)
  const inboxComposerDrafts = ref<
    Record<string, { text: string; attachments?: ImageAttachment[] }>
  >(recovery?.drafts ?? {})
  const saveInboxComposerDraft = (id: string, text: string, attachments?: ImageAttachment[]) => {
    inboxComposerDrafts.value[id] = { text, attachments }
  }
  const clearInboxComposerDraft = (id: string) => {
    delete inboxComposerDrafts.value[id]
  }
  const inboxErrors = ref<Record<string, string>>({})
  const inboxVersions = new Map<string, number>()
  const inboxSnapshotRequests = new Map<string, number>()
  const inboxGeneration = ref(0)
  const touchInbox = (id: string) => inboxVersions.set(id, (inboxVersions.get(id) ?? 0) + 1)
  const settleInbox = (conversationId: string, id: number, status: 'delivered' | 'withdrawn') => {
    let settled = settledInbox.get(conversationId)
    if (!settled) settledInbox.set(conversationId, (settled = new Map()))
    const first = !settled.has(id)
    settled.set(id, status)
    while (settled.size > 512) settled.delete(settled.keys().next().value!)
    inboxRevision.value++
    touchInbox(conversationId)
    return first
  }
  const flushInboxRecovery = () => {
    if (
      !writeInboxRecovery({
        queued: queuedInputs.value,
        restores: composerRestores.value,
        settled: Array.from(settledInbox, ([id, entries]) => [id, Array.from(entries)]),
        drafts: inboxComposerDrafts.value,
      })
    ) {
      for (const id of new Set([
        ...Object.keys(queuedInputs.value),
        ...Object.keys(composerRestores.value),
        ...Object.keys(inboxComposerDrafts.value),
      ])) {
        inboxErrors.value[id] = '本机暂存空间不足，刷新前请确认排队状态'
      }
    }
  }
  watch([queuedInputs, composerRestores, inboxRevision, inboxComposerDrafts], flushInboxRecovery, {
    deep: true,
    flush: 'post',
  })
  if (typeof window !== 'undefined') {
    window.addEventListener('pagehide', flushInboxRecovery)
    onScopeDispose(() => window.removeEventListener('pagehide', flushInboxRecovery))
  }

  const addQueuedInput = (conversationId: string, item: QueuedInput): void => {
    queuedInputs.value[conversationId] = [...(queuedInputs.value[conversationId] ?? []), item]
  }

  const findQueuedInput = (conversationId: string, localId: string): QueuedInput | undefined =>
    queuedInputs.value[conversationId]?.find((item) => item.localId === localId)

  // Delivered turns whose real turn is still held back with a replay: they stay
  // shown in the queue until the replay shows that turn, in the same update.
  const heldQueued = ref<Record<string, QueuedInput[]>>({})
  const removeQueuedInput = (conversationId: string, localId: string): QueuedInput | undefined => {
    const list = queuedInputs.value[conversationId]
    const item = list?.find((entry) => entry.localId === localId)
    if (!list || !item) return undefined
    const rest = list.filter((entry) => entry !== item)
    if (rest.length) queuedInputs.value[conversationId] = rest
    else delete queuedInputs.value[conversationId]
    return item
  }
  /** A delivered turn leaves the queue; while a replay holds its real turn back, it stays shown. */
  const handOffQueuedInput = (conversationId: string, localId: string): void => {
    const item = removeQueuedInput(conversationId, localId)
    if (item && isReplayHeld(conversationId))
      heldQueued.value[conversationId] = [...(heldQueued.value[conversationId] ?? []), item]
  }
  /** The queue as it shows: what is queued, plus delivered turns not shown yet. */
  const shownQueuedInputs = (conversationId: string): QueuedInput[] => {
    const queued = queuedInputs.value[conversationId] ?? []
    const held = heldQueued.value[conversationId]
    return held ? [...held, ...queued] : queued
  }

  const takeQueuedByInboxId = (
    conversationId: string,
    inboxId: number
  ): QueuedInput | undefined => {
    const item = queuedInputs.value[conversationId]?.find((entry) => entry.inboxId === inboxId)
    return item ? removeQueuedInput(conversationId, item.localId) : undefined
  }

  const restoreToComposer = (
    conversationId: string,
    text: string,
    attachments?: ImageAttachment[]
  ): void => {
    if (!text.trim() && !attachments?.length) return
    composerRestores.value[conversationId] = [
      ...(composerRestores.value[conversationId] ?? []),
      { text, attachments },
    ]
  }

  const takeComposerRestores = (conversationId: string, maxAttachments = Infinity) => {
    const restores = composerRestores.value[conversationId] ?? []
    let room = Math.max(0, maxAttachments)
    const taken: typeof restores = []
    const remaining: typeof restores = []
    for (const item of restores) {
      const attachments = item.attachments?.slice(0, room)
      room -= attachments?.length ?? 0
      if (item.text || attachments?.length) taken.push({ ...item, attachments })
      const overflow = item.attachments?.slice(attachments?.length ?? 0)
      if (overflow?.length) remaining.push({ text: '', attachments: overflow })
    }
    if (!taken.length) return taken
    const draft = inboxComposerDrafts.value[conversationId]
    saveInboxComposerDraft(
      conversationId,
      [...taken.map((item) => item.text).filter(Boolean), draft?.text].filter(Boolean).join('\n'),
      [...taken.flatMap((item) => item.attachments ?? []), ...(draft?.attachments ?? [])]
    )
    if (remaining.length) composerRestores.value[conversationId] = remaining
    else delete composerRestores.value[conversationId]
    return taken
  }
  const continuationAnchors = ref(new Map<string, number | null>())

  // Is any entry streaming (e.g. defer an app update until none does).
  const isStreaming = computed(() => [...runs.values()].some((run) => !!run.stream))
  // The entries a stream runs here for.
  const streamingIds = computed(() =>
    [...runs.entries()].filter(([, run]) => !!run.stream).map(([id]) => id)
  )

  // Does this entry's own stream run here. Reactive inside a computed/effect.
  const isConversationStreaming = (conversationId: string | null): boolean =>
    conversationId !== null && !!runs.get(conversationId)?.stream

  const isConversationRunning = (conversationId: string | null): boolean =>
    isConversationStreaming(conversationId) ||
    (conversationId !== null && activities.value[conversationId]?.running === true)

  const streamSignal = (conversationId: string): AbortSignal | undefined =>
    runs.get(conversationId)?.stream?.controller.signal

  const removeConversation = (id: string) => {
    deletedConversationIds.add(id)
    abortStreamingRequest(id)
    runs.delete(id)
    conversations.value = conversations.value.filter((conversation) => conversation.id !== id)
    delete messages.value[id]
    setInstructionsHash(id, undefined)
    delete activities.value[id]
    delete branchTreeIds.value[id]
    endedRuns.delete(id)
    stoppedRuns.delete(id)
    continuationAnchors.value.delete(id)
    clearDraft(id)
    composerImageDrafts.delete(id)
    delete queuedInputs.value[id]
    delete heldQueued.value[id]
    delete composerRestores.value[id]
    settledInbox.delete(id)
    clearInboxComposerDraft(id)
    delete inboxErrors.value[id]
    touchInbox(id)
    if (activeConversationId.value === id) activeConversationId.value = null
  }

  const hydrate = (
    initialConversations: Conversation[],
    initialMessages: Record<string, Message[]>
  ): void => {
    if (isHydrated.value) return
    conversations.value = initialConversations
    messages.value = initialMessages
    isHydrated.value = true
  }

  const setConversations = (nextConversations: Conversation[]): void => {
    conversations.value = nextConversations
  }

  const setConversationMessages = (conversationId: string, nextMessages: Message[]): void => {
    messages.value = {
      ...messages.value,
      [conversationId]: nextMessages,
    }
  }

  const setActiveConversation = (conversationId: string | null): void => {
    activeConversationId.value = conversationId
  }

  const setLoadingSessions = (loading: boolean): void => {
    isLoadingSessions.value = loading
  }

  const setLoadingMessages = (loading: boolean): void => {
    isLoadingMessages.value = loading
  }

  // A new stream of an entry replaces that entry's previous one only.
  const replaceStream = (conversationId: string) => {
    const previous = runs.get(conversationId)?.stream
    if (!previous) return
    finishLocalRun(conversationId)
    previous.controller.abort()
  }
  const ownStream = (conversationId: string, controller: AbortController) => {
    const requestId = ++lastRequestId
    entryRun(conversationId).stream = { controller: markRaw(controller), requestId }
    return requestId
  }

  const beginStreamingRequest = (
    conversationId: string,
    actorName?: string
  ): { requestId: number; controller: AbortController } => {
    replaceStream(conversationId)
    const controller = new AbortController()
    const requestId = ownStream(conversationId, controller)
    startRunTiming(conversationId, requestId, actorName)
    return { requestId, controller }
  }

  const adoptStreamingRequest = (
    controller: AbortController,
    conversationId: string,
    actorName?: string,
    /** The probe that found this stream: its timing carries on as the run's. */
    probeTiming?: LocalRunTiming
  ): { requestId: number } => {
    replaceStream(conversationId)
    const requestId = ownStream(conversationId, controller)
    const run = entryRun(conversationId)
    // A probe the indicator moved past (replaced, or stopped) cannot carry on.
    const carried =
      probeTiming && run.probe?.timing === probeTiming && run.timing === probeTiming
        ? probeTiming
        : null
    if (probeTiming && run.probe?.timing === probeTiming) run.probe = undefined
    if (carried && carried.finishedAt === undefined) {
      run.version++
      carried.requestId = requestId
      if (actorName) carried.actorName = actorName
    } else {
      startRunTiming(conversationId, requestId, actorName)
    }
    return { requestId }
  }

  const ownerOf = (requestId: number): string | undefined => {
    for (const [id, run] of runs) if (run.stream?.requestId === requestId) return id
    return undefined
  }

  const liveTiming = (requestId: number): LocalRunTiming | undefined => {
    const timing = runTiming(ownerOf(requestId) ?? null)
    return timing?.requestId === requestId && timing.finishedAt === undefined ? timing : undefined
  }

  const setRunStartedAt = (requestId: number, startedAt: number): void => {
    const timing = liveTiming(requestId)
    if (timing && Number.isFinite(startedAt)) timing.startedAt = startedAt
  }

  const setRunActorName = (requestId: number, actorName: string): void => {
    const timing = liveTiming(requestId)
    if (timing) timing.actorName = actorName
  }

  const setRunPhase = (requestId: number, phase: LocalRunTiming['phase']): void => {
    const timing = liveTiming(requestId)
    if (timing) timing.phase = phase
  }

  // Marks the run the entry shows, owned or still probed, as stopping. The stop is
  // kept by the server's run id, so the same run followed again (after a client
  // fallback, or a page load) still shows as stopping; a newer run does not.
  const setRunStopping = (conversationId: string, on: boolean): void => {
    const timing = runTiming(conversationId)
    const live = timing && timing.finishedAt === undefined ? timing : undefined
    if (live) live.stopping = on || undefined
    // An ended run's timing still shows its duration: the run stopped is the feed's.
    const runId = live?.serverRunId ?? activities.value[conversationId]?.active_run?.run_id
    if (on && runId) stoppedRuns.set(conversationId, runId)
    if (!on) stoppedRuns.delete(conversationId)
  }

  // The stream names the run it follows: one the user stopped shows as stopping.
  const bindRunId = (requestId: number, runId: string): void => {
    const timing = liveTiming(requestId)
    if (!timing) return
    timing.serverRunId = runId
    if (timing.conversationId && stoppedRuns.get(timing.conversationId) === runId)
      timing.stopping = true
  }

  const setRunReconnecting = (requestId: number, on: boolean): void => {
    const timing = liveTiming(requestId)
    if (timing) timing.reconnecting = on || undefined
  }

  const holdReplay = (conversationId: string): symbol => {
    const token = Symbol('replayHold')
    entryRun(conversationId).hold = token
    return token
  }
  const releaseReplay = (token: symbol | undefined): void => {
    if (!token) return
    for (const [id, run] of runs) {
      if (run.hold !== token) continue
      run.hold = undefined
      delete heldQueued.value[id]
    }
  }
  const isReplayHeld = (conversationId: string | null): boolean =>
    !!conversationId && !!runs.get(conversationId)?.hold

  // An ephemeral entry (local_*) promoted to its server id mid-stream keeps its
  // whole run record, so the stop button stays attached.
  const renameStreamingConversation = (fromId: string, toId: string): void => {
    if (fromId === toId) return
    if (fromId in instructionsHashes.value) {
      const hash = instructionsHashes.value[fromId]
      setInstructionsHash(fromId, undefined)
      if (hash && !(toId in instructionsHashes.value)) setInstructionsHash(toId, hash)
    }
    const run = runs.get(fromId)
    if (!run) return
    runs.delete(fromId)
    run.version++
    if (run.timing) run.timing.conversationId = toId
    runs.set(toId, run)
  }

  const completeStreamingRequest = (requestId: number): void => {
    const id = ownerOf(requestId)
    if (!id) return
    finishLocalRun(id)
    entryRun(id).stream = undefined
  }

  const streamRequestId = (conversationId: string): number | undefined =>
    runs.get(conversationId)?.stream?.requestId
  // Aborts one stream, if it is still some entry's.
  const abortRequest = (requestId: number): void => {
    const id = ownerOf(requestId)
    if (id) abortStreamingRequest(id)
  }

  const abortStreamingRequest = (conversationId: string): void => {
    const stream = runs.get(conversationId)?.stream
    if (!stream) return
    finishLocalRun(conversationId)
    stream.controller.abort()
    entryRun(conversationId).stream = undefined
  }

  const setDraft = (conversationId: string, text: string): void => {
    if (text.trim()) {
      drafts.value = { ...drafts.value, [conversationId]: text }
    } else {
      clearDraft(conversationId)
    }
  }

  const clearDraft = (conversationId: string): void => {
    if (conversationId in drafts.value) {
      const { [conversationId]: _, ...rest } = drafts.value
      drafts.value = rest
    }
  }

  const reset = (): void => {
    for (const run of runs.values()) run.stream?.controller.abort()
    runs.clear()
    conversations.value = []
    activities.value = {}
    branchTreeIds.value = {}
    endedRuns.clear()
    stoppedRuns.clear()
    treeActivities.value = {}
    deletedConversationIds.clear()
    messages.value = {}
    instructionsHashes.value = {}
    activeConversationId.value = null
    isLoadingSessions.value = false
    isLoadingMessages.value = false
    isHydrated.value = false
    drafts.value = {}
    composerImageDrafts.clear()
    queuedInputs.value = {}
    heldQueued.value = {}
    composerRestores.value = {}
    inboxComposerDrafts.value = {}
    settledInbox.clear()
    inboxRevision.value++
    inboxErrors.value = {}
    inboxVersions.clear()
    inboxSnapshotRequests.clear()
    inboxGeneration.value++
    clearInboxRecovery()
    clearComposerDrafts()
    clearQuestionRecovery()
    continuationAnchors.value.clear()
  }

  return {
    activities,
    treeActivities,
    branchTreeIds,
    recordBranchTree,
    treeIdOf,
    deletedConversationIds,
    isUnbacked,
    removeConversation,
    applyActivities,
    applySnapshot,
    setEntryRead,
    endRun,
    treeVersions,
    forgetActivity,
    pinEntry,
    conversations,
    messages,
    instructionsHashes,
    setInstructionsHash,
    activeConversationId,
    isLoadingSessions,
    isLoadingMessages,
    getConversationStreamVersion,
    runTiming,
    isStreaming,
    streamingIds,
    isConversationStreaming,
    isConversationRunning,
    streamSignal,
    isReplayHeld,
    drafts,
    composerImageDrafts,
    queuedInputs,
    composerRestores,
    addQueuedInput,
    findQueuedInput,
    removeQueuedInput,
    handOffQueuedInput,
    shownQueuedInputs,
    takeQueuedByInboxId,
    settledInbox,
    settleInbox,
    inboxErrors,
    inboxComposerDrafts,
    saveInboxComposerDraft,
    clearInboxComposerDraft,
    flushInboxRecovery,
    inboxVersions,
    inboxSnapshotRequests,
    inboxGeneration,
    touchInbox,
    restoreToComposer,
    takeComposerRestores,
    continuationAnchors,
    hydrate,
    setConversations,
    setConversationMessages,
    setActiveConversation,
    setLoadingSessions,
    setLoadingMessages,
    holdReplay,
    releaseReplay,
    setRunStartedAt,
    setRunActorName,
    setRunPhase,
    setRunStopping,
    bindRunId,
    setRunReconnecting,
    renameStreamingConversation,
    beginStreamingRequest,
    adoptStreamingRequest,
    beginRunProbe,
    endRunProbe,
    completeStreamingRequest,
    abortStreamingRequest,
    streamRequestId,
    abortRequest,
    setDraft,
    clearDraft,
    reset,
  }
})
