import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { beforeEach, describe, expect, it, vi } from 'vitest'

// What the server's channel list answers, written by the model httpapi tests
// (-update-web-provider). A field renamed or dropped on either side fails here.
const responses = JSON.parse(
  readFileSync(join(process.cwd(), '../internal/model/httpapi/testdata/web-provider.json'), 'utf8')
) as Record<'models' | 'presets' | 'channels', unknown>

const get = vi.hoisted(() => vi.fn())
vi.mock('@/shared/api/base', () => ({ chatApiClient: { get } }))

import { fetchProviders } from './providerApi'

describe('channels as the server writes them', () => {
  beforeEach(() => get.mockReset())

  it('maps a server channel with a bound model, one the browser calls, and a disabled one on a machine', async () => {
    get.mockResolvedValueOnce({ data: responses.channels })
    expect(await fetchProviders()).toEqual([
      {
        id: 'ch_1',
        channelId: 'ch_1',
        version: 1,
        name: 'ch_1',
        enabled: true,
        executionMode: 'server',
        machineId: '',
        inlineImages: false,
        baseUrl: 'https://api.example.com/v1',
        hasApiKey: true,
        supportedFormats: ['openai'],
        endpoints: {},
        bindings: [{ modelId: 'model-a', overrideApiId: 'model-a-2026', supportedFormats: [] }],
        position: 0,
        createdAt: '',
        updatedAt: '',
      },
      {
        id: 'ch_3',
        channelId: 'ch_3',
        version: 1,
        name: 'in-browser',
        enabled: true,
        executionMode: 'client',
        machineId: '',
        inlineImages: true,
        baseUrl: 'http://localhost:8080/v1',
        hasApiKey: false,
        supportedFormats: ['openai'],
        endpoints: {},
        bindings: [],
        position: 1,
        createdAt: '',
        updatedAt: '',
      },
      {
        id: 'ch_2',
        channelId: 'ch_2',
        version: 2,
        name: 'on-machine',
        enabled: false,
        executionMode: 'machine',
        machineId: 'm_1',
        inlineImages: false,
        baseUrl: 'http://localhost:11434/v1',
        hasApiKey: false,
        supportedFormats: ['openai'],
        endpoints: {
          openai: { mode: 'full', url: 'http://localhost:11434/v1/chat/completions' },
        },
        bindings: [{ modelId: '', overrideApiId: 'local-model', supportedFormats: [] }],
        position: 2,
        createdAt: '',
        updatedAt: '',
        routingPolicy: { slowTtftSec: 20 },
      },
    ])
  })
})
