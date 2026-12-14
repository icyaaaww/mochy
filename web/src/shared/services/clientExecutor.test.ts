import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const baseMock = vi.hoisted(() => ({
  origin: 'https://app.example.com',
  authEnabled: true,
  originListener: null as ((origin: string) => void) | null,
  notifyUnauthorized: vi.fn(),
}))

vi.mock('@/shared/api/base', () => ({
  getRuntimeApiOrigin: () => baseMock.origin,
  getRuntimeWebSocketUrl: (path: string) => `${baseMock.origin.replace(/^http/, 'ws')}${path}`,
  get isAuthEnabled() {
    return baseMock.authEnabled
  },
  notifyUnauthorized: baseMock.notifyUnauthorized,
  onRuntimeApiOriginChange: (listener: (origin: string) => void) => {
    baseMock.originListener = listener
    return () => {
      baseMock.originListener = null
    }
  },
}))

class FakeWebSocket {
  static instances: FakeWebSocket[] = []

  readonly url: string
  readyState = 0
  bufferedAmount = 0
  binaryType = 'blob'
  sent: (string | ArrayBufferLike | Blob | ArrayBufferView)[] = []
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null

  constructor(url: string | URL) {
    this.url = String(url)
    FakeWebSocket.instances.push(this)
  }

  send(data: string | ArrayBufferLike | Blob | ArrayBufferView): void {
    this.sent.push(data)
  }

  close(): void {
    if (this.readyState === 3) return
    this.readyState = 3
    this.onclose?.()
  }

  open(): void {
    this.readyState = 1
  }

  receive(data: string | ArrayBuffer): void {
    this.onmessage?.({ data } as MessageEvent)
  }
}

class FakeBroadcastChannel {
  static instances: FakeBroadcastChannel[] = []

  onmessage: ((event: MessageEvent) => void) | null = null
  posted: unknown[] = []

  constructor(readonly name: string) {
    FakeBroadcastChannel.instances.push(this)
  }

  postMessage(message: unknown): void {
    this.posted.push(message)
  }

  close(): void {}
}

const REQUEST_ID = '00112233-4455-6677-8899-aabbccddeeff'

const uuidBytes = (uuid: string): Uint8Array => {
  const hex = uuid.replaceAll('-', '')
  return Uint8Array.from({ length: 16 }, (_, index) =>
    Number.parseInt(hex.slice(index * 2, index * 2 + 2), 16)
  )
}

const requestBodyFrame = (body: number[]): ArrayBuffer => {
  const frame = new Uint8Array(17 + body.length)
  frame[0] = 1
  frame.set(uuidBytes(REQUEST_ID), 1)
  frame.set(body, 17)
  return frame.buffer
}

const parseJsonFrames = (webSocket: FakeWebSocket): Record<string, unknown>[] =>
  webSocket.sent
    .filter((frame): frame is string => typeof frame === 'string')
    .map((frame) => JSON.parse(frame) as Record<string, unknown>)

const receiveReady = (webSocket: FakeWebSocket): string => {
  const instanceId = new URL(webSocket.url).searchParams.get('client_instance_id')!
  webSocket.open()
  webSocket.receive(
    JSON.stringify({
      type: 'ready',
      executor_id: 'executor-1',
      client_instance_id: instanceId,
      lease_expires_in_seconds: 90,
      max_concurrency: 4,
      max_chunk_bytes: 65_536,
    })
  )
  return instanceId
}

