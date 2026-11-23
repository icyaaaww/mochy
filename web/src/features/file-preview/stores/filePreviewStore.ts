import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  buildPreviewContentUrl,
  fetchCloudDownloadUrl,
  fetchPreviewBlob,
  fetchPreviewRange,
  PreviewApiError,
} from '../api/filePreviewApi'
import { decodePreviewText } from '../lib/decodeText'
import { hostUi } from '@/shared/services/hostUi'
import { openOnHost, saveOnHost } from '@/shared/api/hostUiApi'
import type { PreviewErrorBody, PreviewFile } from '../types'

export const TEXT_CHUNK_BYTES = 256 * 1024
export const MAX_TEXT_BYTES = 2 * 1024 * 1024
export const MAX_BINARY_PREVIEW_BYTES = 50 * 1024 * 1024

const appendBytes = (
  current: Uint8Array<ArrayBuffer>,
  next: Uint8Array<ArrayBuffer>
): Uint8Array<ArrayBuffer> => {
  const merged = new Uint8Array(current.byteLength + next.byteLength)
  merged.set(current)
  merged.set(next, current.byteLength)
  return merged
}

const extractError = (error: unknown): { code: string; message: string } => {
  if (error instanceof PreviewApiError) {
    return { code: error.code, message: error.detail }
  }
  const value = error as {
    message?: string
    cause?: unknown
    response?: { data?: PreviewErrorBody }
    payload?: PreviewErrorBody
  }
  if (value?.cause) {
    const cause = extractError(value.cause)
    if (cause.code !== 'preview_failed') return cause
  }
  const body = value?.response?.data ?? value?.payload
  const code = body?.error ?? value?.message ?? 'preview_failed'
  const messages: Record<string, string> = {
    invalid_path: 'The file path is invalid.',
    container_not_running: 'The container is not running.',
    file_not_found: 'The file no longer exists.',
    forbidden: 'You do not have permission to preview this file.',
    unsupported_file_node: 'Only regular files can be previewed.',
    unsupported_preview_type: 'This file type cannot be previewed yet.',
    unsupported_text_encoding: 'This text encoding is not supported.',
    preview_too_large: 'This file is too large to preview.',
    range_not_satisfiable: 'The requested file range is no longer available.',
  }
  return { code, message: body?.message || messages[code] || value?.message || 'Preview failed.' }
}

