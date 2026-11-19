import { describe, expect, it, vi } from 'vitest'
import { fetchContainerDetail } from '@/features/container-inspector'
import { buildTerminalWebSocketUrl, preflightTerminal } from './terminalApi'

vi.mock('@/features/container-inspector', () => ({
  fetchContainerDetail: vi.fn(),
}))

describe('terminalApi', () => {
  it('builds a protected WebSocket URL with encoded identity and dimensions', () => {
    const url = buildTerminalWebSocketUrl('container/id', 120, 32, {
      origin: 'https://devops.example',
      href: 'https://devops.example/chat',
    } as Location)
    expect(url).toBe(
      'ws://localhost:52538/api/v1/containers/container%2Fid/terminal?cols=120&rows=32'
    )
  })

  it('preflights ownership/auth through HTTP and rejects stopped containers', async () => {
    vi.mocked(fetchContainerDetail).mockResolvedValueOnce({ state: 'running' } as never)
    await expect(preflightTerminal('running')).resolves.toBeUndefined()

    vi.mocked(fetchContainerDetail).mockResolvedValueOnce({ state: 'exited' } as never)
    await expect(preflightTerminal('stopped')).rejects.toThrow('not running')
  })
})
