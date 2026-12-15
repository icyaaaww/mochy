import { computed, inject, provide, reactive, watch, type InjectionKey } from 'vue'
import { normalizeApiError } from '@/shared/api/errors'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import type { ResolvedAttachment } from '@/features/chat/wire'
import { parseImageItem } from '@/features/chat/mappers/displayMetadata'

type Entry = string | null | undefined
type Resolved = Record<string, ResolvedAttachment>
export const IMAGE_BATCH_MS = 24

interface Preview {
  item?: MessageImageItem
  pending?: Promise<Resolved>
  content?: Promise<Blob | undefined>
  loadingContent?: boolean
  proxy?: { url: string; blob: Blob; original: string }
  // A fresh history URL for this ref stays independent of earlier failures.
  sources: Map<string, Source>
}

interface Source {
  revision: number
  retryAfter: number
  replacement?: MessageImageItem
  renewed?: boolean
}

export function createSessionImageRefresh(
  branchOf: (id: Entry) => string | undefined,
  resolve: (branch: string, refs: readonly string[]) => Promise<Resolved>,
  refreshSessionImages: (id: Entry) => Promise<void>,
  read?: (branch: string, ref: string, signal: AbortSignal) => Promise<Blob>
) {
  // Only the branch identity invalidates the cache. A new view of the same
  // branch keeps its previews, and a late response only touches the old map.
  const visible = computed(() => branchOf(undefined))
  const path = computed(() => ({
    branch: visible.value,
    controller: new AbortController(),
    previews: reactive(new Map<string, Preview>()),
    batches: new Map<string, { refs: string[]; request: Promise<Resolved> }>(),
  }))
  watch(
    path,
    ({ controller, previews }, _, cleanup) =>
      cleanup(() => {
        controller.abort()
        for (const entry of previews.values()) if (entry.proxy) URL.revokeObjectURL(entry.proxy.url)
      }),
    { immediate: true, flush: 'sync' }
  )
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
              next.renewed = true
            } else sources.set(image.src, { revision: 0, retryAfter: Infinity, renewed: true })
          }
        } finally {
          if (owner) entry.pending = undefined
        }
      })
    )
    return result
  }

  // Keep even a failed read until a new renewal. Multiple renderings share one
  // response and one object URL. A newer history link is still tried directly.
  async function fallback(id: Entry, ref: string, src: string) {
    const branch = branchOf(id)
    const entry = preview(id, ref)
    const source = entry?.sources.get(src)
    if (!read || !branch || !entry || !source || entry.pending) return
    if (source.replacement && source.replacement.src !== src) return
    const { signal } = path.value.controller
    entry.loadingContent = true
    try {
      entry.content ??= read(branch, ref, signal).catch(() => undefined)
      const blob = await entry.content
      if (
        !blob ||
        signal.aborted ||
        source.retryAfter !== Infinity ||
        entry.sources.get(src) !== source
      )
        return
      entry.proxy ??= { url: URL.createObjectURL(blob), blob, original: src }
      const { url } = entry.proxy
      for (const [address, attempt] of entry.sources) {
        if (address === src || attempt.replacement?.src === src)
          attempt.replacement = { src: url, ref }
      }
    } finally {
      entry.loadingContent = false
    }
  }

  async function renew(id: Entry, ref: string, src: string, manual = false) {
    const current = preview(id, ref)
    if (manual && current?.proxy?.url === src) {
      // The response itself failed to decode. Forget it for every copy before
      // retrying so even an unchanged signature can lead to a new read.
      const { url, original } = current.proxy
      URL.revokeObjectURL(url)
      current.proxy = undefined
      for (const source of current.sources.values()) {
        if (source.replacement?.src === url) source.replacement = { src: original, ref }
      }
      src = original
    }
    const attempt = current?.sources.get(src)
    if (!manual && attempt && Date.now() < attempt.retryAfter) {
      if (attempt.renewed && attempt.retryAfter === Infinity) await fallback(id, ref, src)
      return
    }
    const owner = path.value
    if (current && !current.loadingContent && !current.proxy) current.content = undefined
    try {
      await resolveAttachments(id, [ref], src, manual)
    } catch (error) {
      const { kind, status } = normalizeApiError(error)
      if (kind === 'abort' || kind === 'forbidden' || kind === 'unauthorized' || status === 404)
        return
      console.warn('[chat] renewing attachment failed')
    }
    if (owner !== path.value || owner.controller.signal.aborted) return
    const source = preview(id, ref)?.sources.get(src)
    if (!source || source.replacement) return
    // A manual retry still remounts the original when signing failed.
    if (manual && src) {
      source.revision++
      source.renewed = true
    } else await fallback(id, ref, src)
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
