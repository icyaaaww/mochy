import { chatApiClient, getRuntimeApiUrl } from '@/shared/api/base'
import { normalizeApiError } from '@/shared/api/errors'
import { openOnHost, saveOnHost } from '@/shared/api/hostUiApi'
import { hostUi } from '@/shared/services/hostUi'
import { triggerBlobDownload } from './saveImage'
import { isDirectSignedTarget, parseSafeHttpUrl, type SignedTransferTarget } from './signedUrl'

const triggerAnchorDownload = (href: string, name: string) => {
  const anchor = document.createElement('a')
  anchor.href = href
  anchor.download = name
  anchor.rel = 'noopener noreferrer'
  document.body.append(anchor)
  try {
    anchor.click()
  } finally {
    anchor.remove()
  }
}

export async function downloadCloudContent(
  id: string,
  name: string,
  sign: () => Promise<SignedTransferTarget | undefined>
): Promise<void> {
  const host = hostUi.available
  const path = `/api/cloud-space/files/${encodeURIComponent(id)}/content?download=1`

  try {
    const target = await sign()
    if (target?.url && (target.expiresIn === undefined || target.expiresIn > 0)) {
      const parsed = parseSafeHttpUrl(target.url)
      if (parsed) {
        if (host) {
          await openOnHost(parsed.href)
          return
        }
        if (isDirectSignedTarget(target, parsed)) {
          triggerAnchorDownload(parsed.href, name)
          return
        }
      }
    }
  } catch (error) {
    const { kind, status } = normalizeApiError(error)
    if (kind === 'abort') return
    if (kind === 'unauthorized' || kind === 'forbidden' || status === 404 || status === 410) {
      throw error
    }
  }

  // Fallback to authenticated API content stream when direct signing is unavailable or proxy-only.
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
  triggerAnchorDownload(getRuntimeApiUrl(path), name)
}
