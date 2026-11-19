import { reactive, ref } from 'vue'
import { useCloudSpaceStore } from '../stores/cloudSpaceStore'
import { requestUploadPlan, UPLOAD_PLAN_BATCH } from '../api/cloudSpaceApi'
import type { UploadPlanEntry, UploadPlanFile } from '../types'
import type { UploadItem } from '../lib/collectFiles'
import { md5Hex } from '../lib/hashFile'
import { runPool } from '../lib/pool'
import { uploadToPresignedUrl, uploadViaBackendProxy } from '@/shared/api/fileUploadApi'

/** Parallel direct-to-storage PUTs; browsers cap ~6 connections per host. */
export const UPLOAD_CONCURRENCY = 6
const HASH_CONCURRENCY = 4

export interface UploadProgress {
  total: number
  uploaded: number
  skipped: number
  failed: number
}

// The proxy fallback sanitizes names; only use it when that is a no-op so a
// failed direct upload never lands under a different key.
const PROXY_SAFE_SEGMENT = /^[A-Za-z0-9-][A-Za-z0-9._-]*[A-Za-z0-9-]$|^[A-Za-z0-9-]$/
const proxySafe = (rel: string) => rel.split('/').every((seg) => PROXY_SAFE_SEGMENT.test(seg))

const splitRel = (rel: string) => {
  const i = rel.lastIndexOf('/')
  return i < 0 ? { dir: '', name: rel } : { dir: rel.slice(0, i), name: rel.slice(i + 1) }
}

const joinPath = (...parts: string[]) => parts.filter(Boolean).join('/')

/**
 * Uploads a set of files (optionally a whole folder tree) into the current
 * cloud directory. Files are hashed locally, diffed against storage in
 * batches via upload-plan, and PUT straight to storage in parallel; the
 * listing reloads once at the end.
 */
export function useFolderUpload(reload: () => Promise<void>) {
  const store = useCloudSpaceStore()
  const isUploading = ref(false)
  const progress = reactive<UploadProgress>({ total: 0, uploaded: 0, skipped: 0, failed: 0 })

  const fallbackUpload = async (base: string, item: UploadItem) => {
    // The proxy sanitizes the directory too, so check the full destination.
    if (!proxySafe(joinPath(base, item.rel))) throw new Error(`direct upload failed: ${item.rel}`)
    const { dir, name } = splitRel(item.rel)
    await uploadViaBackendProxy(item.file, joinPath(base, dir) || undefined, name)
  }

  const putOne = async (base: string, item: UploadItem, entry: UploadPlanEntry) => {
    const ct = entry.content_type || 'application/octet-stream'
    try {
      await uploadToPresignedUrl(entry.upload_url as string, item.file, ct)
    } catch {
      try {
        await uploadToPresignedUrl(entry.upload_url as string, item.file, ct)
      } catch {
        await fallbackUpload(base, item)
      }
    }
  }

  const hashBatch = async (batch: UploadItem[]): Promise<UploadPlanFile[]> => {
    const files: UploadPlanFile[] = batch.map((item) => ({
      rel: item.rel,
      size: item.file.size,
      content_type: item.file.type || undefined,
    }))
    await runPool(batch, HASH_CONCURRENCY, async (item, i) => {
      // An unreadable hash just means "always upload".
      ;(files[i] as UploadPlanFile).md5 = await md5Hex(item.file)
    })
    return files
  }

  const uploadBatch = async (base: string, batch: UploadItem[]) => {
    const files = await hashBatch(batch)
    let entries: UploadPlanEntry[]
    try {
      entries = (await requestUploadPlan(base, files)).files
    } catch {
      // Backend without upload-plan: per-file legacy path.
      await runPool(batch, UPLOAD_CONCURRENCY, async (item) => {
        try {
          await fallbackUpload(base, item)
          progress.uploaded++
        } catch {
          progress.failed++
        }
      })
      return
    }
    const pending: Array<{ item: UploadItem; entry: UploadPlanEntry }> = []
    entries.forEach((entry, i) => {
      if (entry.status === 'unchanged') progress.skipped++
      else if (entry.status === 'upload' && entry.upload_url)
        pending.push({ item: batch[i] as UploadItem, entry })
      else progress.failed++
    })
    await runPool(pending, UPLOAD_CONCURRENCY, async ({ item, entry }) => {
      try {
        await putOne(base, item, entry)
        progress.uploaded++
      } catch {
        progress.failed++
      }
    })
  }

  const uploadItems = async (items: UploadItem[]): Promise<UploadProgress> => {
    if (!items.length || isUploading.value) return { ...progress }
    isUploading.value = true
    Object.assign(progress, { total: items.length, uploaded: 0, skipped: 0, failed: 0 })
    const base = store.currentPath
    try {
      for (let i = 0; i < items.length; i += UPLOAD_PLAN_BATCH) {
        await uploadBatch(base, items.slice(i, i + UPLOAD_PLAN_BATCH))
      }
    } finally {
      isUploading.value = false
      if (progress.uploaded > 0) {
        store.page = 1
        await reload().catch(() => undefined)
      }
    }
    return { ...progress }
  }

  return { isUploading, progress, uploadItems }
}
