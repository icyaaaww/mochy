import { computed, onScopeDispose, ref } from 'vue'
import { defineStore } from 'pinia'
import { isApiClientError, normalizeApiError } from '@/shared/api/errors'
import {
  confirmPair as apiConfirmPair,
  confirmPairByToken,
  fetchDefaultMachine,
  fetchHostMachine,
  fetchMachines,
  fetchPairPreview,
  fetchPairPreviewByToken,
  fetchSessionMachine,
  isValidPairCode,
  putDefaultMachine,
  putSessionMachine,
  normalizePairCode,
  renameMachine,
  revokeMachine,
} from '../api/machineApi'
import type { PairPreview, UserMachine } from '../types'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'
import { onAccountReset } from '@/shared/lib/accountReset'

// Per-conversation mount. `synced` is what the backend last knew; `selected` is
// what the chip shows. A persisted conversation writes a change through PUT at
// once; a run carries machineId while the two differ (omitted = keep the server's
// mount), as one sent while that PUT is out does. A new conversation shows the
// owner's default machine instead (useConversationMount), which its first run
// carries (pendingMount's isNew).
interface MountState {
  selected: string
  synced: string
}

const pairErrorMessage = (error: unknown, viaLink = false): string => {
  const e = normalizeApiError(error)
  if (e.status === 404 && viaLink)
    return '确认链接已失效（已使用或已过期），请在电脑上重新运行 mochy'
  if (e.status === 404) return '配对码无效或已过期，请在电脑上重新运行 mochy'
  if (e.status === 429) return '尝试过于频繁，请稍后再试'
  return e.message || '请求失败，请重试'
}

const actionErrorMessage = (error: unknown, fallback: string): string =>
  isApiClientError(error) && error.message ? `${fallback}：${error.message}` : fallback

const payloadErrorCode = (error: unknown): string => {
  const cause = normalizeApiError(error).cause
  if (!cause || typeof cause !== 'object') return ''
  const code = (cause as { error?: unknown }).error
  return typeof code === 'string' ? code : ''
}

const mountErrorMessage = (error: unknown): string => {
  const normalized = normalizeApiError(error)
  if (normalized.status === 403 || normalized.status === 404) {
    return '无权在本会话使用该设备'
  }
  if (normalized.status === 409 && payloadErrorCode(error) === 'machine_revoked') {
    return '该设备已撤销，无法使用'
  }
  return actionErrorMessage(error, '挂载失败')
}

