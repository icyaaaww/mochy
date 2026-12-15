import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  getCloudFileDownloadUrl: vi.fn(),
  openOnHost: vi.fn(),
  saveOnHost: vi.fn(),
}))
vi.mock('../api/cloudSpaceApi', () => ({ getCloudFileDownloadUrl: api.getCloudFileDownloadUrl }))
vi.mock('@/shared/api/hostUiApi', () => ({
  openOnHost: api.openOnHost,
  saveOnHost: api.saveOnHost,
}))

import { chatApiClient, getRuntimeApiUrl } from '@/shared/api/base'
import { ApiClientError } from '@/shared/api/errors'
import { hostUi } from '@/shared/services/hostUi'
import { downloadCloudFile } from './download'

beforeEach(() => {
  api.getCloudFileDownloadUrl
    .mockReset()
    .mockResolvedValue({ url: '/files/f1?sig=1', expires_in: 60 })
  api.openOnHost.mockReset().mockResolvedValue(undefined)
  api.saveOnHost.mockReset().mockResolvedValue(undefined)
})

afterEach(() => {
  hostUi.available = false
  delete chatApiClient.defaults.headers.common.Authorization
  vi.restoreAllMocks()
})

const path = '/api/cloud-space/files/f%2F1/content?download=1'
const clickSpy = () => vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

describe('downloadCloudFile', () => {
  it("opens the signed URL in the host's browser when the server has a screen", async () => {
    hostUi.available = true
    await downloadCloudFile('f1', 'report.pdf')
    expect(api.openOnHost).toHaveBeenCalledWith(`${window.location.origin}/files/f1?sig=1`)
    expect(api.saveOnHost).not.toHaveBeenCalled()
  })

  it('hands the browser the authenticated link without signing or buffering the file', async () => {
    const click = clickSpy()
    const get = vi.spyOn(chatApiClient, 'get').mockRejectedValue(new Error('unnecessary read'))
    await downloadCloudFile('f/1', 'report.pdf')
    expect(api.getCloudFileDownloadUrl).not.toHaveBeenCalled()
    expect(api.openOnHost).not.toHaveBeenCalled()
    expect(get).not.toHaveBeenCalled()
    expect(click).toHaveBeenCalledOnce()
    const anchor = click.mock.instances[0] as unknown as HTMLAnchorElement
    expect(anchor.getAttribute('download')).toBe('report.pdf')
    expect(anchor.href).toBe(new URL(getRuntimeApiUrl(path), window.location.href).href)
    expect(anchor.isConnected).toBe(false)
  })

  it.each(['offline', 'expired', 'invalid'])(
    'saves on the host when signing is %s',
    async (issue) => {
      hostUi.available = true
      if (issue === 'offline')
        api.getCloudFileDownloadUrl.mockRejectedValueOnce(new Error('offline'))
      else if (issue === 'expired') {
        api.getCloudFileDownloadUrl.mockResolvedValue({ url: '/files/f1?sig=1', expires_in: 0 })
      } else
        api.getCloudFileDownloadUrl.mockResolvedValue({ url: 'javascript:void(0)', expires_in: 60 })
      const blob = new Blob(['data'])
      const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({ data: blob })
      await downloadCloudFile('f/1', 'report.pdf')
      expect(api.openOnHost).not.toHaveBeenCalled()
      expect(get.mock.calls).toEqual([[path, { responseType: 'blob' }]])
      expect(api.saveOnHost.mock.calls).toEqual([['report.pdf', blob]])
    }
  )

  it('stops on cancellation or denial when asking for a signed link', async () => {
    hostUi.available = true
    const get = vi.spyOn(chatApiClient, 'get').mockRejectedValue(new Error('unexpected read'))
    api.getCloudFileDownloadUrl.mockRejectedValueOnce(new DOMException('cancelled', 'AbortError'))
    await downloadCloudFile('f/1', 'report.pdf')
    api.getCloudFileDownloadUrl.mockRejectedValueOnce(
      new ApiClientError({ kind: 'forbidden', message: 'denied' })
    )
    await expect(downloadCloudFile('f/1', 'report.pdf')).rejects.toThrow('denied')
    expect(get).not.toHaveBeenCalled()
    expect(api.openOnHost).not.toHaveBeenCalled()
  })

  it('keeps header authentication on the API and propagates failed reads', async () => {
    chatApiClient.defaults.headers.common.Authorization = 'Bearer test-api-only'
    const click = clickSpy()
    const get = vi.spyOn(chatApiClient, 'get').mockRejectedValue(new Error('unavailable'))
    await expect(downloadCloudFile('f/1', 'report.pdf')).rejects.toThrow('unavailable')
    expect(get.mock.calls).toEqual([[path, { responseType: 'blob' }]])
    expect(api.getCloudFileDownloadUrl).not.toHaveBeenCalled()
    expect(click).not.toHaveBeenCalled()
  })

  it('keeps an authenticated download inside the app when opening the signed URL fails', async () => {
    hostUi.available = true
    api.openOnHost.mockRejectedValue(new Error('no browser'))
    const blob = new Blob(['data'])
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({ data: blob })
    api.saveOnHost.mockRejectedValue(new Error('disk full'))
    await expect(downloadCloudFile('f/1', 'notes.txt')).rejects.toThrow('disk full')
    expect(api.openOnHost.mock.calls).toEqual([[`${window.location.origin}/files/f1?sig=1`]])
    expect(get.mock.calls).toEqual([[path, { responseType: 'blob' }]])
    expect(api.saveOnHost.mock.calls).toEqual([['notes.txt', blob]])
  })
})
