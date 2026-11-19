import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockGet = vi.fn()
const mockPost = vi.fn()
const mockPatch = vi.fn()
const mockDelete = vi.fn()
const mockPut = vi.fn()

vi.mock('@/shared/api/base', () => ({
  chatApiClient: {
    get: (...args: unknown[]) => mockGet(...args),
    post: (...args: unknown[]) => mockPost(...args),
    patch: (...args: unknown[]) => mockPatch(...args),
    delete: (...args: unknown[]) => mockDelete(...args),
    put: (...args: unknown[]) => mockPut(...args),
  },
}))

import {
  confirmPair,
  confirmPairByToken,
  fetchDownloadURL,
  fetchMachines,
  fetchPairPreview,
  fetchPairPreviewByToken,
  fetchSessionMachine,
  isValidPairCode,
  normalizePairCode,
  putSessionMachine,
  renameMachine,
  revokeMachine,
} from './machineApi'

const machine = {
  id: 'm-1',
  name: 'Laptop',
  os: 'darwin',
  arch: 'arm64',
  hostname: 'mbp',
  fingerprint: 'SHA256:abc',
  client_version: '0.1.0',
  online: true,
  created_at: '2026-09-01T00:00:00Z',
  last_seen_at: null,
}

describe('machineApi', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('normalizePairCode', () => {
    it.each([
      ['abcd-efgh', 'ABCD-EFGH'],
      ['abcdefgh', 'ABCD-EFGH'],
      [' AbCd EfGh ', 'ABCD-EFGH'],
      ['ABCD-EFGH', 'ABCD-EFGH'],
      ['ab2d_e7gh', 'AB2D-E7GH'],
    ])('normalizes %j to %j', (input, expected) => {
      expect(normalizePairCode(input)).toBe(expected)
    })

    it('leaves wrong-length input undashed so validation rejects it', () => {
      expect(normalizePairCode('abc')).toBe('ABC')
      expect(isValidPairCode('abc')).toBe(false)
      expect(isValidPairCode('abcdefghi')).toBe(false)
      expect(isValidPairCode('')).toBe(false)
      expect(isValidPairCode('abcd efgh')).toBe(true)
    })
  })

  it('lists machines from GET /api/v1/machines', async () => {
    mockGet.mockResolvedValue({ data: { machines: [machine] } })
    await expect(fetchMachines()).resolves.toEqual([machine])
    expect(mockGet).toHaveBeenCalledWith('/api/v1/machines', expect.anything())
  })

  it('treats a missing machines array as empty', async () => {
    mockGet.mockResolvedValue({ data: {} })
    await expect(fetchMachines()).resolves.toEqual([])
  })

  it('renames via PATCH with a name body', async () => {
    mockPatch.mockResolvedValue({ data: { ...machine, name: 'Work' } })
    await expect(renameMachine('m-1', 'Work')).resolves.toMatchObject({ name: 'Work' })
    expect(mockPatch).toHaveBeenCalledWith('/api/v1/machines/m-1', { name: 'Work' })
  })

  it('revokes via DELETE', async () => {
    mockDelete.mockResolvedValue({ status: 204 })
    await revokeMachine('m-1')
    expect(mockDelete).toHaveBeenCalledWith('/api/v1/machines/m-1')
  })

  it('previews a pairing code with the normalized code in the path', async () => {
    mockGet.mockResolvedValue({ data: { code: 'ABCD-EFGH' } })
    await fetchPairPreview('abcdefgh')
    expect(mockGet).toHaveBeenCalledWith('/api/v1/machines/pair/ABCD-EFGH')
  })

  it('confirms pairing with the normalized code and name', async () => {
    mockPost.mockResolvedValue({ data: { status: 'confirmed' } })
    await expect(confirmPair('abcd-efgh', 'Home')).resolves.toEqual({ status: 'confirmed' })
    expect(mockPost).toHaveBeenCalledWith('/api/v1/machines/pair/confirm', {
      code: 'ABCD-EFGH',
      name: 'Home',
    })
  })

  it('reads the deployment download url, "" when missing', async () => {
    mockGet.mockResolvedValueOnce({ data: { download_url: 'https://dl.example.com/x' } })
    await expect(fetchDownloadURL()).resolves.toBe('https://dl.example.com/x')
    expect(mockGet).toHaveBeenCalledWith('/api/v1/machines/install')
    mockGet.mockResolvedValueOnce({ data: {} })
    await expect(fetchDownloadURL()).resolves.toBe('')
  })

  it('previews and confirms a link by token, sent as a query param and in the body', async () => {
    mockGet.mockResolvedValue({ data: { code: 'ABCD-EFGH' } })
    await fetchPairPreviewByToken('t&ok')
    expect(mockGet).toHaveBeenCalledWith('/api/v1/machines/pair', { params: { token: 't&ok' } })
    mockPost.mockResolvedValue({ data: { status: 'confirmed' } })
    await expect(confirmPairByToken('t&ok', 'Home')).resolves.toEqual({ status: 'confirmed' })
    expect(mockPost).toHaveBeenCalledWith('/api/v1/machines/pair/confirm', {
      token: 't&ok',
      name: 'Home',
    })
  })

  it('reads the session mount, "" when none', async () => {
    mockGet.mockResolvedValueOnce({ data: { machine_id: 'm-1' } })
    await expect(fetchSessionMachine('thread/1')).resolves.toBe('m-1')
    expect(mockGet).toHaveBeenCalledWith('/api/v1/sessions/thread%2F1/machine')
    mockGet.mockResolvedValueOnce({ data: { machine_id: '' } })
    await expect(fetchSessionMachine('t2')).resolves.toBe('')
  })

  it('propagates HTTP errors', async () => {
    mockGet.mockRejectedValue(new Error('boom'))
    await expect(fetchPairPreview('ABCD-EFGH')).rejects.toThrow('boom')
  })
})

describe('putSessionMachine', () => {
  beforeEach(() => {
    mockPut.mockReset()
  })

  it('PUTs the machine on the encoded session and returns the server value', async () => {
    mockPut.mockResolvedValueOnce({ data: { machine_id: 'm-2' } })
    await expect(putSessionMachine('thread/1', 'm-1')).resolves.toBe('m-2')
    expect(mockPut).toHaveBeenCalledWith(
      '/api/v1/sessions/thread%2F1/machine',
      { machine_id: 'm-1' },
      expect.objectContaining({ signal: expect.anything() })
    )
  })

  it('unmounts with an empty id and treats a missing value as unmounted', async () => {
    mockPut.mockResolvedValueOnce({ data: {} })
    await expect(putSessionMachine('t1', '')).resolves.toBe('')
    expect(mockPut).toHaveBeenCalledWith(
      '/api/v1/sessions/t1/machine',
      { machine_id: '' },
      expect.anything()
    )
  })

  it('surfaces a refusal without retrying', async () => {
    mockPut.mockRejectedValue(new Error('Forbidden'))
    await expect(putSessionMachine('t1', 'm-1')).rejects.toThrow('Forbidden')
    expect(mockPut).toHaveBeenCalledTimes(1)
  })
})
