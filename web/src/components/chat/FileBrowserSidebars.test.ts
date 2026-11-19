import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import CloudSpaceSidebar from './CloudSpaceSidebar.vue'
import ContainerInspectorSidebar from './ContainerInspectorSidebar.vue'
import { useFilePreviewStore } from '@/features/file-preview'
import { fetchCloudFiles, getCloudFileDownloadUrl } from '@/features/cloud-space'
import {
  fetchContainerDetail,
  fetchContainerFiles,
  fetchContainers,
} from '@/features/container-inspector'
import { useContainerTerminalStore } from '@/features/container-terminal'

vi.mock('@/features/cloud-space/api/cloudSpaceApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/cloud-space/api/cloudSpaceApi')>()
  return {
    ...actual,
    fetchCloudFiles: vi.fn(),
    getCloudFileDownloadUrl: vi.fn(),
  }
})

vi.mock('@/features/container-inspector/api/containerApi', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/container-inspector/api/containerApi')>()
  return {
    ...actual,
    fetchContainers: vi.fn(),
    fetchContainerFiles: vi.fn(),
    fetchContainerDetail: vi.fn(),
  }
})

describe('file browser sidebars', () => {
  beforeEach(() => {
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    vi.mocked(fetchCloudFiles).mockResolvedValue({
      files: [
        {
          id: 'folder-1',
          name: 'docs',
          path: 'docs',
          is_dir: true,
          size: 0,
          content_type: '',
          created_at: '',
        },
        {
          id: 'file-1',
          name: 'notes.txt',
          path: 'notes.txt',
          is_dir: false,
          size: 0,
          content_type: 'text/plain',
          created_at: '2026-01-01T00:00:00Z',
          preview_kind: 'text',
          previewable: true,
        },
      ],
      total: 2,
      limit: 20,
      offset: 0,
      current_path: '',
    })
    vi.mocked(getCloudFileDownloadUrl).mockResolvedValue({ url: '/download', expires_in: 60 })
    vi.mocked(fetchContainers).mockResolvedValue([
      {
        id: 'running-container',
        image: 'sandbox:latest',
        state: 'running',
        status: 'Up',
        created: 1,
        work_dir: '/workspace',
        network_mode: 'bridge',
      },
      {
        id: 'stopped-container',
        image: 'sandbox:latest',
        state: 'exited',
        status: 'Exited',
        created: 1,
        work_dir: '/workspace',
        network_mode: 'bridge',
      },
    ])
    vi.mocked(fetchContainerFiles).mockResolvedValue({
      current_path: '/',
      parent_path: '/',
      entries: [
        {
          name: 'tmp',
          path: '/tmp',
          is_dir: true,
          size: 0,
          modified_at: '',
          content_type: '',
          preview_kind: 'unsupported',
          previewable: false,
        },
        {
          name: 'hello.txt',
          path: '/hello.txt',
          is_dir: false,
          size: 0,
          modified_at: '',
          content_type: 'text/plain',
          preview_kind: 'text',
          previewable: true,
        },
      ],
      next_cursor: '',
      truncated: false,
    })
    vi.mocked(fetchContainerDetail).mockResolvedValue({
      id: 'running-container',
      image: 'sandbox:latest',
      state: 'running',
      status: 'Up',
      created: 1,
      work_dir: '/workspace',
      network_mode: 'bridge',
    })
  })

  it('opens Cloud files, navigates folders, and keeps row actions from opening preview', async () => {
    const preview = useFilePreviewStore()
    const open = vi.spyOn(preview, 'open').mockResolvedValue()
    const wrapper = mount(CloudSpaceSidebar)
    await flushPromises()

    const notesRow = wrapper.findAll('li').find((row) => row.text().includes('notes.txt'))
    await notesRow?.trigger('click')
    expect(open).toHaveBeenCalledWith(
      expect.objectContaining({ source: 'cloud-space', id: 'file-1' })
    )

    open.mockClear()
    await notesRow?.find('button[title="Download"]').trigger('click')
    expect(open).not.toHaveBeenCalled()

    const folderRow = wrapper.findAll('li').find((row) => row.text().includes('docs'))
    await folderRow?.trigger('click')
    await flushPromises()
    expect(open).not.toHaveBeenCalled()
    expect(fetchCloudFiles).toHaveBeenLastCalledWith(undefined, 20, 0, 'docs')
  })

  it('allows only running containers to browse, then distinguishes folders from files', async () => {
    const preview = useFilePreviewStore()
    const open = vi.spyOn(preview, 'open').mockResolvedValue()
    const wrapper = mount(ContainerInspectorSidebar)
    await flushPromises()

    const stopped = wrapper.findAll('button').find((button) => button.text().includes('stopped-'))
    await stopped?.trigger('click')
    expect(fetchContainerFiles).not.toHaveBeenCalled()

    const running = wrapper.findAll('button').find((button) => button.text().includes('running-'))
    await running?.trigger('click')
    await flushPromises()
    expect(fetchContainerFiles).toHaveBeenCalledWith('running-container', '/', 100, undefined)

    const file = wrapper.findAll('button').find((button) => button.text().includes('hello.txt'))
    await file?.trigger('click')
    expect(open).toHaveBeenCalledWith(
      expect.objectContaining({
        source: 'container',
        containerId: 'running-container',
        path: '/hello.txt',
      })
    )

    open.mockClear()
    const folder = wrapper.findAll('button').find((button) => button.text().includes('tmp'))
    await folder?.trigger('click')
    await flushPromises()
    expect(open).not.toHaveBeenCalled()
    expect(fetchContainerFiles).toHaveBeenLastCalledWith(
      'running-container',
      '/tmp',
      100,
      undefined
    )
  })

  it('shows user machines with a badge and name, without terminal or file browsing', async () => {
    vi.mocked(fetchContainers).mockResolvedValue([
      {
        id: 'm-online',
        image: '',
        state: 'running',
        status: '',
        created: 0,
        work_dir: '',
        network_mode: '',
        kind: 'user_machine',
        name: 'My Laptop',
        os: 'darwin',
        arch: 'arm64',
        hostname: 'mbp',
      },
      {
        id: 'm-offline',
        image: '',
        state: 'offline',
        status: '',
        created: 0,
        work_dir: '',
        network_mode: '',
        kind: 'user_machine',
        name: '',
        os: 'linux',
        arch: 'amd64',
        hostname: 'nas',
      },
    ])
    const wrapper = mount(ContainerInspectorSidebar)
    await flushPromises()

    const rows = wrapper.findAll('li')
    expect(rows).toHaveLength(2)
    expect(wrapper.findAll('[data-testid="machine-badge"]')).toHaveLength(2)
    expect(rows[0]?.text()).toContain('我的电脑')
    expect(rows[0]?.text()).toContain('My Laptop')
    expect(rows[0]?.text()).toContain('darwin / arm64')
    expect(rows[0]?.text()).toContain('在线')
    expect(rows[1]?.text()).toContain('nas')
    expect(rows[1]?.text()).toContain('离线')
    // No terminal entry, and clicking does not open a file browser.
    expect(wrapper.find('button[aria-label^="Open terminal"]').exists()).toBe(false)
    await rows[0]?.find('button').trigger('click')
    await flushPromises()
    expect(fetchContainerFiles).not.toHaveBeenCalled()
    expect(rows[0]?.find('button').attributes('aria-disabled')).toBe('true')
  })

  it('opens a terminal only through the explicit running-container action', async () => {
    const terminal = useContainerTerminalStore()
    const wrapper = mount(ContainerInspectorSidebar)
    await flushPromises()

    const terminalButton = wrapper.find('button[aria-label="Open terminal for running-"]')
    expect(terminalButton.exists()).toBe(true)
    await terminalButton.trigger('click')
    await flushPromises()

    expect(fetchContainerDetail).toHaveBeenCalledWith('running-container')
    expect(terminal.tabs).toHaveLength(1)
    expect(wrapper.find('button[aria-label="Open terminal for stopped-"]').exists()).toBe(false)
  })
})
