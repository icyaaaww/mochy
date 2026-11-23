// The download URL is signed and needs no session, so where the server's own
// host has a screen its default browser fetches it into the downloads
// folder; elsewhere the page saves it itself.
import { openOnHost } from '@/shared/api/hostUiApi'
import { hostUi } from '@/shared/services/hostUi'
import { getCloudFileDownloadUrl } from '../api/cloudSpaceApi'

export const downloadCloudFile = async (id: string, name: string): Promise<void> => {
  const res = await getCloudFileDownloadUrl(id)
  if (hostUi.available) {
    await openOnHost(new URL(res.url, window.location.href).href)
    return
  }
  const a = document.createElement('a')
  a.href = res.url
  a.setAttribute('download', name)
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
}
