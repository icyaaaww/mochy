import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createHttpStatusError } from '@/shared/api/errors'
import type { UserMachine } from '../types'

const api = vi.hoisted(() => ({
  fetchMachines: vi.fn(),
  renameMachine: vi.fn(),
  revokeMachine: vi.fn(),
  fetchPairPreview: vi.fn(),
  confirmPair: vi.fn(),
  fetchPairPreviewByToken: vi.fn(),
  confirmPairByToken: vi.fn(),
  fetchSessionMachine: vi.fn(),
  putSessionMachine: vi.fn(),
}))

vi.mock('../api/machineApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../api/machineApi')>()),
  ...api,
}))

import { createMachineMountHooks, useMachineStore } from './machineStore'

const machine = (overrides: Partial<UserMachine> = {}): UserMachine => ({
  id: 'm-1',
  name: 'Laptop',
  os: 'darwin',
  arch: 'arm64',
  hostname: 'mbp',
  fingerprint: 'SHA256:abc',
  client_version: '0.1.0',
  online: true,
  created_at: '2026-09-01T00:00:00Z',
  last_seen_at: null,
  ...overrides,
})

const preview = {
  code: 'ABCD-EFGH',
  hostname: 'mbp',
  os: 'darwin',
  arch: 'arm64',
  fingerprint: 'SHA256:abc',
  client_version: '0.1.0',
  expires_at: '2026-09-30T00:10:00Z',
}

