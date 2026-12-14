import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView, type FriendlyCloudObjectView } from './toolCallFriendly'

const done = { status: 'done', resultAvailable: true } as const

function objectView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyCloudObjectView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'cloud-object')
    throw new Error(`expected cloud-object view, got ${view?.kind}`)
  return view
}

describe('cloud object friendly views', () => {
  it('names each action and its cloud path before the result', () => {
    expect(objectView('get_download_url', { s3_key: 'docs/a.pdf' })).toMatchObject({
      displayName: '生成下载链接',
      action: 'link',
      path: '云端/docs/a.pdf',
      hasResult: false,
    })
    expect(objectView('get_object_info', { s3_key: 'a.txt' }).displayName).toBe('查看云端文件信息')
    expect(objectView('delete_object', { s3_key: 'a.txt' }).displayName).toBe('删除云端文件')
  })

  it("hides the user's storage prefix when the model passes the full key", () => {
    expect(objectView('get_object_info', { s3_key: 'u/42/docs/a.pdf' }).path).toBe(
      '云端/docs/a.pdf'
    )
  })

  it('reads a download link with its host and expiry', () => {
    const view = objectView(
      'get_download_url',
      { s3_key: 'a.pdf' },
      { url: 'https://bucket.r2.dev/u/42/a.pdf?X-Amz-Signature=abc', expires_in: 3600 },
      done
    )
    expect(view).toMatchObject({
      url: 'https://bucket.r2.dev/u/42/a.pdf?X-Amz-Signature=abc',
      host: 'bucket.r2.dev',
      expiresInSeconds: 3600,
      hasResult: true,
    })
  })

  it('never carries a link that is not http(s)', () => {
    const result = { url: 'javascript:alert(1)', expires_in: 60 }
    expect(buildFriendlyToolView('get_download_url', {}, result, done)).toBeNull()
    expect(objectView('get_download_url', {}, result, { status: 'running' }).url).toBe('')
  })

  it('reads object info, preferring the stored key for the path', () => {
    const view = objectView(
      'get_object_info',
      { s3_key: 'a.txt' },
      {
        key: 'u/42/a.txt',
        size: 2048,
        content_type: 'text/plain',
        mod_time: '2026-08-01T10:00:00Z',
      },
      done
    )
    expect(view).toMatchObject({
      path: '云端/a.txt',
      size: 2048,
      contentType: 'text/plain',
      modTime: '2026-08-01T10:00:00Z',
      hasResult: true,
    })
  })

  it('treats a zero-byte object as a real result', () => {
    const result = { key: 'u/42/empty', size: 0, content_type: '', mod_time: '' }
    expect(objectView('get_object_info', {}, result, done).hasResult).toBe(true)
  })

  it('reads a successful delete', () => {
    expect(
      objectView('delete_object', { s3_key: 'a.txt' }, { success: true }, done).hasResult
    ).toBe(true)
  })

  it('keeps the view of a failure, naming its path', () => {
    const view = objectView('get_object_info', { s3_key: 'gone.txt' }, { error: 'not found' }, done)
    expect(view).toMatchObject({ path: '云端/gone.txt', hasResult: false })
  })

  it('falls back to the raw view for an unrecognised final result', () => {
    expect(buildFriendlyToolView('delete_object', {}, { success: false }, done)).toBeNull()
    expect(buildFriendlyToolView('get_object_info', {}, 'ok', done)).toBeNull()
  })

  it('leaves unrelated tool names alone', () => {
    expect(buildFriendlyToolView('constructor', {})).toBeNull()
  })
})