export const useMachineStore = defineStore('machines', () => {
  const machines = ref<UserMachine[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  // Whether other computers can pair here, and this server's own host as
  // the devices page shows it, read-only; null until the server says (a
  // failed read says nothing). A failed read keeps its own message, so
  // the device list cannot clear it while pairing stays unknown.
  const pairing = ref<boolean | null>(null)
  const host = ref<UserMachine | null>(null)
  const hostError = ref('')

  const pairPreview = ref<PairPreview | null>(null)
  // Set when the preview came from a link; confirm then sends it instead of the code.
  const pairToken = ref('')
  const pairError = ref('')
  const pairBusy = ref(false)
  const pairViaLink = computed(() => !!pairToken.value)

  const mounts = ref<Record<string, MountState>>({})
  const mountErrors = ref<Record<string, string>>({})
  // The owner's default machine, which a new conversation shows and mounts,
  // and this server's own host, which the device list leaves out.
  const defaultMount = ref<MountState>({ selected: '', synced: '' })
  const defaultMachineId = computed(() => defaultMount.value.selected)
  const defaultError = ref('')
  const hostId = ref('')
  // A sandbox runs on this server: the one place to work without a machine;
  // null until read.
  const sandbox = ref<boolean | null>(null)
  let defaultLoaded = false
  let defaultLoadPromise: Promise<void> | null = null
  let defaultVersion = 0
  // Bumped by every change to a conversation's mount. A response that started
  // under an older version is stale and dropped.
  const mountVersions = new Map<string, number>()
  const bump = (id: string) => {
    const next = (mountVersions.get(id) ?? 0) + 1
    mountVersions.set(id, next)
    return next
  }
  const isLatest = (id: string, version: number) => mountVersions.get(id) === version

  const onlineMachines = computed(() => machines.value.filter((m) => m.online))

  let accountVersion = 0
  const load = async () => {
    const version = accountVersion
    loading.value = true
    try {
      const data = await fetchMachines()
      if (version !== accountVersion) return
      machines.value = data
      error.value = ''
    } catch (e) {
      if (version === accountVersion) error.value = actionErrorMessage(e, '设备列表加载失败')
    } finally {
      if (version === accountVersion) {
        loading.value = false
        loaded.value = true
      }
    }
  }

  let hostVersion = 0
  const loadHost = async () => {
    const version = ++hostVersion
    try {
      const here = await fetchHostMachine()
      if (version !== hostVersion) return
      pairing.value = here.pairing
      host.value = here.host
      hostError.value = ''
    } catch (e) {
      if (version !== hostVersion) return
      hostError.value = actionErrorMessage(e, '本机信息加载失败')
    }
  }

  const rename = async (id: string, name: string): Promise<boolean> => {
    const trimmed = name.trim()
    if (!trimmed) return false
    try {
      const updated = await renameMachine(id, trimmed)
      machines.value = machines.value.map((m) => (m.id === id ? { ...m, ...updated } : m))
      error.value = ''
      return true
    } catch (e) {
      error.value = actionErrorMessage(e, '重命名失败')
      return false
    }
  }

  const revoke = async (id: string): Promise<boolean> => {
    try {
      await revokeMachine(id)
      machines.value = machines.value.filter((m) => m.id !== id)
      error.value = ''
      // A revoked default no longer counts; the server says what does now.
      void loadDefault()
      return true
    } catch (e) {
      error.value = actionErrorMessage(e, '撤销失败')
      return false
    }
  }

  const resetPair = () => {
    pairPreview.value = null
    pairToken.value = ''
    pairError.value = ''
    pairBusy.value = false
  }

  // Opened from the link mochy put in the browser. The CLI does not ask
  // again after a link confirmation, so this preview is the only check.
  const previewPairLink = async (token: string): Promise<boolean> => {
    resetPair()
    pairBusy.value = true
    try {
      pairPreview.value = await fetchPairPreviewByToken(token)
      pairToken.value = token
      return true
    } catch (e) {
      pairError.value = pairErrorMessage(e, true)
      return false
    } finally {
      pairBusy.value = false
    }
  }

  const previewPair = async (code: string): Promise<boolean> => {
    pairToken.value = ''
    if (!isValidPairCode(code)) {
      pairError.value = '配对码格式应为 XXXX-XXXX'
      return false
    }
    pairBusy.value = true
    pairError.value = ''
    try {
      pairPreview.value = await fetchPairPreview(normalizePairCode(code))
      return true
    } catch (e) {
      pairPreview.value = null
      pairError.value = pairErrorMessage(e)
      return false
    } finally {
      pairBusy.value = false
    }
  }

  const confirmPair = async (name: string): Promise<boolean> => {
    const preview = pairPreview.value
    if (!preview) return false
    pairBusy.value = true
    pairError.value = ''
    const label = name.trim() || preview.hostname
    try {
      if (pairToken.value) await confirmPairByToken(pairToken.value, label)
      else await apiConfirmPair(preview.code, label)
      return true
    } catch (e) {
      pairError.value = pairErrorMessage(e, !!pairToken.value)
      return false
    } finally {
      pairBusy.value = false
    }
  }

  // --- conversation mounts ---

  const mountOf = (conversationId: string | null | undefined): string =>
    (conversationId && mounts.value[conversationId]?.selected) || ''

  const mountError = (conversationId: string | null | undefined): string =>
    (conversationId && mountErrors.value[conversationId]) || ''

  const setMountError = (id: string, message: string) => {
    if (message) mountErrors.value[id] = message
    else delete mountErrors.value[id]
  }

  // Read the server-side mount for a persisted conversation. Any change made
  // while the read was in flight is newer, so the response is then dropped.
  const loadMount = async (threadId: string) => {
    const version = bump(threadId)
    try {
      const machineId = await fetchSessionMachine(threadId)
      if (!isLatest(threadId, version)) return
      mounts.value[threadId] = { selected: machineId, synced: machineId }
      setMountError(threadId, '')
    } catch (e) {
      if (!isLatest(threadId, version)) return
      setMountError(threadId, actionErrorMessage(e, '挂载状态读取失败'))
    }
  }

  // machineId for the next run: undefined when unchanged since last load/send.
  // A new conversation (isNew) carries the owner's default, so it starts
  // with that machine mounted.
  const pendingMount = (conversationId: string, isNew = false): string | undefined => {
    if (isNew) return defaultMount.value.selected || undefined
    const state = mounts.value[conversationId]
    if (!state || state.selected === state.synced) return undefined
    return state.selected
  }

  // A choice from a mount control: mount ("" = unmount) a persisted conversation now and
  // show what the server returned. On failure the chip falls back to the last known mount.
  const commitMount = async (conversationId: string, machineId: string): Promise<boolean> => {
    const version = bump(conversationId)
    const synced = mounts.value[conversationId]?.synced ?? ''
    mounts.value[conversationId] = { selected: machineId, synced }
    setMountError(conversationId, '')
    try {
      const current = await putSessionMachine(conversationId, machineId)
      if (isLatest(conversationId, version))
        mounts.value[conversationId] = { selected: current, synced: current }
      return true
    } catch (e) {
      if (isLatest(conversationId, version)) {
        const last = mounts.value[conversationId]?.synced ?? ''
        mounts.value[conversationId] = { selected: last, synced: last }
        setMountError(conversationId, mountErrorMessage(e))
      }
      return false
    }
  }

  // What a control showing a conversation's mount reads: the devices, once, and the
  // server's mount when the server knows the conversation.
  const showMount = (conversationId: string | null | undefined) => {
    if (!loaded.value) void load()
    if (!defaultLoaded) void loadDefault()
    if (conversationId && !isEphemeralConversationId(conversationId)) void loadMount(conversationId)
  }

  // The backend accepted a run carrying `machineId`.
  const markMountSynced = (conversationId: string, machineId: string) => {
    const selected = mounts.value[conversationId]?.selected ?? machineId
    mounts.value[conversationId] = { selected, synced: machineId }
  }

  // The server changed the mount during a run (e.g. the user approved an
  // agent's request). It is already stored, so it becomes the synced value and
  // any read in flight is stale. A choice not sent yet still wins.
  const applyServerMount = (conversationId: string, machineId: string) => {
    bump(conversationId)
    const current = mounts.value[conversationId]
    const pending = current && current.selected !== current.synced
    mounts.value[conversationId] = {
      selected: pending ? current.selected : machineId,
      synced: machineId,
    }
    setMountError(conversationId, '')
  }

  // --- the owner's default machine ---

  const loadDefault = async () => {
    const version = ++defaultVersion
    defaultLoaded = true
    const run = (async () => {
      try {
        const { machineId, hostId: host, sandbox: hasSandbox } = await fetchDefaultMachine()
        if (version !== defaultVersion) return
        defaultMount.value = { selected: machineId, synced: machineId }
        hostId.value = host
        sandbox.value = hasSandbox
        defaultError.value = ''
      } catch (e) {
        if (version === defaultVersion)
          defaultError.value = actionErrorMessage(e, '默认电脑读取失败')
      } finally {
        if (version === defaultVersion) defaultLoadPromise = null
      }
    })()
    defaultLoadPromise = run
    return run
  }

  const ensureDefaultLoaded = (): Promise<void> | undefined => {
    if (defaultLoadPromise) return defaultLoadPromise
    if (!defaultLoaded) return loadDefault()
    return undefined
  }

  // Sets the owner's default machine ("" = none) now; on failure the choice
  // falls back to the last known default.
  const chooseDefault = async (machineId: string): Promise<void> => {
    const version = ++defaultVersion
    defaultLoaded = true
    defaultLoadPromise = null
    defaultMount.value = { selected: machineId, synced: defaultMount.value.synced }
    defaultError.value = ''
    try {
      const current = await putDefaultMachine(machineId)
      if (version === defaultVersion) defaultMount.value = { selected: current, synced: current }
    } catch (e) {
      if (version !== defaultVersion) return
      const last = defaultMount.value.synced
      defaultMount.value = { selected: last, synced: last }
      defaultError.value = mountErrorMessage(e)
    }
  }

  // Whether a conversation has a choice of where it works: two or more of
  // this server's own host, the paired devices and, where a sandbox runs, no
  // machine. With one place only there is nothing to choose or to show, so
  // until both are read nothing shows.
  const choosesMount = computed(
    () =>
      loaded.value &&
      sandbox.value !== null &&
      (hostId.value ? 1 : 0) + machines.value.length + (sandbox.value ? 1 : 0) >= 2
  )

  // What a mount control shows for a machine id: a paired device, or this
  // server's own host.
  const machineView = (id: string): { name: string; online: boolean } | undefined => {
    if (id && id === hostId.value) return { name: '本机', online: true }
    const m = machines.value.find((m) => m.id === id)
    return m && { name: m.name || m.hostname, online: m.online }
  }

  // Another account's computers, mounts and default never show to the next one; this
  // server's own host and sandbox are the same for everyone and stay.
  const reset = () => {
    accountVersion++
    machines.value = []
    loading.value = false
    for (const id of mountVersions.keys()) bump(id)
    loaded.value = false
    error.value = ''
    resetPair()
    mounts.value = {}
    mountErrors.value = {}
    defaultVersion++
    defaultLoaded = false
    defaultLoadPromise = null
    defaultMount.value = { selected: '', synced: '' }
    defaultError.value = ''
  }
  onScopeDispose(onAccountReset(reset), true)

  return {
    machines,
    onlineMachines,
    loading,
    loaded,
    error,
    pairing,
    host,
    hostError,
    loadHost,
    pairPreview,
    pairViaLink,
    pairError,
    pairBusy,
    mounts,
    mountErrors,
    defaultMachineId,
    defaultError,
    hostId,
    sandbox,
    choosesMount,
    load,
    rename,
    revoke,
    resetPair,
    previewPair,
    previewPairLink,
    confirmPair,
    mountOf,
    showMount,
    mountError,
    loadMount,
    pendingMount,
    commitMount,
    markMountSynced,
    applyServerMount,
    loadDefault,
    ensureDefaultLoaded,
    chooseDefault,
    machineView,
  }
})

// Mount callbacks for the chat run loop. Chat never imports this feature: the
// application shell passes these to registerMachineMountHooks.
export const createMachineMountHooks = () => ({
  ensureDefaultLoaded: () => useMachineStore().ensureDefaultLoaded(),
  pendingMount: (id: string, isNew?: boolean) => useMachineStore().pendingMount(id, isNew),
  markSynced: (id: string, machineId: string) => useMachineStore().markMountSynced(id, machineId),
  applyServerMount: (id: string, machineId: string) =>
    useMachineStore().applyServerMount(id, machineId),
})
