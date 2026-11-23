import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({ getCloudFileDownloadUrl: vi.fn(), openOnHost: vi.fn() }))
vi.mock('../api/cloudSpaceApi', () => ({ getCloudFileDownloadUrl: api.getCloudFileDownloadUrl }))
vi.mock('@/shared/api/hostUiApi', () => ({ openOnHost: api.openOnHost }))

import { hostUi } from '@/shared/services/hostUi'
import { downloadCloudFile } from './download'

beforeEach(() => {
  api.getCloudFileDownloadUrl
    .mockReset()
    .mockResolvedValue({ url: '/files/f1?sig=1', expires_in: 60 })
  api.openOnHost.mockReset().mockResolvedValue(undefined)
})

afterEach(() => {
  hostUi.available = false
})

describe('downloadCloudFile', () => {
  it("opens the signed URL in the host's browser when the server has a screen", async () => {
    hostUi.available = true
    await downloadCloudFile('f1', 'report.pdf')
    expect(api.openOnHost).toHaveBeenCalledWith(`${window.location.origin}/files/f1?sig=1`)
  })

  it('saves the file through a link when it does not', async () => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    await downloadCloudFile('f1', 'report.pdf')
    expect(api.openOnHost).not.toHaveBeenCalled()
    expect(click).toHaveBeenCalledOnce()
    const anchor = click.mock.instances[0] as unknown as HTMLAnchorElement
    expect(anchor.getAttribute('download')).toBe('report.pdf')
    expect(anchor.href).toBe(`${window.location.origin}/files/f1?sig=1`)
    click.mockRestore()
  })
})
