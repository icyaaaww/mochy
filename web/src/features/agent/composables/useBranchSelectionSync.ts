import { ref, watch } from 'vue'
import { isApiClientError } from '@/shared/api/errors'
import type { NativeAgentSelection, WireAgentSelection } from '@/shared/types'
import {
  getBranchAgentSelection,
  putBranchAgentSelection,
  type BranchSelectionResponse,
} from '../api/branchSelectionApi'
import { branchSkills, type BranchSkills } from '../branchSkills'
import { useAgentStore } from '../stores/agentStore'

export interface BranchSelectionSyncDeps {
  getSessionVersion: () => number
  isTouched: () => boolean
  isReady: () => boolean
  readSettings: () => NativeAgentSelection
  readInactiveSkills: () => BranchSkills | undefined
  applyServerWire: (wire: WireAgentSelection) => void
  onLegacyFallback: () => void
  onError?: (message: string) => void
}

export interface BindBranchOptions {
  /** Set false when transitioning an active unsaved draft to its newly created server branch. */
  hydrate?: boolean
}

function formatSyncError(err: unknown): string {
  if (isApiClientError(err) && err.status === 409) {
    return '会话配置已在其他设备更新，已同步最新配置'
  }
  if (isApiClientError(err) && err.message) return err.message
  return err instanceof Error && err.message ? err.message : '会话配置保存失败，已恢复上次配置'
}

/**
 * Coordinates per-branch declarative agent selection persistence:
 * - Hydrates from `GET /api/branches/{id}/agent-selection` guarded by sessionVersion & touched.
 * - Waits for in-flight hydration before issuing the first PUT and coalesces rapid edits.
 * - On 409 conflict or save error, reloads authoritative server state, rolls back UI, and notifies caller.
 * - Reacts to multi-device `agent.branch_selection:<branch>` SSE hints while suppressing self-echoes.
 */
