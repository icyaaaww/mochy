export type PreviewSource = 'cloud-space' | 'container' | 'attachment'

export type PreviewKind = 'text' | 'markdown' | 'image' | 'pdf' | 'unsupported'

export interface PreviewFile {
  source: PreviewSource
  id: string
  containerId?: string
  branchId?: string
  ref?: string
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

export type PdfPreviewResult =
  | { kind: 'blob'; blob: Blob }
  | { kind: 'stream'; total: number; url: string }