export const useFilePreviewStore = defineStore('filePreview', () => {
  const currentFile = ref<PreviewFile | null>(null)
  const isLoading = ref(false)
  const errorCode = ref('')
  const errorMessage = ref('')
  const bytes = ref<Uint8Array<ArrayBuffer>>(new Uint8Array())
  const text = ref('')
  const encoding = ref('')
  const loadedBytes = ref(0)
  const totalBytes = ref(0)
  const blobUrl = ref('')
  const contentUrl = ref('')
  const wrapText = ref(false)
  let controller: AbortController | null = null
  let requestVersion = 0

  const hasMore = computed(
    () =>
      !!currentFile.value &&
      (currentFile.value.previewKind === 'text' || currentFile.value.previewKind === 'markdown') &&
      loadedBytes.value < totalBytes.value &&
      loadedBytes.value < MAX_TEXT_BYTES
  )
  const isTruncated = computed(
    () => totalBytes.value > loadedBytes.value && loadedBytes.value >= MAX_TEXT_BYTES
  )

  const revokeBlobUrl = () => {
    if (blobUrl.value) URL.revokeObjectURL(blobUrl.value)
    blobUrl.value = ''
    contentUrl.value = ''
  }

  const resetContent = () => {
    controller?.abort()
    controller = null
    revokeBlobUrl()
    isLoading.value = false
    errorCode.value = ''
    errorMessage.value = ''
    bytes.value = new Uint8Array()
    text.value = ''
    encoding.value = ''
    loadedBytes.value = 0
    totalBytes.value = 0
  }

  const setError = (error: unknown) => {
    const normalized = extractError(error)
    errorCode.value = normalized.code
    errorMessage.value = normalized.message
  }

  const loadTextChunk = async () => {
    const file = currentFile.value
    if (!file || isLoading.value || loadedBytes.value >= MAX_TEXT_BYTES) return
    const version = requestVersion
    const start = loadedBytes.value
    const end = Math.min(start + TEXT_CHUNK_BYTES - 1, MAX_TEXT_BYTES - 1)
    controller = new AbortController()
    isLoading.value = true
    errorCode.value = ''
    errorMessage.value = ''
    try {
      const chunk = await fetchPreviewRange(file, start, end, controller.signal)
      if (version !== requestVersion || currentFile.value !== file) return
      const merged = appendBytes(bytes.value, chunk.bytes)
      const nextLoaded = merged.byteLength
      const allowTrailingPartial = nextLoaded < chunk.total && nextLoaded < MAX_TEXT_BYTES
      const decoded = decodePreviewText(merged, allowTrailingPartial)
      bytes.value = merged
      text.value = decoded.text
      encoding.value = decoded.encoding
      loadedBytes.value = nextLoaded
      totalBytes.value = chunk.total
    } catch (error) {
      if (version === requestVersion && !controller?.signal.aborted) setError(error)
    } finally {
      if (version === requestVersion) isLoading.value = false
    }
  }

  const loadBinary = async () => {
    const file = currentFile.value
    if (!file) return
    if (file.source === 'container' && file.size > MAX_BINARY_PREVIEW_BYTES) {
      setError(new Error('preview_too_large'))
      return
    }
    if (file.previewKind === 'pdf') {
      const version = requestVersion
      controller = new AbortController()
      isLoading.value = true
      try {
        const probe = await fetchPreviewRange(file, 0, 0, controller.signal)
        if (version !== requestVersion || currentFile.value !== file) return
        contentUrl.value = buildPreviewContentUrl(file)
        loadedBytes.value = Math.min(1, probe.total)
        totalBytes.value = probe.total
      } catch (error) {
        if (version === requestVersion && !controller.signal.aborted) setError(error)
      } finally {
        if (version === requestVersion) isLoading.value = false
      }
      return
    }
    const version = requestVersion
    controller = new AbortController()
    isLoading.value = true
    try {
      const blob = await fetchPreviewBlob(file, false, controller.signal)
      if (version !== requestVersion || currentFile.value !== file) return
      blobUrl.value = URL.createObjectURL(blob)
      loadedBytes.value = blob.size
      totalBytes.value = blob.size
    } catch (error) {
      if (version === requestVersion && !controller?.signal.aborted) setError(error)
    } finally {
      if (version === requestVersion) isLoading.value = false
    }
  }

  const loadCurrent = async () => {
    const file = currentFile.value
    if (!file || file.previewKind === 'unsupported' || !file.previewable) return
    if (file.previewKind === 'text' || file.previewKind === 'markdown') {
      if (file.size === 0) {
        text.value = ''
        encoding.value = 'utf-8'
        return
      }
      await loadTextChunk()
      return
    }
    await loadBinary()
  }

  const open = async (file: PreviewFile) => {
    requestVersion += 1
    resetContent()
    currentFile.value = file
    await loadCurrent()
  }

  const close = () => {
    requestVersion += 1
    resetContent()
    currentFile.value = null
  }

  const reload = async () => {
    if (!currentFile.value) return
    requestVersion += 1
    resetContent()
    await loadCurrent()
  }

  // Where the server's own host has a screen the page's window cannot save
  // a file itself: the host's browser fetches a cloud-space file by its
  // signed URL into the downloads folder, and the server keeps any other
  // file there.
  const download = async () => {
    const file = currentFile.value
    if (!file) return
    if (hostUi.available && file.source === 'cloud-space') {
      await openOnHost(await fetchCloudDownloadUrl(file))
      return
    }
    const blob = await fetchPreviewBlob(file, true)
    if (hostUi.available) {
      await saveOnHost(file.name, blob)
      return
    }
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = file.name
    document.body.appendChild(anchor)
    anchor.click()
    anchor.remove()
    setTimeout(() => URL.revokeObjectURL(url), 0)
  }

  return {
    currentFile,
    isLoading,
    errorCode,
    errorMessage,
    text,
    encoding,
    loadedBytes,
    totalBytes,
    blobUrl,
    contentUrl,
    wrapText,
    hasMore,
    isTruncated,
    open,
    close,
    reload,
    loadMore: loadTextChunk,
    download,
  }
})
