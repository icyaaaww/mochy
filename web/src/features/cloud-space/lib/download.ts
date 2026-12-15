import { downloadCloudContent } from '@/shared/utils/downloadCloudContent'
import { getCloudFileDownloadUrl } from '../api/cloudSpaceApi'

export const downloadCloudFile = (id: string, name: string): Promise<void> =>
  downloadCloudContent(id, name, async () => {
    const { url, expires_in } = await getCloudFileDownloadUrl(id)
    return expires_in > 0 ? url : undefined
  })
