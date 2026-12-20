import { chatApiClient } from '@/shared/api/base'
import { normalizeApiError } from '@/shared/api/errors'
import { requestWithPolicy } from '@/shared/api/request'

export type BranchFileSource = 'uploaded' | 'delivered' | 'referenced' | (string & {})

export interface BranchFileItem {
  id: string
  file_id?: string
  ref?: string
  name: string
  path?: string
  mime?: string
  content_type?: string
  size: number
  source: BranchFileSource
  node_id?: string
  deleted?: boolean
  created_at?: string
}

export interface BranchFilesResponse {
  files: BranchFileItem[]
}

// Lists files visible to a conversation branch: uploaded (Uploads/), delivered, and referenced space files.
export const fetchBranchFiles = async (
  branchId: string,
  signal?: AbortSignal
): Promise<BranchFileItem[]> => {
  try {
    return await requestWithPolicy(
      async (requestSignal) => {
        const response = await chatApiClient.get<BranchFilesResponse>(
          `/api/branches/${encodeURIComponent(branchId)}/files`,
          { signal: requestSignal }
        )
        return Array.isArray(response.data?.files) ? response.data.files : []
      },
      { retryCount: 1, timeoutMs: 10000 },
      signal
    )
  } catch (error) {
    const status = normalizeApiError(error).status
    if (status === 404 || status === 405) return []
    throw error
  }
}

export const fetchAttachmentBlob = (branch: string, ref: string, signal?: AbortSignal) =>
  requestWithPolicy(
    async (requestSignal) => {
      const { data } = await chatApiClient.get<Blob>(
        `/api/branches/${encodeURIComponent(branch)}/attachments/content?ref=${encodeURIComponent(ref)}`,
        { signal: requestSignal, responseType: 'blob' }
      )
      return data
    },
    { retryCount: 0, timeoutMs: 60_000 },
    signal
  )
