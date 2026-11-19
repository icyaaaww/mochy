export type PreviewSource = 'cloud-space' | 'container'

export type PreviewKind = 'text' | 'markdown' | 'image' | 'pdf' | 'unsupported'

export interface PreviewFile {
  source: PreviewSource
  id: string
  containerId?: string
  name: string
  path: string
  size: number
  contentType: string
  previewKind: PreviewKind
  previewable: boolean
}

export interface PreviewChunk {
  bytes: Uint8Array<ArrayBuffer>
  contentType: string
  start: number
  end: number
  total: number
}

export interface PreviewErrorBody {
  error?: string
  message?: string
}
