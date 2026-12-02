import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { useShareImageExport } from './useShareImageExport'

// The renderer loads on the first save. `loadFails` makes that load reject, as a chunk that
// cannot be fetched does.
const exporter = vi.hoisted(() => ({
  loadFails: false,
  render: vi.fn(),
  download: vi.fn(),
  copy: vi.fn(),
}))
vi.mock('./exportConversationImage', async (importOriginal) => {
  if (exporter.loadFails) throw new Error('Failed to fetch dynamically imported module')
  const actual = await importOriginal<typeof import('./exportConversationImage')>()
  return {
    ...actual,
    renderConversationImage: (...args: unknown[]) => exporter.render(...args),
    downloadConversationImage: (...args: unknown[]) => exporter.download(...args),
    copyConversationImage: (...args: unknown[]) => exporter.copy(...args),
  }
})

const blob = new Blob(['jpg'], { type: 'image/jpeg' })
const exportOf = () =>
  useShareImageExport({ area: ref(document.createElement('div')), selectedCount: () => 1 })

describe('useShareImageExport', () => {
  // First: nothing has loaded the renderer yet.
  it('fails like a render when the renderer cannot load', async () => {
    exporter.loadFails = true
    try {
      const share = exportOf()
      await share.download()
      expect(share.state.value).toBe('error')
      expect(share.errorMessage.value).toBe('生成 JPG 失败，请稍后重试')
      expect(share.exporting.value).toBe(false)
      expect(share.canExport.value).toBe(true)
      expect(exporter.download).not.toHaveBeenCalled()
    } finally {
      exporter.loadFails = false
    }
  })

  it('renders the selection and downloads it on the first save', async () => {
    exporter.render.mockResolvedValue({ ok: true, blob })
    exporter.download.mockResolvedValue({ ok: true, method: 'download' })
    const share = exportOf()
    await share.download()
    expect(exporter.render).toHaveBeenCalledTimes(1)
    expect(exporter.download).toHaveBeenCalledWith(blob, expect.stringMatching(/\.jpg$/))
    expect(share.state.value).toBe('downloaded')
    expect(share.exporting.value).toBe(false)
  })

  it('copies a rendered selection', async () => {
    exporter.render.mockResolvedValue({ ok: true, blob })
    exporter.copy.mockResolvedValue({ ok: true })
    const share = exportOf()
    await share.copy()
    expect(exporter.copy).toHaveBeenCalledWith(blob)
    expect(share.state.value).toBe('copied')
  })
})
