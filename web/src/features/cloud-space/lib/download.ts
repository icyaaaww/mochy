import { downloadCloudContent } from '@/shared/utils/downloadCloudContent'
import { getCloudFileDownloadUrl } from '../api/cloudSpaceApi'

export const downloadCloudFile = (id: string, name: string): Promise<void> =>
  downloadCloudContent(id, name, async () => {
    const { url, expires_in, mode } = await getCloudFileDownloadUrl(id)
    if (!url || expires_in <= 0) return undefined
    return { url, mode, expiresIn: expires_in }
  })