export function useBranchSelectionSync(deps: BranchSelectionSyncDeps) {
  const store = useAgentStore()
  const branchId = ref<string | undefined>(undefined)

  let branchVersion = 0
  let inFlight = false
  let pendingWrite = false
  let flushScheduled = false
  let hydrating = false
  let hydratedBranch: string | undefined
  let lastServerWire: WireAgentSelection | undefined

  function isCurrent(targetBranch: string, sessionVer: number) {
    return branchId.value === targetBranch && deps.getSessionVersion() === sessionVer
  }

  function resetState() {
    branchId.value = undefined
    branchVersion = 0
    inFlight = false
    pendingWrite = false
    flushScheduled = false
    hydrating = false
    hydratedBranch = undefined
    lastServerWire = undefined
  }

  function applyResponse(res: BranchSelectionResponse, forceApply: boolean): boolean {
    if (!forceApply && res.version < branchVersion) return false
    branchVersion = res.version
    if (res.selection) {
      lastServerWire = res.selection
      if (forceApply || !deps.isTouched()) {
        deps.applyServerWire(res.selection)
        return true
      }
      return false
    }
    lastServerWire = undefined
    if (res.from === 'legacy' && (forceApply || !deps.isTouched())) {
      deps.onLegacyFallback()
    }
    return false
  }

  async function hydrate(targetBranch: string, sessionVer: number): Promise<void> {
    hydrating = true
    try {
      const res = await getBranchAgentSelection(targetBranch)
      if (!isCurrent(targetBranch, sessionVer)) return
      hydratedBranch = targetBranch
      applyResponse(res, false)
    } catch {
      if (!isCurrent(targetBranch, sessionVer)) return
      if (!deps.isTouched()) deps.onLegacyFallback()
    } finally {
      if (isCurrent(targetBranch, sessionVer)) {
        hydrating = false
        if (pendingWrite) {
          queueFlush(targetBranch, sessionVer)
        }
      }
    }
  }

  async function reloadAfterError(targetBranch: string, sessionVer: number, err: unknown) {
    try {
      const latest = await getBranchAgentSelection(targetBranch)
      if (!isCurrent(targetBranch, sessionVer)) return
      applyResponse(latest, true)
    } catch {
      if (!isCurrent(targetBranch, sessionVer)) return
      if (lastServerWire) deps.applyServerWire(lastServerWire)
    }
    deps.onError?.(formatSyncError(err))
  }

  async function flushSaves(targetBranch: string, sessionVer: number) {
    if (inFlight || hydrating) return
    inFlight = true
    try {
      while (pendingWrite) {
        pendingWrite = false
        if (!isCurrent(targetBranch, sessionVer)) return
        const selection = deps.readSettings()
        const inactive = deps.readInactiveSkills()
        const cache = branchSkills(targetBranch)
        try {
          const saved = await putBranchAgentSelection(targetBranch, selection, branchVersion)
          cache.write(saved.version, inactive)
          if (!isCurrent(targetBranch, sessionVer)) return
          branchVersion = saved.version
          if (saved.selection) lastServerWire = saved.selection
        } catch (err) {
          if (!isCurrent(targetBranch, sessionVer)) return
          pendingWrite = false
          await reloadAfterError(targetBranch, sessionVer, err)
          return
        }
      }
    } finally {
      if (isCurrent(targetBranch, sessionVer)) inFlight = false
    }
  }

  function queueFlush(targetBranch: string, sessionVer: number) {
    if (inFlight || hydrating || flushScheduled) return
    flushScheduled = true
    queueMicrotask(() => {
      flushScheduled = false
      if (!isCurrent(targetBranch, sessionVer)) return
      if (pendingWrite) void flushSaves(targetBranch, sessionVer)
    })
  }

  function scheduleSave() {
    const target = branchId.value
    if (!target || !deps.isReady()) return
    pendingWrite = true
    if (!hydrating) queueFlush(target, deps.getSessionVersion())
  }

  function bind(nextBranchId: string | undefined, opts: BindBranchOptions = {}) {
    if (!nextBranchId) {
      resetState()
      return
    }
    const shouldHydrate = opts.hydrate !== false
    const sameBranch = branchId.value === nextBranchId
    if (sameBranch && (!shouldHydrate || hydratedBranch === nextBranchId || hydrating)) {
      return
    }
    if (!sameBranch) {
      resetState()
      branchId.value = nextBranchId
    }
    if (shouldHydrate) {
      void hydrate(nextBranchId, deps.getSessionVersion())
    } else {
      hydratedBranch = nextBranchId
    }
  }

  async function handleRemoteHint(targetBranch: string) {
    if (branchId.value !== targetBranch || hydrating || inFlight || pendingWrite) return
    const sessionVer = deps.getSessionVersion()
    try {
      const res = await getBranchAgentSelection(targetBranch)
      if (!isCurrent(targetBranch, sessionVer) || hydrating || inFlight || pendingWrite) {
        return
      }
      // Self-echo suppression: only apply updates strictly newer than what we already hold.
      if (res.version <= branchVersion) return
      applyResponse(res, true)
    } catch {
      // Transient GET failure on a hint is non-fatal; next hint or edit will reconcile.
    }
  }

  watch(
    () => {
      const id = branchId.value
      return [id, id ? (store.branchSelectionHintSeq[id] ?? 0) : 0] as const
    },
    ([id, seq], [prevId, prevSeq]) => {
      if (id && id === prevId && seq > (prevSeq ?? 0)) {
        void handleRemoteHint(id)
      }
    }
  )

  watch(
    () => store.branchSelectionWildcardSeq,
    (seq, prev) => {
      if (seq > (prev ?? 0) && branchId.value) {
        void handleRemoteHint(branchId.value)
      }
    }
  )

  return {
    branchId,
    bind,
    reset: resetState,
    scheduleSave,
    isBound: () => !!branchId.value,
    inactiveSkills: () =>
      branchId.value ? branchSkills(branchId.value).read(branchVersion) : undefined,
  }
}
