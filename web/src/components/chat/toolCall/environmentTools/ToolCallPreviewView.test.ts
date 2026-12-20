import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const api = vi.hoisted(() => ({
  mintPreviewOpenTicket: vi.fn(),
  revokePreview: vi.fn(),
}))

const external = vi.hoisted(() => ({
  navigate: vi.fn(),
  close: vi.fn(),
  prepareExternalWindow: vi.fn(),
}))

vi.mock('@/features/container-inspector/api/containerApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/container-inspector/api/containerApi')>()),
  ...api,
}))
vi.mock('@/shared/services/externalLinks', () => ({
  prepareExternalWindow: external.prepareExternalWindow,
}))

import { buildPreviewToolView } from './previewToolView'
import ToolCallPreviewView from './ToolCallPreviewView.vue'

describe('create_preview tool view and card', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    external.navigate.mockResolvedValue(undefined)
    external.prepareExternalWindow.mockReturnValue({
      navigate: external.navigate,
      close: external.close,
    })
  })

  it('shows active previews and disables their cards when the agent closes one', async () => {
    const item = { preview_id: 'pv-a', port: 3000, path: '/', title: 'Demo' }
    const open = buildPreviewToolView('Preview', { action: 'open' }, item, true)
    const list = buildPreviewToolView('Preview', { action: 'list' }, { previews: [item] }, true)
    const close = buildPreviewToolView(
      'Preview',
      { action: 'close' },
      { preview_id: 'pv-a', closed: true },
      true
    )
    if (!open || !list || !close) throw new Error('missing Preview view')
    const card = mount(ToolCallPreviewView, { props: { preview: open } })
    const group = mount(ToolCallPreviewView, { props: { preview: list } })
    expect(group.text()).toContain('Demo')
    const closed = mount(ToolCallPreviewView, { props: { preview: close } })
    await flushPromises()
    expect(closed.find('[data-testid="preview-open-btn"]').exists()).toBe(false)
    for (const view of [card, group])
      expect(view.get('[data-testid="preview-open-btn"]').attributes('disabled')).toBeDefined()
    expect(api.revokePreview).not.toHaveBeenCalled()
    for (const view of [card, group, closed]) view.unmount()
  })

  it('parses create_preview args and result into a FriendlyPreviewView', () => {
    const view = buildPreviewToolView(
      'create_preview',
      { port: 5173, path: '/dashboard' },
      {
        preview_id: 'pv-999',
        port: 5173,
        initial_path: '/dashboard',
        title: 'Admin UI',
        expires_at: '2026-12-06T16:00:00Z',
      },
      true
    )

    expect(view).toEqual({
      kind: 'preview',
      displayName: '创建预览',
      previewId: 'pv-999',
      title: 'Admin UI',
      port: 5173,
      initialPath: '/dashboard',
      expiresAt: '2026-12-06T16:00:00Z',
      hasResult: true,
    })
  })

  it('opens preview via open-ticket and revokes inline inside the tool card', async () => {
    api.mintPreviewOpenTicket.mockResolvedValue({
      url: 'https://pv-999.preview.example/_mochy_preview_auth?ticket=xyz',
      expires_at: new Date(Date.now() + 60_000).toISOString(),
    })
    api.revokePreview.mockResolvedValue(undefined)

    const preview = buildPreviewToolView(
      'create_preview',
      { port: 8080 },
      {
        id: 'pv-999',
        port: 8080,
        initial_path: '/app',
        title: 'Web App',
        expires_at: new Date(Date.now() + 3600_000).toISOString(),
      },
      true
    )!

    const wrapper = mount(ToolCallPreviewView, { props: { preview } })
    const card = wrapper.get('[data-testid="tool-preview-card"]')
    expect(card.attributes('data-state')).toBe('active')
    expect(card.text()).toContain('Web App')
    expect(card.text()).toContain(':8080/app')

    await card.get('[data-testid="preview-open-btn"]').trigger('click')
    await flushPromises()
    expect(api.mintPreviewOpenTicket).toHaveBeenCalledWith('pv-999')
    expect(external.navigate).toHaveBeenCalledWith(
      'https://pv-999.preview.example/_mochy_preview_auth?ticket=xyz'
    )

    await card.get('[data-testid="preview-revoke-btn"]').trigger('click')
    await flushPromises()
    expect(api.revokePreview).toHaveBeenCalledWith('pv-999')
    expect(card.attributes('data-state')).toBe('revoked')
    expect(card.text()).toContain('已吊销')
    expect(card.get('[data-testid="preview-open-btn"]').attributes('disabled')).toBeDefined()
    expect(card.get('[data-testid="preview-revoke-btn"]').attributes('disabled')).toBeDefined()
  })

  it('disables opening in place and shows expired badge when preview has expired', async () => {
    const preview = buildPreviewToolView(
      'create_preview',
      { port: 3000 },
      {
        id: 'pv-old',
        port: 3000,
        initial_path: '/',
        title: 'Expired App',
        expires_at: new Date(Date.now() - 60_000).toISOString(),
      },
      true
    )!

    const wrapper = mount(ToolCallPreviewView, { props: { preview } })
    const card = wrapper.get('[data-testid="tool-preview-card"]')
    expect(card.attributes('data-state')).toBe('expired')
    expect(card.get('[data-testid="preview-expired-badge"]').text()).toContain('已过期')
    expect(card.get('[data-testid="preview-open-btn"]').attributes('disabled')).toBeDefined()
    await card.get('[data-testid="preview-open-btn"]').trigger('click')
    expect(api.mintPreviewOpenTicket).not.toHaveBeenCalled()
  })
})
