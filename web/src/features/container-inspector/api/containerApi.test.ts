import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockGet = vi.fn()

vi.mock('@/shared/api/base', () => ({
  chatApiClient: {
    get: (...args: unknown[]) => mockGet(...args),
  },
}))

import { fetchContainerDetail, fetchContainerFiles, fetchContainers } from './containerApi'

describe('containerApi', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('lists environments from GET /api/environments', async () => {
    const items = [{ id: 'c1', kind: 'container', state: 'running' }]
    mockGet.mockResolvedValueOnce({ data: items })
    await expect(fetchContainers()).resolves.toEqual(items)
    expect(mockGet).toHaveBeenCalledWith(
      '/api/environments',
      expect.objectContaining({ signal: expect.anything() })
    )
  })

  it('lists files from GET /api/environments/{id}/files with encoded id and pagination', async () => {
    const page = {
      current_path: '/root',
      parent_path: '/',
      entries: [],
      next_cursor: 'MTAw',
      truncated: false,
    }
    mockGet.mockResolvedValueOnce({ data: page })
    await expect(fetchContainerFiles('env/1', '/root', 50, 'NTA')).resolves.toEqual(page)
    expect(mockGet).toHaveBeenCalledWith(
      '/api/environments/env%2F1/files',
      expect.objectContaining({
        signal: expect.anything(),
        params: { path: '/root', limit: 50, cursor: 'NTA' },
      })
    )
  })

  it('inspects an environment from GET /api/environments/{id}', async () => {
    const detail = { id: 'env/1', kind: 'container', state: 'running' }
    mockGet.mockResolvedValueOnce({ data: detail })
    await expect(fetchContainerDetail('env/1')).resolves.toEqual(detail)
    expect(mockGet).toHaveBeenCalledWith(
      '/api/environments/env%2F1',
      expect.objectContaining({ signal: expect.anything() })
    )
  })
})