describe('clientExecutor', () => {
  beforeEach(() => {
    vi.stubEnv('VITE_ENABLE_CLIENT_EXECUTOR', 'true')
    vi.stubEnv('VITE_ALLOW_UNAUTHENTICATED_CLIENT_EXECUTOR', 'false')
    vi.resetModules()
    sessionStorage.clear()
    FakeWebSocket.instances = []
    FakeBroadcastChannel.instances = []
    baseMock.origin = 'https://app.example.com'
    baseMock.authEnabled = true
    baseMock.originListener = null
    baseMock.notifyUnauthorized.mockClear()
    vi.stubGlobal('WebSocket', FakeWebSocket)
    vi.stubGlobal('BroadcastChannel', FakeBroadcastChannel)
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(async () => {
    const executor = await import('./clientExecutor')
    executor.stopClientExecutor()
    vi.useRealTimers()
    vi.unstubAllGlobals()
    // The pool shares one process's env between files: a flag left on makes the next
    // file that loads clientExecutor read isAuthEnabled from its own partial mock.
    vi.unstubAllEnvs()
  })

  it('keeps a per-tab instance ID in sessionStorage and an executor ID only after ready', async () => {
    const executor = await import('./clientExecutor')
    const beforeReady = executor.getClientExecutorContext()

    executor.startClientExecutor()
    const webSocket = FakeWebSocket.instances[0]!
    const instanceId = receiveReady(webSocket)

    expect(beforeReady).toEqual({ clientInstanceId: instanceId })
    expect(sessionStorage.getItem('eino_client_executor_instance_id')).toBe(instanceId)
    expect(executor.getClientExecutorContext()).toEqual({
      clientInstanceId: instanceId,
      clientExecutorId: 'executor-1',
    })
    expect(webSocket.url).toBe(
      `wss://app.example.com/api/v1/client-executors/ws?client_instance_id=${instanceId}`
    )
  })

  it.each([
    ['the feature flag is disabled', false, true],
    ['authentication is disabled', true, false],
  ])('does not start when %s', async (_case, flagEnabled, authEnabled) => {
    vi.stubEnv('VITE_ENABLE_CLIENT_EXECUTOR', flagEnabled ? 'true' : 'false')
    baseMock.authEnabled = authEnabled
    vi.resetModules()
    const executor = await import('./clientExecutor')

    executor.startClientExecutor()

    expect(executor.isClientExecutorEnabled).toBe(false)
    expect(executor.getClientExecutorContext()).toEqual({})
    expect(sessionStorage.getItem('eino_client_executor_instance_id')).toBeNull()
    expect(FakeWebSocket.instances).toHaveLength(0)
  })

  it('still signs out older tabs when this build has no executor or lease', async () => {
    vi.stubEnv('VITE_ENABLE_CLIENT_EXECUTOR', 'false')
    const executor = await import('./clientExecutor')
    await executor.revokeClientExecutor()
    await executor.revokeClientExecutor({ broadcast: false })
    expect(FakeBroadcastChannel.instances[0]?.posted).toEqual([{ type: 'logout' }])
    expect(FakeWebSocket.instances).toHaveLength(0)
    expect(sessionStorage.getItem('eino_client_executor_instance_id')).toBeNull()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('starts without authentication when the loopback debug flag is explicit', async () => {
    baseMock.authEnabled = false
    baseMock.origin = 'http://127.0.0.1:5175'
    vi.stubEnv('VITE_ALLOW_UNAUTHENTICATED_CLIENT_EXECUTOR', 'true')
    vi.resetModules()
    const executor = await import('./clientExecutor')

    executor.startClientExecutor()

    expect(executor.isClientExecutorEnabled).toBe(true)
    expect(FakeWebSocket.instances).toHaveLength(1)
    expect(FakeWebSocket.instances[0]!.url).toMatch(
      /^ws:\/\/127\.0\.0\.1:5175\/api\/v1\/client-executors\/ws/
    )
  })

  it('renews the HTTP lease every 30 seconds with the tab instance ID', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.mocked(fetch).mockResolvedValue(new Response(null, { status: 204 }))
    const executor = await import('./clientExecutor')
    executor.startClientExecutor()
    const instanceId = receiveReady(FakeWebSocket.instances[0]!)

    await vi.advanceTimersByTimeAsync(30_000)

    expect(fetchMock).toHaveBeenCalledWith(
      'https://app.example.com/api/v1/client-executors/executor-1/lease',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        body: JSON.stringify({ client_instance_id: instanceId }),
      })
    )
  })

  it('streams request and response bytes without browser credentials or redirects', async () => {
    let requestInit: RequestInit | undefined
    vi.mocked(fetch).mockImplementation(async (_url, init) => {
      requestInit = init
      return new Response(Uint8Array.from([7, 8, 9]), {
        status: 201,
        headers: { 'Content-Type': 'application/octet-stream' },
      })
    })
    const executor = await import('./clientExecutor')
    executor.startClientExecutor()
    const webSocket = FakeWebSocket.instances[0]!
    receiveReady(webSocket)

    webSocket.receive(
      JSON.stringify({
        type: 'execute_http',
        request_id: REQUEST_ID,
        method: 'POST',
        url: 'https://provider.example.com/v1/chat/completions',
        allowed_base_url: 'https://provider.example.com/v1',
        headers: { Authorization: ['Bearer secret'], 'Content-Type': ['application/json'] },
        timeout_ms: 5_000,
      })
    )
    expect(executor.activeExecutorRequests.value).toBe(1)
    webSocket.receive(requestBodyFrame([1, 2, 3]))
    webSocket.receive(JSON.stringify({ type: 'request_body_end', request_id: REQUEST_ID }))

    await vi.waitFor(() => expect(requestInit).toBeDefined())
    expect(Array.from(new Uint8Array(requestInit!.body as ArrayBuffer))).toEqual([1, 2, 3])
    expect(requestInit).toMatchObject({
      method: 'POST',
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
      referrerPolicy: 'no-referrer',
    })

    await vi.waitFor(() => {
      expect(parseJsonFrames(webSocket).map((frame) => frame.type)).toEqual([
        'http_response_start',
        'http_response_end',
      ])
    })
    expect(executor.activeExecutorRequests.value).toBe(0)
    const responseFrame = webSocket.sent.find(
      (frame) => typeof frame !== 'string' && new Uint8Array(frame as ArrayBuffer)[0] === 2
    ) as Uint8Array
    const responseBytes = new Uint8Array(responseFrame as unknown as ArrayBuffer)
    expect(Array.from(responseBytes.slice(1, 17))).toEqual(Array.from(uuidBytes(REQUEST_ID)))
    expect(Array.from(responseBytes.slice(17))).toEqual([7, 8, 9])
  })

  it('rejects unsafe targets before fetch and enforces ready concurrency', async () => {
    const fetchMock = vi.mocked(fetch).mockImplementation(
      (_url, init) =>
        new Promise((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () =>
            reject(new DOMException('Aborted', 'AbortError'))
          )
        })
    )
    const executor = await import('./clientExecutor')
    executor.startClientExecutor()
    const webSocket = FakeWebSocket.instances[0]!
    const instanceId = new URL(webSocket.url).searchParams.get('client_instance_id')!
    webSocket.open()
    webSocket.receive(
      JSON.stringify({
        type: 'ready',
        executor_id: 'executor-1',
        client_instance_id: instanceId,
        lease_expires_in_seconds: 90,
        max_concurrency: 1,
        max_chunk_bytes: 65_536,
      })
    )

    webSocket.receive(
      JSON.stringify({
        type: 'execute_http',
        request_id: REQUEST_ID,
        method: 'GET',
        url: 'https://attacker.example.com/steal',
        allowed_base_url: 'https://provider.example.com/v1',
        headers: {},
        timeout_ms: 0,
      })
    )
    expect(fetchMock).not.toHaveBeenCalled()
    expect(parseJsonFrames(webSocket).at(-1)).toMatchObject({
      type: 'error',
      code: 'CLIENT_FETCH_FAILED',
    })

    const firstId = '11111111-1111-1111-1111-111111111111'
    webSocket.receive(
      JSON.stringify({
        type: 'execute_http',
        request_id: firstId,
        method: 'GET',
        url: 'https://provider.example.com/v1/models',
        allowed_base_url: 'https://provider.example.com/v1',
        headers: {},
        timeout_ms: 0,
      })
    )
    webSocket.receive(
      JSON.stringify({
        type: 'execute_http',
        request_id: REQUEST_ID,
        method: 'GET',
        url: 'https://provider.example.com/v1/models',
        allowed_base_url: 'https://provider.example.com/v1',
        headers: {},
        timeout_ms: 0,
      })
    )
    expect(parseJsonFrames(webSocket).at(-1)).toMatchObject({
      type: 'error',
      code: 'executor_busy',
    })

    webSocket.receive(JSON.stringify({ type: 'cancel', request_id: firstId }))
    await vi.waitFor(() =>
      expect((fetchMock.mock.calls[0]![1]!.signal as AbortSignal).aborted).toBe(true)
    )
  })

  it('returns a generic failure code for browser CORS, DNS, TLS, or network failures', async () => {
    vi.mocked(fetch).mockRejectedValue(new TypeError('detail must not cross the bridge'))
    const executor = await import('./clientExecutor')
    executor.startClientExecutor()
    const webSocket = FakeWebSocket.instances[0]!
    receiveReady(webSocket)

    webSocket.receive(
      JSON.stringify({
        type: 'execute_http',
        request_id: REQUEST_ID,
        method: 'GET',
        url: 'https://provider.example.com/v1/models',
        allowed_base_url: 'https://provider.example.com/v1',
        headers: {},
        timeout_ms: 0,
      })
    )

    await vi.waitFor(() => {
      expect(parseJsonFrames(webSocket).at(-1)).toEqual({
        type: 'error',
        request_id: REQUEST_ID,
        code: 'CLIENT_FETCH_FAILED',
        message: 'The browser could not complete the provider request.',
      })
    })
  })

  it.each([
    [
      'URL credentials',
      'https://user:pass@provider.example.com/v1/models',
      'https://provider.example.com/v1',
    ],
    [
      'non-loopback HTTP',
      'http://provider.example.com/v1/models',
      'http://provider.example.com/v1',
    ],
    [
      'base path escape',
      'https://provider.example.com/v2/models',
      'https://provider.example.com/v1',
    ],
    [
      'different port',
      'https://provider.example.com:444/v1/models',
      'https://provider.example.com/v1',
    ],
  ])('rejects %s', async (_case, target, base) => {
    const { isAllowedClientFetchTarget } = await import('./clientExecutor')
    expect(isAllowedClientFetchTarget(target, base)).toBe(false)
  })

  it('allows HTTPS within the base path and loopback HTTP for local development', async () => {
    const { isAllowedClientFetchTarget } = await import('./clientExecutor')
    expect(
      isAllowedClientFetchTarget(
        'https://provider.example.com/v1/chat/completions',
        'https://provider.example.com/v1'
      )
    ).toBe(true)
    expect(
      isAllowedClientFetchTarget('http://127.0.0.1:11434/v1/models', 'http://127.0.0.1:11434/v1')
    ).toBe(true)
  })

  it('revokes the executor before logout and broadcasts logout to other tabs', async () => {
    const fetchMock = vi.mocked(fetch).mockResolvedValue(new Response(null, { status: 204 }))
    const executor = await import('./clientExecutor')
    executor.startClientExecutor()
    const instanceId = receiveReady(FakeWebSocket.instances[0]!)

    await executor.revokeClientExecutor()

    expect(fetchMock).toHaveBeenCalledWith(
      'https://app.example.com/api/v1/client-executors/executor-1',
      expect.objectContaining({
        method: 'DELETE',
        body: JSON.stringify({ client_instance_id: instanceId }),
        keepalive: true,
      })
    )
    expect(FakeBroadcastChannel.instances[0]!.posted).toContainEqual({ type: 'logout' })
  })

  it.each(['cancel', 'disconnect', 'stop'] as const)(
    'clears active request count on %s',
    async (action) => {
      const executor = await import('./clientExecutor')
      executor.startClientExecutor()
      const socket = FakeWebSocket.instances[0]
      if (!socket) throw new Error('Executor did not open a socket')
      receiveReady(socket)
      socket.receive(
        JSON.stringify({
          type: 'execute_http',
          request_id: REQUEST_ID,
          method: 'POST',
          url: 'https://provider.example.com/v1/chat',
          allowed_base_url: 'https://provider.example.com/v1',
          headers: {},
          timeout_ms: 0,
        })
      )
      expect(executor.activeExecutorRequests.value).toBe(1)
      if (action === 'cancel')
        socket.receive(JSON.stringify({ type: 'cancel', request_id: REQUEST_ID }))
      else if (action === 'disconnect') socket.close()
      else executor.stopClientExecutor()
      expect(executor.activeExecutorRequests.value).toBe(0)
    }
  )

  it('reconnects after a bounded backoff when the socket closes', async () => {
    vi.useFakeTimers()
    const executor = await import('./clientExecutor')
    executor.startClientExecutor()
    const first = FakeWebSocket.instances[0]!
    first.close()

    expect(FakeWebSocket.instances).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(499)
    expect(FakeWebSocket.instances).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(FakeWebSocket.instances).toHaveLength(2)
  })
})
