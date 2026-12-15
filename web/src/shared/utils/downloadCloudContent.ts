import { chatApiClient, getRuntimeApiUrl } from '@/shared/api/base'
import { normalizeApiError } from '@/shared/api/errors'
import { openOnHost, saveOnHost } from '@/shared/api/hostUiApi'
import { hostUi } from '@/shared/services/hostUi'
import { triggerBlobDownload } from './saveImage'

export async function downloadCloudContent(
  id: string,
  name: string,
  sign: () => Promise<string | undefined>
): Promise<void> {
  const host = hostUi.available
  const path = `/api/cloud-space/files/${encodeURIComponent(id)}/content?download=1`
  // Only an external browser needs a signed URL. It cannot use the app session.
  if (host) {
    try {
      const signed = await sign()
      if (signed) {
        const url = new URL(signed, window.location.href)
        if (/^https?:$/.test(url.protocol) && !url.username && !url.password) {
          await openOnHost(url.href)
          return
        }
      }
    } catch (error) {
      const { kind, status } = normalizeApiError(error)
      if (kind === 'abort') return
      if (kind === 'unauthorized' || kind === 'forbidden' || status === 404) throw error
    }
  }

  // Native browser downloads carry session cookies but no client-supplied header.
  const { common, get } = chatApiClient.defaults.headers
  const requiresHeader = Object.keys({ ...common, ...get }).some(
    (key) => key.toLowerCase() === 'authorization'
  )
  if (host || requiresHeader) {
    const { data } = await chatApiClient.get<Blob>(path, { responseType: 'blob' })
    if (host) await saveOnHost(name, data)
    else triggerBlobDownload(data, name)
    return
  }
  // A signed link's transfer failure is invisible to the page. Hand off the
  // authenticated stream directly and leave progress and errors to the browser.
  const anchor = document.createElement('a')
  anchor.href = getRuntimeApiUrl(path)
  anchor.download = name
  anchor.rel = 'noopener noreferrer'
  document.body.append(anchor)
  try {
    anchor.click()
  } finally {
    anchor.remove()
  }
}
