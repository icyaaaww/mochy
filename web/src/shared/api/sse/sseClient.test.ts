import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchWithPolicy } from '@/shared/api/request'
import { streamSse } from '@/shared/api/sse/sseClient'

vi.mock('@/shared/api/request', () => ({
  fetchWithPolicy: vi.fn(),
}))

const createStreamResponse = (): Response => {
  const read = vi
    .fn()
    .mockResolvedValueOnce({ done: false, value: new Uint8Array([1]) })
    .mockResolvedValueOnce({ done: true, value: undefined })

  return {
    body: {
      getReader: () => ({ read }),
    },
  } as unknown as Response
}

describe('streamSse', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('aborts stream when signal fires during read', async () => {
    const controller = new AbortController()
    const cancel = vi.fn().mockResolvedValue(undefined)
    const read = vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          controller.signal.addEventListener('abort', () => {
            resolve({ done: true, value: undefined })
          })
        })
    )

    vi.mocked(fetchWithPolicy).mockResolvedValue({
      body: { getReader: () => ({ read, cancel }) },
    } as unknown as Response)

    const onComplete = vi.fn()
    const promise = streamSse(
      'http://localhost/sse',
      {},
      {
        signal: controller.signal,
        onComplete,
      }
    )

    controller.abort()

    await expect(promise).rejects.toThrow('The operation was aborted.')
    expect(cancel).toHaveBeenCalled()
    expect(onComplete).not.toHaveBeenCalled()
  })

  it('throws immediately if signal is already aborted', async () => {
    const controller = new AbortController()
    controller.abort()

    const cancel = vi.fn().mockResolvedValue(undefined)
    const read = vi.fn()
    vi.mocked(fetchWithPolicy).mockResolvedValue({
      body: { getReader: () => ({ read, cancel }) },
    } as unknown as Response)

    await expect(
      streamSse('http://localhost/sse', {}, { signal: controller.signal })
    ).rejects.toThrow('The operation was aborted.')
    expect(cancel).toHaveBeenCalled()
    expect(read).not.toHaveBeenCalled()
  })

  it('calls onComplete and cleans up listener on normal completion', async () => {
    const controller = new AbortController()
    vi.mocked(fetchWithPolicy).mockResolvedValue(createStreamResponse())

    vi.spyOn(TextDecoder.prototype, 'decode').mockReturnValueOnce('').mockReturnValueOnce('')

    const onComplete = vi.fn()
    const removeSpy = vi.spyOn(controller.signal, 'removeEventListener')

    await streamSse(
      'http://localhost/sse',
      {},
      {
        signal: controller.signal,
        onComplete,
      }
    )

    expect(onComplete).toHaveBeenCalledOnce()
    expect(removeSpy).toHaveBeenCalledWith('abort', expect.any(Function))
    expect(controller.signal.aborted).toBe(false)
  })

  it('正常完成时调用 onOpen 回调', async () => {
    vi.mocked(fetchWithPolicy).mockResolvedValue(createStreamResponse())
    vi.spyOn(TextDecoder.prototype, 'decode').mockReturnValue('')

    const onOpen = vi.fn()
    await streamSse('http://localhost/sse', {}, { onOpen })
    expect(onOpen).toHaveBeenCalledOnce()
  })

  it('fetchWithPolicy 抛错时 onOpen 不触发', async () => {
    vi.mocked(fetchWithPolicy).mockRejectedValue(new Error('404 not found'))

    const onOpen = vi.fn()
    await expect(streamSse('http://localhost/sse', {}, { onOpen })).rejects.toThrow('404 not found')
    expect(onOpen).not.toHaveBeenCalled()
  })

  it('会在读取结束后 flush 解码器并交给解析器处理', async () => {
    vi.mocked(fetchWithPolicy).mockResolvedValue(createStreamResponse())

    const decodeSpy = vi
      .spyOn(TextDecoder.prototype, 'decode')
      .mockReturnValueOnce('data: hel')
      .mockReturnValueOnce('lo\n\n')

    const onMessage = vi.fn()
    await streamSse('http://localhost/sse', {}, { onMessage })

    expect(decodeSpy).toHaveBeenCalledTimes(2)
    expect(decodeSpy.mock.calls[1]).toEqual([])
    expect(onMessage).toHaveBeenCalledWith({
      data: 'hello',
      event: undefined,
      id: undefined,
      retry: undefined,
    })
  })
})
