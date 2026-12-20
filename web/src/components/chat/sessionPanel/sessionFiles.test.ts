import { beforeEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { fetchBranchFiles } from '@/features/chat/api/branchFilesApi'
import { sessionFileRows } from './sessionFiles'

describe('sessionFiles', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('fetches branch files from GET /api/branches/{branch}/files', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: {
        files: [
          {
            id: 'f_1',
            file_id: 'f_1',
            name: 'report.md',
            path: 'Documents/report.md',
            mime: 'text/markdown',
            size: 2048,
            source: 'delivered',
          },
        ],
      },
    } as never)

    const items = await fetchBranchFiles('branch/1')
    expect(get).toHaveBeenCalledWith('/api/branches/branch%2F1/files', expect.any(Object))
    expect(items).toHaveLength(1)
  })

  it('maps uploaded, delivered, referenced, and deleted branch files cleanly', () => {
    const rows = sessionFileRows([
      {
        id: 'u1',
        file_id: 'f_u1',
        name: 'data.csv',
        path: 'Uploads/分析/data.csv',
        mime: 'text/csv',
        size: 1536,
        source: 'uploaded',
      },
      {
        id: 'd1',
        file_id: 'f_d1',
        name: 'summary.md',
        path: 'Documents/summary.md',
        mime: 'text/markdown',
        size: 512,
        source: 'delivered',
      },
      {
        id: 'r1',
        ref: 'attachment:/n1/0',
        name: 'gone.png',
        mime: 'image/png',
        size: 1024,
        source: 'referenced',
        deleted: true,
      },
    ])

    expect(rows.map((r) => [r.name, r.detail, r.deleted, r.previewable])).toEqual([
      ['data.csv', '上传 · Uploads · 1.5 KB', false, true],
      ['summary.md', '交付 · 文件空间 · 512 B', false, true],
      ['gone.png', '引用 · 已删除', true, false],
    ])
  })
})