describe('useMachineStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  describe('device list', () => {
    it('loads machines and derives online ones', async () => {
      api.fetchMachines.mockResolvedValue([machine(), machine({ id: 'm-2', online: false })])
      const store = useMachineStore()
      await store.load()
      expect(store.machines).toHaveLength(2)
      expect(store.onlineMachines.map((m) => m.id)).toEqual(['m-1'])
      expect(store.loaded).toBe(true)
      expect(store.error).toBe('')
    })

    it('surfaces a load failure and keeps the previous list', async () => {
      const store = useMachineStore()
      store.machines = [machine()]
      api.fetchMachines.mockRejectedValue(new Error('down'))
      await store.load()
      expect(store.error).toContain('设备列表加载失败')
      expect(store.machines).toHaveLength(1)
      expect(store.loading).toBe(false)
    })

    it('renames in place with a trimmed name', async () => {
      const store = useMachineStore()
      store.machines = [machine()]
      api.renameMachine.mockResolvedValue(machine({ name: 'Work' }))
      await expect(store.rename('m-1', '  Work ')).resolves.toBe(true)
      expect(api.renameMachine).toHaveBeenCalledWith('m-1', 'Work')
      expect(store.machines[0]?.name).toBe('Work')
    })

    it('rejects a blank rename without calling the API', async () => {
      const store = useMachineStore()
      await expect(store.rename('m-1', '   ')).resolves.toBe(false)
      expect(api.renameMachine).not.toHaveBeenCalled()
    })

    it('reports a rename failure', async () => {
      const store = useMachineStore()
      store.machines = [machine()]
      api.renameMachine.mockRejectedValue(createHttpStatusError(500, 'err'))
      await expect(store.rename('m-1', 'x')).resolves.toBe(false)
      expect(store.error).toContain('重命名失败')
      expect(store.machines[0]?.name).toBe('Laptop')
    })

    it('removes a revoked machine; keeps it on failure', async () => {
      const store = useMachineStore()
      store.machines = [machine(), machine({ id: 'm-2' })]
      api.revokeMachine.mockResolvedValueOnce(undefined)
      await expect(store.revoke('m-1')).resolves.toBe(true)
      expect(store.machines.map((m) => m.id)).toEqual(['m-2'])

      api.revokeMachine.mockRejectedValueOnce(createHttpStatusError(403, 'no'))
      await expect(store.revoke('m-2')).resolves.toBe(false)
      expect(store.machines).toHaveLength(1)
      expect(store.error).toContain('撤销失败')
    })
  })

  describe('pairing', () => {
    it('rejects malformed codes locally', async () => {
      const store = useMachineStore()
      await expect(store.previewPair('abc')).resolves.toBe(false)
      expect(store.pairError).toContain('XXXX-XXXX')
      expect(api.fetchPairPreview).not.toHaveBeenCalled()
    })

    it('previews with the normalized code', async () => {
      api.fetchPairPreview.mockResolvedValue(preview)
      const store = useMachineStore()
      await expect(store.previewPair('abcdefgh')).resolves.toBe(true)
      expect(api.fetchPairPreview).toHaveBeenCalledWith('ABCD-EFGH')
      expect(store.pairPreview).toEqual(preview)
      expect(store.pairBusy).toBe(false)
    })

    it('maps 404 to an expired-code message', async () => {
      api.fetchPairPreview.mockRejectedValue(createHttpStatusError(404, 'Not Found'))
      const store = useMachineStore()
      await expect(store.previewPair('ABCD-EFGH')).resolves.toBe(false)
      expect(store.pairError).toContain('无效或已过期')
      expect(store.pairPreview).toBeNull()
    })

    it('maps 429 to a rate-limit message', async () => {
      api.fetchPairPreview.mockRejectedValue(createHttpStatusError(429, 'Too Many'))
      const store = useMachineStore()
      await store.previewPair('ABCD-EFGH')
      expect(store.pairError).toContain('过于频繁')
    })

    it('confirms with the given name, falling back to the hostname', async () => {
      api.fetchPairPreview.mockResolvedValue(preview)
      api.confirmPair.mockResolvedValue({ status: 'confirmed' })
      const store = useMachineStore()
      await store.previewPair('ABCD-EFGH')
      await expect(store.confirmPair(' Home ')).resolves.toBe(true)
      expect(api.confirmPair).toHaveBeenLastCalledWith('ABCD-EFGH', 'Home')
      await store.confirmPair('')
      expect(api.confirmPair).toHaveBeenLastCalledWith('ABCD-EFGH', 'mbp')
    })

    it('does not confirm without a preview, and reports confirm errors', async () => {
      const store = useMachineStore()
      await expect(store.confirmPair('x')).resolves.toBe(false)
      expect(api.confirmPair).not.toHaveBeenCalled()

      api.fetchPairPreview.mockResolvedValue(preview)
      api.confirmPair.mockRejectedValue(createHttpStatusError(404, 'gone'))
      await store.previewPair('ABCD-EFGH')
      await expect(store.confirmPair('x')).resolves.toBe(false)
      expect(store.pairError).toContain('无效或已过期')
    })

    it('resetPair clears preview and error', async () => {
      const store = useMachineStore()
      await store.previewPair('bad')
      store.resetPair()
      expect(store.pairError).toBe('')
      expect(store.pairPreview).toBeNull()
    })

    it('previews and confirms a link by its token, never by the code', async () => {
      api.fetchPairPreviewByToken.mockResolvedValue(preview)
      api.confirmPairByToken.mockResolvedValue({ status: 'confirmed' })
      const store = useMachineStore()
      await expect(store.previewPairLink('tok')).resolves.toBe(true)
      expect(api.fetchPairPreviewByToken).toHaveBeenCalledWith('tok')
      expect(store.pairViaLink).toBe(true)
      await expect(store.confirmPair('')).resolves.toBe(true)
      expect(api.confirmPairByToken).toHaveBeenCalledWith('tok', 'mbp')
      expect(api.confirmPair).not.toHaveBeenCalled()
    })

    it('maps a used or expired link to its own message', async () => {
      api.fetchPairPreviewByToken.mockRejectedValue(createHttpStatusError(404, 'nf'))
      const store = useMachineStore()
      await expect(store.previewPairLink('tok')).resolves.toBe(false)
      expect(store.pairError).toContain('确认链接已失效')
      expect(store.pairViaLink).toBe(false)

      api.fetchPairPreviewByToken.mockResolvedValue(preview)
      api.confirmPairByToken.mockRejectedValue(createHttpStatusError(404, 'nf'))
      await store.previewPairLink('tok')
      await expect(store.confirmPair('x')).resolves.toBe(false)
      expect(store.pairError).toContain('确认链接已失效')
    })

    it('forgets the token once the user types a code or resets', async () => {
      api.fetchPairPreviewByToken.mockResolvedValue(preview)
      api.fetchPairPreview.mockResolvedValue(preview)
      api.confirmPair.mockResolvedValue({ status: 'confirmed' })
      const store = useMachineStore()
      await store.previewPairLink('tok')
      store.resetPair()
      expect(store.pairViaLink).toBe(false)

      await store.previewPairLink('tok')
      await store.previewPair('ABCD-EFGH')
      expect(store.pairViaLink).toBe(false)
      await store.confirmPair('')
      expect(api.confirmPair).toHaveBeenCalledWith('ABCD-EFGH', 'mbp')
      expect(api.confirmPairByToken).not.toHaveBeenCalled()
    })
  })

  describe('conversation mount', () => {
    it('has nothing pending for an untouched conversation', () => {
      const store = useMachineStore()
      expect(store.mountOf('c1')).toBe('')
      expect(store.pendingMount('c1')).toBeUndefined()
    })

    it('reads the server mount without marking it pending', async () => {
      api.fetchSessionMachine.mockResolvedValue('m-1')
      const store = useMachineStore()
      await store.loadMount('t1')
      expect(store.mountOf('t1')).toBe('m-1')
      expect(store.pendingMount('t1')).toBeUndefined()
    })

    it('marks a changed selection pending: id to mount, "" to unmount', async () => {
      api.fetchSessionMachine.mockResolvedValue('m-1')
      const store = useMachineStore()
      await store.loadMount('t1')
      store.selectMount('t1', '')
      expect(store.pendingMount('t1')).toBe('')
      store.selectMount('t1', 'm-2')
      expect(store.pendingMount('t1')).toBe('m-2')
      store.selectMount('t1', 'm-1')
      expect(store.pendingMount('t1')).toBeUndefined()
    })

    it('marks a run-accepted mount as synced', () => {
      const store = useMachineStore()
      store.selectMount('t1', 'm-1')
      store.markMountSynced('t1', 'm-1')
      expect(store.pendingMount('t1')).toBeUndefined()
      expect(store.mountOf('t1')).toBe('m-1')
    })

    it('does not let a late server read overwrite a pending local change', async () => {
      let resolve!: (v: string) => void
      api.fetchSessionMachine.mockReturnValue(new Promise((r) => (resolve = r)))
      const store = useMachineStore()
      const loading = store.loadMount('t1')
      store.selectMount('t1', 'm-2')
      resolve('m-1')
      await loading
      expect(store.mountOf('t1')).toBe('m-2')
    })

    it('shows a failed mount read as an error and keeps the last mount', async () => {
      api.fetchSessionMachine.mockResolvedValueOnce('m-1')
      const store = useMachineStore()
      await store.loadMount('t1')
      api.fetchSessionMachine.mockRejectedValueOnce(createHttpStatusError(500, 'boom'))
      await store.loadMount('t1')
      expect(store.mountOf('t1')).toBe('m-1')
      expect(store.mountError('t1')).toContain('挂载状态读取失败')
    })

    it('clears the read error on the next successful read', async () => {
      api.fetchSessionMachine.mockRejectedValueOnce(createHttpStatusError(500, 'boom'))
      const store = useMachineStore()
      await store.loadMount('t1')
      expect(store.mountError('t1')).not.toBe('')
      api.fetchSessionMachine.mockResolvedValueOnce('m-2')
      await store.loadMount('t1')
      expect(store.mountError('t1')).toBe('')
      expect(store.mountOf('t1')).toBe('m-2')
    })

    describe('stale reads (epoch guard)', () => {
      const deferred = <T>() => {
        let resolve!: (v: T) => void
        let reject!: (e: unknown) => void
        const promise = new Promise<T>((res, rej) => {
          resolve = res
          reject = rej
        })
        return { promise, resolve, reject }
      }

      it('drops a read that finishes after a newer read', async () => {
        const first = deferred<string>()
        const second = deferred<string>()
        api.fetchSessionMachine
          .mockReturnValueOnce(first.promise)
          .mockReturnValueOnce(second.promise)
        const store = useMachineStore()
        const a = store.loadMount('t1')
        const b = store.loadMount('t1')
        second.resolve('m-2')
        await b
        first.resolve('m-1')
        await a
        expect(store.mountOf('t1')).toBe('m-2')
      })

      it('drops a read that finishes after a commit', async () => {
        const read = deferred<string>()
        api.fetchSessionMachine.mockReturnValueOnce(read.promise)
        api.putSessionMachine.mockResolvedValueOnce('m-2')
        const store = useMachineStore()
        const loading = store.loadMount('t1')
        await store.commitMount('t1', 'm-2')
        read.resolve('m-1')
        await loading
        expect(store.mountOf('t1')).toBe('m-2')
        expect(store.pendingMount('t1')).toBeUndefined()
      })

      it('drops a read that finishes after a server mount event', async () => {
        const read = deferred<string>()
        api.fetchSessionMachine.mockReturnValueOnce(read.promise)
        const store = useMachineStore()
        const loading = store.loadMount('t1')
        store.applyServerMount('t1', 'm-3')
        read.resolve('')
        await loading
        expect(store.mountOf('t1')).toBe('m-3')
      })

      it('drops a stale read failure instead of showing an error', async () => {
        const read = deferred<string>()
        api.fetchSessionMachine.mockReturnValueOnce(read.promise)
        const store = useMachineStore()
        const loading = store.loadMount('t1')
        store.applyServerMount('t1', 'm-1')
        read.reject(createHttpStatusError(500, 'boom'))
        await loading
        expect(store.mountError('t1')).toBe('')
        expect(store.mountOf('t1')).toBe('m-1')
      })

      it('keeps conversations independent', async () => {
        const read = deferred<string>()
        api.fetchSessionMachine.mockReturnValueOnce(read.promise)
        const store = useMachineStore()
        const loading = store.loadMount('t1')
        store.applyServerMount('t2', 'm-9')
        read.resolve('m-1')
        await loading
        expect(store.mountOf('t1')).toBe('m-1')
      })
    })

    describe('commitMount', () => {
      it('PUTs the choice and shows the machine the server returned', async () => {
        api.putSessionMachine.mockResolvedValueOnce('m-server')
        const store = useMachineStore()
        await expect(store.commitMount('t1', 'm-1')).resolves.toBe(true)
        expect(api.putSessionMachine).toHaveBeenCalledWith('t1', 'm-1')
        expect(store.mountOf('t1')).toBe('m-server')
        expect(store.pendingMount('t1')).toBeUndefined()
        expect(store.mountError('t1')).toBe('')
      })

      it('unmounts with an empty id', async () => {
        api.fetchSessionMachine.mockResolvedValueOnce('m-1')
        api.putSessionMachine.mockResolvedValueOnce('')
        const store = useMachineStore()
        await store.loadMount('t1')
        await expect(store.commitMount('t1', '')).resolves.toBe(true)
        expect(api.putSessionMachine).toHaveBeenCalledWith('t1', '')
        expect(store.mountOf('t1')).toBe('')
      })

      it('shows the choice optimistically while the PUT is in flight', async () => {
        let resolve!: (v: string) => void
        api.putSessionMachine.mockReturnValueOnce(new Promise((r) => (resolve = r)))
        const store = useMachineStore()
        const committing = store.commitMount('t1', 'm-1')
        expect(store.mountOf('t1')).toBe('m-1')
        resolve('m-1')
        await committing
      })

      it('reverts and explains a 403', async () => {
        api.fetchSessionMachine.mockResolvedValueOnce('m-1')
        api.putSessionMachine.mockRejectedValueOnce(createHttpStatusError(403, 'Forbidden'))
        const store = useMachineStore()
        await store.loadMount('t1')
        await expect(store.commitMount('t1', 'm-2')).resolves.toBe(false)
        expect(store.mountOf('t1')).toBe('m-1')
        expect(store.mountError('t1')).toBe('无权在本会话使用该设备')
      })

      it('reverts and reports other failures', async () => {
        api.putSessionMachine.mockRejectedValueOnce(createHttpStatusError(500, 'boom'))
        const store = useMachineStore()
        await expect(store.commitMount('t1', 'm-2')).resolves.toBe(false)
        expect(store.mountOf('t1')).toBe('')
        expect(store.mountError('t1')).toContain('挂载失败')
      })

      it('clears a previous error when a new commit starts', async () => {
        api.putSessionMachine.mockRejectedValueOnce(createHttpStatusError(500, 'boom'))
        const store = useMachineStore()
        await store.commitMount('t1', 'm-2')
        api.putSessionMachine.mockResolvedValueOnce('m-3')
        await store.commitMount('t1', 'm-3')
        expect(store.mountError('t1')).toBe('')
        expect(store.mountOf('t1')).toBe('m-3')
      })

      it('drops the result of an older PUT once a newer one started', async () => {
        let resolveFirst!: (v: string) => void
        api.putSessionMachine
          .mockReturnValueOnce(new Promise((r) => (resolveFirst = r)))
          .mockResolvedValueOnce('m-2')
        const store = useMachineStore()
        const first = store.commitMount('t1', 'm-1')
        await store.commitMount('t1', 'm-2')
        resolveFirst('m-1')
        await first
        expect(store.mountOf('t1')).toBe('m-2')
      })

      it('drops an older PUT failure once a newer one succeeded', async () => {
        let rejectFirst!: (e: unknown) => void
        api.putSessionMachine
          .mockReturnValueOnce(new Promise((_, rej) => (rejectFirst = rej)))
          .mockResolvedValueOnce('m-2')
        const store = useMachineStore()
        const first = store.commitMount('t1', 'm-1')
        await store.commitMount('t1', 'm-2')
        rejectFirst(createHttpStatusError(403, 'no'))
        await first
        expect(store.mountOf('t1')).toBe('m-2')
        expect(store.mountError('t1')).toBe('')
      })
    })

    it('takes a mount the server made during a run as synced', () => {
      const store = useMachineStore()
      store.applyServerMount('t1', 'm-1')
      expect(store.mountOf('t1')).toBe('m-1')
      expect(store.pendingMount('t1')).toBeUndefined()
      store.applyServerMount('t1', '')
      expect(store.mountOf('t1')).toBe('')
    })

    it('keeps an unsent local choice over a server mount', () => {
      const store = useMachineStore()
      store.selectMount('t1', 'm-2')
      store.applyServerMount('t1', 'm-1')
      expect(store.mountOf('t1')).toBe('m-2')
      expect(store.pendingMount('t1')).toBe('m-2')
    })

    it('moves state when a local conversation gets its thread id', () => {
      const store = useMachineStore()
      store.selectMount('local_1', 'm-1')
      store.moveMount('local_1', 't1')
      expect(store.mountOf('local_1')).toBe('')
      expect(store.pendingMount('t1')).toBe('m-1')
    })
  })

  describe('createMachineMountHooks', () => {
    it('delegates the chat run-loop callbacks to the store', () => {
      const hooks = createMachineMountHooks()
      const store = useMachineStore()
      store.selectMount('local_1', 'm-1')
      expect(hooks.pendingMount('local_1')).toBe('m-1')
      hooks.moveMount('local_1', 't1')
      expect(store.pendingMount('t1')).toBe('m-1')
      hooks.markSynced('t1', 'm-1')
      expect(store.pendingMount('t1')).toBeUndefined()
      hooks.applyServerMount('t1', 'm-2')
      expect(store.mountOf('t1')).toBe('m-2')
    })
  })

  describe('mount controls', () => {
    it('reads the devices once, and the mount only of a conversation the server knows', async () => {
      api.fetchMachines.mockResolvedValue([machine()])
      api.fetchSessionMachine.mockResolvedValue('m-1')
      const store = useMachineStore()
      store.showMount('t1')
      await vi.waitFor(() => expect(store.mountOf('t1')).toBe('m-1'))
      store.showMount('local_new')
      store.showMount(null)
      await vi.waitFor(() => expect(store.loaded).toBe(true))
      store.showMount('t1')
      expect(api.fetchMachines).toHaveBeenCalledTimes(1)
      expect(api.fetchSessionMachine.mock.calls.map((c) => c[0])).toEqual(['t1', 't1'])
    })

    it('mounts a saved conversation now and keeps a new one’s choice for its send', async () => {
      api.putSessionMachine.mockResolvedValue('m-1')
      const store = useMachineStore()
      await store.chooseMount('t1', 'm-1')
      expect(api.putSessionMachine).toHaveBeenCalledWith('t1', 'm-1')
      await store.chooseMount('local_new', 'm-1')
      expect(api.putSessionMachine).toHaveBeenCalledTimes(1)
      expect(store.mountOf('local_new')).toBe('m-1')
      expect(store.pendingMount('local_new')).toBe('m-1')
    })
  })
})
