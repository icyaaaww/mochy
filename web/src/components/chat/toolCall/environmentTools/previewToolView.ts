import { getNumberField, getStringField, isPlainObject } from '../toolCallFormat'

export interface FriendlyPreviewView {
  kind: 'preview'
  displayName: '创建预览' | '打开预览' | '查看预览' | '关闭预览'
  previews?: FriendlyPreviewView[]
  closedId?: string
  previewId: string
  title: string
  port: number
  initialPath: string
  expiresAt: string
  hasResult: boolean
}

const PREVIEW_TOOL_NAMES = new Set(['preview', 'create_preview', 'createpreview', 'create-preview'])

export function isPreviewToolName(name: string): boolean {
  return PREVIEW_TOOL_NAMES.has(name.trim().replace(/\s+/g, '').toLowerCase())
}

function normalizeExpiresAt(value: unknown): string {
  if (typeof value === 'string') return value.trim()
  if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
    // Support both unix seconds and unix milliseconds.
    const ms = value > 1e12 ? value : value * 1000
    return new Date(ms).toISOString()
  }
  return ''
}

export function buildPreviewToolView(
  toolName: string,
  parsedArgs: unknown,
  parsedResult: unknown,
  settled = false
): FriendlyPreviewView | null {
  if (!isPreviewToolName(toolName)) return null
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const rawResult = isPlainObject(parsedResult) ? parsedResult : null
  const result = rawResult && isPlainObject(rawResult.preview) ? rawResult.preview : rawResult

  const action = getStringField(args, ['action'])
  if (action === 'list' || action === 'close') {
    const list = action === 'list'
    const items = result?.previews
    const id = result ? getStringField(result, ['preview_id']).trim() : ''
    const hasResult = list ? Array.isArray(items) : !!id && typeof result?.closed === 'boolean'
    if (settled && !hasResult) return null
    const previews = Array.isArray(items)
      ? items.flatMap((item) => {
          const card = buildPreviewToolView('Preview', { action: 'open' }, item, true)
          return card ? [card] : []
        })
      : []
    return {
      kind: 'preview',
      displayName: list ? '查看预览' : '关闭预览',
      previewId: '',
      title: hasResult
        ? list
          ? `${previews.length} 个有效预览`
          : result?.closed
            ? '已关闭'
            : '已失效'
        : '',
      port: 0,
      initialPath: '',
      expiresAt: '',
      hasResult,
      ...(list ? { previews } : { closedId: hasResult ? id : '' }),
    }
  }

  const previewId = result ? getStringField(result, ['preview_id', 'id']).trim() : ''
  const port = (result ? getNumberField(result, ['port']) : 0) || getNumberField(args, ['port'])
  const initialPath =
    (result ? getStringField(result, ['initial_path', 'path']).trim() : '') ||
    getStringField(args, ['initial_path', 'path']).trim() ||
    '/'
  const title =
    (result ? getStringField(result, ['title']).trim() : '') ||
    getStringField(args, ['title']).trim()
  const expiresAt = result ? normalizeExpiresAt(result.expires_at ?? result.expiresAt) : ''
  const hasResult = Boolean(previewId)

  if (settled && !hasResult) return null

  return {
    kind: 'preview',
    displayName: action === 'open' ? '打开预览' : '创建预览',
    previewId,
    title,
    port,
    initialPath,
    expiresAt,
    hasResult,
  }
}
