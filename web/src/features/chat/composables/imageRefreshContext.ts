import { computed, inject, provide, reactive, type InjectionKey } from 'vue'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import type { ResolvedAttachment } from '@/features/chat/wire'
import { parseImageItem } from '@/features/chat/mappers/displayMetadata'

type Entry = string | null | undefined
type Resolved = Record<string, ResolvedAttachment>
export const IMAGE_BATCH_MS = 24

interface Preview {
  item?: MessageImageItem
  pending?: Promise<Resolved>
  // A fresh history URL for this ref stays independent of earlier failures.
  sources: Map<string, { revision: number; retryAfter: number; replacement?: MessageImageItem }>
}

export function createSessionImageRefresh(
  branchOf: (id: Entry) => string | undefined,
  resolve: (branch: string, refs: readonly string[]) => Promise<Resolved>,
  refreshSessionImages: (id: Entry) => Promise<void>
) {
  // Only the branch identity invalidates the cache. A new view of the same
  // branch keeps its previews, and a late response only touches the old map.
  const visible = computed(() => branchOf(undefined))
  const path = computed(() => ({
    branch: visible.value,
    previews: reactive(new Map<string, Preview>()),
    batches: new Map<string, { refs: string[]; request: Promise<Resolved> }>(),
  }))
  const preview = (id: Entry, ref: string) => path.value.previews.get(`${branchOf(id)}:${ref}`)

  // Browser error events arrive in separate tasks. Manual retries can share
  // a microtask. The API adapter splits either batch at the server's limit.
  function enqueue(branch: string, ref: string, manual: boolean) {
    const { batches } = path.value
    let batch = batches.get(branch)
    if (!batch) {
      const refs: string[] = []
      const wait = manual
        ? Promise.resolve()
        : new Promise<void>((done) => setTimeout(done, IMAGE_BATCH_MS))
      const request = wait.then(() => {
        batches.delete(branch)
        return batches === path.value.batches ? resolve(branch, refs) : {}
      })
      batch = { refs, request }
      batches.set(branch, batch)
    }
    batch.refs.push(ref)
    return batch.request
  }

  async function resolveAttachments(
    id: Entry,
    refs: readonly string[],
    failed?: string,
    manual = false
  ): Promise<Resolved> {
    const branch = branchOf(id)
    if (!branch || !refs.length) return {}
    const { previews } = path.value
    const missing = refs.filter((ref) => !preview(id, ref)?.pending)
    const batch = failed === undefined && missing.length ? resolve(branch, missing) : undefined
    const result: Resolved = {}
    await Promise.all(
      refs.map(async (ref) => {
        const key = `${branch}:${ref}`
        let entry = previews.get(key)
        if (!entry) {
          entry = reactive<Preview>({ sources: new Map() })
          previews.set(key, entry)
        }
        const { sources } = entry
        if (failed !== undefined) {
          sources.set(failed, {
            revision: sources.get(failed)?.revision ?? 0,
            retryAfter: Infinity,
          })
        }
        const owner = !entry.pending
        entry.pending ??= batch ?? enqueue(branch, ref, manual)
        try {
          const data = (await entry.pending)[ref]
          if (data) result[ref] = data
          if (!owner) return
          const image = parseImageItem(data)
          if (image?.src) {
            entry.item = { ...image, ref }
            if (!sources.size) return
            // Publish a replacement only after success. Never substitute an old
            // cached URL for a newer one whose refresh returned nothing.
            for (const source of sources.values()) source.replacement = entry.item
            const next = sources.get(image.src)
            if (next) {
              next.revision++
              next.retryAfter = Infinity
            } else sources.set(image.src, { revision: 0, retryAfter: Infinity })
          }
        } finally {
          if (owner) entry.pending = undefined
        }
      })
    )
    return result
  }

  async function renew(id: Entry, ref: string, src: string, manual = false) {
    const current = preview(id, ref)
    const attempt = current?.sources.get(src)
    if (!manual && attempt && Date.now() < attempt.retryAfter) return
    try {
      await resolveAttachments(id, [ref], src, manual)
    } catch (error) {
      console.warn('[chat] renewing attachment failed', error)
    } finally {
      // If manual signing failed, retry the original in every failed rendering.
      const source = current?.sources.get(src)
      if (manual && source && !source.replacement) source.revision++
    }
  }

  return { branchOf, resolveAttachments, preview, renew, refreshSessionImages }
}

export type SessionImageRefreshHost = ReturnType<typeof createSessionImageRefresh>
export const SESSION_IMAGE_REFRESH_KEY: InjectionKey<SessionImageRefreshHost> =
  Symbol('session-image-refresh')
export function provideSessionImageRefresh(host: SessionImageRefreshHost): void {
  provide(SESSION_IMAGE_REFRESH_KEY, host)
}
export function injectSessionImageRefresh(): SessionImageRefreshHost | undefined {
  return inject(SESSION_IMAGE_REFRESH_KEY, undefined)
}
