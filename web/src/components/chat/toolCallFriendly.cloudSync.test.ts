import { describe, expect, it } from 'vitest'
import { parseToolPayload } from './toolCallFormat'
import {
  buildFriendlyToolView,
  cloudSyncPercent,
  type FriendlyCloudSyncView,
} from './toolCallFriendly'

function cloudView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyCloudSyncView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'cloud-sync') throw new Error(`expected cloud-sync view, got ${view?.kind}`)
  return view
}

describe('cloud_pull friendly view', () => {
  it('shows cloud root to /cloud before any args arrive', () => {
    const view = cloudView('cloud_pull', undefined, undefined, { status: 'running' })
    expect(view).toMatchObject({
      direction: 'pull',
      displayName: '拉取云端文件',
      source: '云端',
      target: '/cloud',
      hasResult: false,
    })
  })

  it('uses path and dest from partially streamed args', () => {
    const view = cloudView('cloud_pull', parseToolPayload('{"path":"docs/","dest":"/root/do'))
    expect(view.source).toBe('云端/docs/')
    expect(view.target).toBe('/root/do')
  })

  it('reads counts, files and created environment from the result', () => {
    const result = {
      dest: '/work',
      new: 2,
      updated: 1,
      unchanged: 4,
      errors: 1,
      details: '/work/a.txt\n/work/b.txt\n/work/c.txt\n... and 9 more',
      created_env_id: 'env-1',
    }
    const view = cloudView('cloud_pull', { path: 'x' }, result, {
      status: 'done',
      resultAvailable: true,
    })
    expect(view).toMatchObject({
      target: '/work',
      hasResult: true,
      newCount: 2,
      updatedCount: 1,
      unchangedCount: 4,
      errorCount: 1,
      createdEnvironment: true,
      files: ['/work/a.txt', '/work/b.txt', '/work/c.txt'],
    })
  })

  it('treats an empty-cloud result as a settled sync with nothing to do', () => {
    const view = cloudView(
      'cloud_pull',
      {},
      { dest: '/cloud', new: 0, updated: 0, unchanged: 0 },
      {
        status: 'done',
        resultAvailable: true,
      }
    )
    expect(view.hasResult).toBe(true)
    expect(view.files).toEqual([])
  })

  it('falls back to the raw view when a finished result is not JSON', () => {
    const view = buildFriendlyToolView('cloud_pull', {}, 'unexpected text', {
      status: 'done',
      resultAvailable: true,
    })
    expect(view).toBeNull()
  })

  it('passes live progress through', () => {
    const progress = { done: 1, total: 4, bytes: 10, total_bytes: 40 }
    expect(
      cloudView('cloud_pull', {}, undefined, { status: 'running', progress }).progress
    ).toEqual(progress)
  })
})

describe('cloud_push friendly view', () => {
  it.each([
    ['/cloud/output/', undefined, '云端/output/'],
    ['/root/project', undefined, '云端/project'],
    ['/root/project', 'backups/p1', '云端/backups/p1'],
    ['/root/project', '/leading', '云端/leading'],
  ])('maps %s (dest %s) to %s like the backend', (path, dest, target) => {
    const view = cloudView('cloud_push', dest ? { path, dest } : { path })
    expect(view.source).toBe(path)
    expect(view.target).toBe(target)
  })

  it('prefers the cloud path the backend resolved', () => {
    const view = cloudView(
      'cloud_push',
      { path: '/root/p' },
      { cloud_path: 'final/', new: 1, updated: 0, unchanged: 0, details: 'final/a.txt' },
      { status: 'done', resultAvailable: true }
    )
    expect(view.target).toBe('云端/final/')
    expect(view.files).toEqual(['final/a.txt'])
    expect(view.createdEnvironment).toBe(false)
  })

  it('refuses a finished push without a source path', () => {
    expect(
      buildFriendlyToolView(
        'cloud_push',
        {},
        { cloud_path: '' },
        { status: 'done', resultAvailable: true }
      )
    ).toBeNull()
  })

  it('keeps the friendly view for a failed push that has a path', () => {
    const view = buildFriendlyToolView('cloud_push', { path: '/root/p' }, undefined, {
      status: 'error',
      errorAvailable: true,
    })
    expect(view?.kind).toBe('cloud-sync')
  })

  it('matches the tool name case-insensitively', () => {
    expect(buildFriendlyToolView(' Cloud_Push ', { path: '/a' })?.kind).toBe('cloud-sync')
  })
})

describe('cloudSyncPercent', () => {
  it('prefers bytes over file counts', () => {
    expect(cloudSyncPercent({ done: 9, total: 10, bytes: 25, total_bytes: 100 })).toBe(25)
  })

  it('falls back to file counts when sizes are unknown', () => {
    expect(cloudSyncPercent({ done: 1, total: 3, bytes: 0, total_bytes: 0 })).toBe(33)
  })

  it('returns null when neither total is known', () => {
    expect(cloudSyncPercent({ done: 5, total: 0, bytes: 9, total_bytes: 0 })).toBeNull()
    expect(cloudSyncPercent(undefined)).toBeNull()
  })

  it('clamps to 0-100', () => {
    expect(cloudSyncPercent({ done: 0, total: 1, bytes: 150, total_bytes: 100 })).toBe(100)
    expect(cloudSyncPercent({ done: 0, total: 1, bytes: 0, total_bytes: 100 })).toBe(0)
  })
})
