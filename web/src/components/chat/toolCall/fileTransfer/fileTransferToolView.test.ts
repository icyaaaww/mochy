import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView } from '../toolCallFriendly'
import { resourcePathBadge } from '../toolFilePath'

const done = { status: 'done', resultAvailable: true } as const

describe('unified FS tool views', () => {
  it('renders Copy across attachment:/, space:/, and native workspace paths with progress', () => {
    const view = buildFriendlyToolView(
      'Copy',
      { source: 'attachment:/n1/0', dest: '/workspace/data.xlsx' },
      {
        source: 'attachment:/n1/0',
        dest: '/workspace/data.xlsx',
        new: 1,
        updated: 0,
        unchanged: 0,
        details: '/workspace/data.xlsx',
      },
      done
    )
    expect(view).toMatchObject({
      kind: 'cloud-sync',
      direction: 'copy',
      displayName: '复制文件',
      source: 'attachment:/n1/0',
      target: 'data.xlsx',
      scopeBadge: '会话附件',
      newCount: 1,
      hasResult: true,
    })

    const running = buildFriendlyToolView(
      'Copy',
      { source: '/workspace/dist', dest: 'space:/Projects/app/dist' },
      undefined,
      { status: 'running', progress: { done: 2, total: 4, bytes: 100, total_bytes: 200 } }
    )
    expect(running).toMatchObject({
      kind: 'cloud-sync',
      direction: 'copy',
      scopeBadge: '文件空间',
      source: 'dist',
      target: 'space:/Projects/app/dist',
    })
  })

  it('renders Move for files and directories', () => {
    const fileMove = buildFriendlyToolView(
      'Move',
      { source: 'space:/Uploads/chat/a.md', dest: 'space:/Documents/a.md' },
      {
        source: 'space:/Uploads/chat/a.md',
        dest: 'space:/Documents/a.md',
        moved_files: 1,
        is_dir: false,
      },
      done
    )
    expect(fileMove).toMatchObject({
      kind: 'file-move',
      displayName: '移动文件',
      scopeBadge: '文件空间',
      movedFiles: 1,
      isDir: false,
      hasResult: true,
    })

    const dirMove = buildFriendlyToolView(
      'Move',
      { source: 'space:/Projects/old', dest: 'space:/Projects/new' },
      { source: 'space:/Projects/old', dest: 'space:/Projects/new', moved_files: 5, is_dir: true },
      done
    )
    expect(dirMove).toMatchObject({
      kind: 'file-move',
      displayName: '移动目录',
      movedFiles: 5,
      isDir: true,
    })
  })

  it('renders Delete for single files and recursive directories', () => {
    const fileDel = buildFriendlyToolView(
      'Delete',
      { file_path: '/workspace/tmp/a.log' },
      'File deleted successfully: /workspace/tmp/a.log',
      done
    )
    expect(fileDel).toMatchObject({
      kind: 'file-delete',
      displayName: '删除文件',
      displayPath: 'tmp/a.log',
      scopeBadge: '',
      deletedCount: 1,
      hasResult: true,
    })

    const dirDel = buildFriendlyToolView(
      'Delete',
      { file_path: 'space:/Downloads/old', recursive: true },
      'Directory deleted successfully: space:/Downloads/old (3 files)',
      done
    )
    expect(dirDel).toMatchObject({
      kind: 'file-delete',
      displayName: '删除目录',
      displayPath: 'space:/Downloads/old',
      scopeBadge: '文件空间',
      deletedCount: 3,
      hasResult: true,
    })
  })

  it('renders FileInfo and FileDownloadLink including permanent stable read links', () => {
    const info = buildFriendlyToolView(
      'FileInfo',
      { path: 'space:/Documents/spec.md' },
      {
        path: 'space:/Documents/spec.md',
        file_id: 'f_123',
        size: 1024,
        content_type: 'text/markdown',
        mod_time: '2026-12-18T00:00:00Z',
      },
      done
    )
    expect(info).toMatchObject({
      kind: 'cloud-object',
      action: 'info',
      displayName: '查看文件信息',
      path: 'space:/Documents/spec.md',
      scopeBadge: '文件空间',
      fileId: 'f_123',
      size: 1024,
      hasResult: true,
    })

    const link = buildFriendlyToolView(
      'FileDownloadLink',
      { path: 'space:/Documents/spec.md' },
      {
        path: 'space:/Documents/spec.md',
        url: 'https://oss.mochy.test/u/o1/o/obj_1?X-Amz-Expires=3600',
        expires_in: 3600,
      },
      done
    )
    expect(link).toMatchObject({
      kind: 'cloud-object',
      action: 'link',
      displayName: '生成下载链接',
      url: 'https://oss.mochy.test/u/o1/o/obj_1?X-Amz-Expires=3600',
      expiresInSeconds: 3600,
      permanent: false,
      hasResult: true,
    })

    const noExpiryLink = buildFriendlyToolView(
      'FileDownloadLink',
      { path: 'space:/Documents/spec.md' },
      { path: 'space:/Documents/spec.md', url: 'https://files.mochy.test/dl/spec.md' },
      done
    )
    expect(noExpiryLink).toMatchObject({
      kind: 'cloud-object',
      action: 'link',
      url: 'https://files.mochy.test/dl/spec.md',
      permanent: true,
      hasResult: true,
    })

    expect(
      buildFriendlyToolView(
        'FileDownloadLink',
        { path: 'space:/a.txt' },
        { path: 'space:/a.txt', url: 'javascript:alert(1)' },
        done
      )
    ).toBeNull()
  })

  it('preserves all legacy cloud_pull, cloud_push, cloud_tree, and delete_object parsers', () => {
    expect(
      buildFriendlyToolView(
        'cloud_pull',
        { path: 'docs/' },
        { dest: '/cloud', new: 1, updated: 0, unchanged: 0 },
        done
      )
    ).toMatchObject({ kind: 'cloud-sync', direction: 'pull', displayName: '拉取云端文件' })
    expect(
      buildFriendlyToolView(
        'cloud_push',
        { path: '/workspace/out.txt' },
        { cloud_path: 'out.txt', new: 1, updated: 0, unchanged: 0 },
        done
      )
    ).toMatchObject({ kind: 'cloud-sync', direction: 'push', displayName: '推送到云端' })
    expect(
      buildFriendlyToolView(
        'cloud_tree',
        {},
        'space:/\n└── a.txt  (10 B)\n\n1 files, 10 B total',
        done
      )
    ).toMatchObject({ kind: 'list', displayName: '查看云端文件', entryCount: 1 })
    expect(
      buildFriendlyToolView('delete_object', { s3_key: 'a.txt' }, { success: true }, done)
    ).toMatchObject({ kind: 'cloud-object', action: 'delete', displayName: '删除云端文件' })
  })

  it('classifies space:/, attachment:/, and native paths for badges', () => {
    expect(resourcePathBadge('space:/Documents/a.md')).toBe('文件空间')
    expect(resourcePathBadge('attachment:/n1/0')).toBe('会话附件')
    expect(resourcePathBadge('/workspace/src/app.ts')).toBe('')
  })
})
