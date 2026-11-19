import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { isApiClientError, normalizeApiError } from '@/shared/api/errors'
import {
  confirmPair as apiConfirmPair,
  confirmPairByToken,
  fetchMachines,
  fetchPairPreview,
  fetchPairPreviewByToken,
  fetchSessionMachine,
  isValidPairCode,
  putSessionMachine,
  normalizePairCode,
  renameMachine,
  revokeMachine,
} from '../api/machineApi'
import type { PairPreview, UserMachine } from '../types'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'

// Per-conversation mount. `synced` is what the backend last knew; `selected` is
// what the chip shows. A persisted conversation writes a change through PUT at
// once. A local_* conversation has no server thread yet, so its first run
// carries machineId while the two differ (omitted = keep the server's mount).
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

const mountErrorMessage = (error: unknown): string =>
  normalizeApiError(error).status === 403
    ? '无权在本会话使用该设备'
    : actionErrorMessage(error, '挂载失败')

export const useMachineStore = defineStore('machines', () => {
  const machines = ref<UserMachine[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')

  const pairPreview = ref<PairPreview | null>(null)
  // Set when the preview came from a link; confirm then sends it instead of the code.
  const pairToken = ref('')
  const pairError = ref('')
  const pairBusy = ref(false)
  const pairViaLink = computed(() => !!pairToken.value)

  const mounts = ref<Record<string, MountState>>({})
  const mountErrors = ref<Record<string, string>>({})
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

  const load = async () => {
    loading.value = true
    try {
      machines.value = await fetchMachines()
      error.value = ''
    } catch (e) {
      error.value = actionErrorMessage(e, '设备列表加载失败')
    } finally {
      loading.value = false
      loaded.value = true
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

  // Local-only selection, for a conversation the server does not know yet.
  const selectMount = (conversationId: string, machineId: string) => {
    bump(conversationId)
    const synced = mounts.value[conversationId]?.synced ?? ''
    mounts.value[conversationId] = { selected: machineId, synced }
  }

  // machineId for the next run: undefined when unchanged since last load/send.
  const pendingMount = (conversationId: string): string | undefined => {
    const state = mounts.value[conversationId]
    if (!state || state.selected === state.synced) return undefined
    return state.selected
  }

  // Mount ("" = unmount) a persisted conversation now and show what the server
  // returned. On failure the chip falls back to the last known mount.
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
    if (conversationId && !isEphemeralConversationId(conversationId)) void loadMount(conversationId)
  }

  // A choice from a mount control: a saved conversation mounts now, a new one on send.
  const chooseMount = async (conversationId: string, machineId: string): Promise<void> => {
    if (isEphemeralConversationId(conversationId)) return selectMount(conversationId, machineId)
    await commitMount(conversationId, machineId)
  }

  // The backend accepted a run carrying `machineId`.
  const markMountSynced = (conversationId: string, machineId: string) => {
    const selected = mounts.value[conversationId]?.selected ?? machineId
    mounts.value[conversationId] = { selected, synced: machineId }
  }

  // The server changed the mount during a run (e.g. the user approved an
  // agent's request). It is already stored, so it becomes the synced value and
  // any read in flight is stale. A local_* choice not sent yet still wins.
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

  // A local_* conversation was promoted to its backend thread id.
  const moveMount = (fromId: string, toId: string) => {
    const state = mounts.value[fromId]
    if (!state || fromId === toId) return
    bump(toId)
    mounts.value[toId] = state
    delete mounts.value[fromId]
  }

  return {
    machines,
    onlineMachines,
    loading,
    loaded,
    error,
    pairPreview,
    pairViaLink,
    pairError,
    pairBusy,
    mounts,
    mountErrors,
    load,
    rename,
    revoke,
    resetPair,
    previewPair,
    previewPairLink,
    confirmPair,
    mountOf,
    showMount,
    chooseMount,
    mountError,
    loadMount,
    selectMount,
    pendingMount,
    commitMount,
    markMountSynced,
    applyServerMount,
    moveMount,
  }
})

// Mount callbacks for the chat run loop. Chat never imports this feature: the
// application shell passes these to registerMachineMountHooks.
export const createMachineMountHooks = () => ({
  pendingMount: (id: string) => useMachineStore().pendingMount(id),
  markSynced: (id: string, machineId: string) => useMachineStore().markMountSynced(id, machineId),
  applyServerMount: (id: string, machineId: string) =>
    useMachineStore().applyServerMount(id, machineId),
  moveMount: (fromId: string, toId: string) => useMachineStore().moveMount(fromId, toId),
})
