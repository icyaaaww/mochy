export interface CloudFile {
  id: string
  name: string
  path: string
  is_dir: boolean
  size: number
  content_type: string
  created_at: string
  preview_kind?: string
  previewable?: boolean
}

export interface CloudFileListResponse {
  files: CloudFile[]
  total: number
  limit: number
  offset: number
  current_path: string
}

export interface DownloadUrlResponse {
  url: string
  expires_in: number
}

export interface UploadPlanFile {
  rel: string
  size: number
  md5?: string
  content_type?: string
}

export type UploadPlanStatus = 'upload' | 'unchanged' | 'rejected'

export interface UploadPlanEntry {
  rel: string
  status: UploadPlanStatus
  s3_key?: string
  upload_url?: string
  content_type?: string
  error?: string
}

export interface UploadPlanResponse {
  files: UploadPlanEntry[]
  expires_in: number
}
