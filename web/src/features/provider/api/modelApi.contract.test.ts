import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { beforeEach, describe, expect, it, vi } from 'vitest'

// What the server's model list and built-in catalog answer, written by the model httpapi tests
// (-update-web-provider). A field renamed or dropped on either side fails here.
const responses = JSON.parse(
  readFileSync(join(process.cwd(), '../internal/model/httpapi/testdata/web-provider.json'), 'utf8')
) as Record<'models' | 'presets' | 'channels', unknown>

const get = vi.hoisted(() => vi.fn())
vi.mock('@/shared/api/base', () => ({ chatApiClient: { get } }))

import { fetchModelPresets, fetchModels } from './modelApi'

const DEFAULT_INSTRUCTIONS_TEMPLATE =
  '- Carry tasks through to completion rather than stopping partway through a multi-step request.\n- Use available tools directly to inspect, act, and verify instead of only describing planned steps.\n- Only pause to ask the user when genuinely blocked by ambiguity, missing inputs, or an irreversible or destructive action.'

describe('models as the server writes them', () => {
  beforeEach(() => get.mockReset())

  it('maps the list: a text model with its own settings, an image model, no official-only model', async () => {
    get.mockResolvedValueOnce({ data: responses.models })
    expect(await fetchModels()).toEqual([
      {
        id: 'model-a',
        catalogId: 'mdl_1',
        version: 3,
        name: 'model-a',
        description: 'The text model',
        providerPriorityEnabled: true,
        providerPriority: [{ providerId: 'ch_1', apiModelId: 'model-a-2026' }],
        contextWindow: 128000,
        maxOutput: 8192,
        compactionMode: 'custom',
        compactionThreshold: 90000,
        sweetCompactionThreshold: 108000,
        fullCompactionThreshold: 108000,
        effectiveCompactionThreshold: 90000,
        officialInstructionsTemplate: DEFAULT_INSTRUCTIONS_TEMPLATE,
        thinkingLevels: ['off', 'low', 'high'],
        officialThinkingLevels: null,
        modalities: { in: ['text'], out: ['text'] },
        supportsTools: true,
        officialImageCapabilities: null,
        position: 0,
        createdAt: '',
        updatedAt: '',
      },
      {
        id: 'gemini-nano-banana-2.1',
        catalogId: 'mdl_2',
        version: 1,
        name: 'gemini-nano-banana-2.1',
        description: '',
        providerPriorityEnabled: false,
        providerPriority: undefined,
        contextWindow: 128000,
        maxOutput: 8192,
        compactionMode: 'sweet',
        sweetCompactionThreshold: 108000,
        fullCompactionThreshold: 108000,
        effectiveCompactionThreshold: 108000,
        officialInstructionsTemplate: DEFAULT_INSTRUCTIONS_TEMPLATE,
        thinkingLevels: ['off', 'low', 'high'],
        officialThinkingLevels: ['low', 'medium', 'high'],
        modalities: { in: ['text'], out: ['text', 'image'] },
        supportsTools: false,
        officialImageCapabilities: expect.objectContaining({
          resolutions: ['1K', '2K', '4K'],
          max_n: 1,
          max_input_images: 14,
        }),
        position: 1,
        createdAt: '',
        updatedAt: '',
      },
    ])
  })

  it('maps the built-in catalog: a text preset and an image preset', async () => {
    get.mockResolvedValueOnce({ data: responses.presets })
    expect(await fetchModelPresets()).toEqual([
      {
        id: 'deepseek-v4-pro',
        name: 'DeepSeek V4 Pro',
        description: 'Advanced reasoning model',
        contextWindow: 1000000,
        sweetSpot: 400000,
        officialInstructionsTemplate: DEFAULT_INSTRUCTIONS_TEMPLATE,
        officialInstructionsTemplateDefault: true,
        officialThinkingLevels: ['off', 'low', 'high', 'max'],
        modalities: { in: null, out: ['text'] },
        supportsTools: true,
        officialImageCapabilities: null,
      },
      {
        id: 'gemini-nano-banana-3',
        name: 'Nano Banana 3',
        description: 'Gemini image generation and editing',
        contextWindow: 131072,
        sweetSpot: 96000,
        officialInstructionsTemplate: DEFAULT_INSTRUCTIONS_TEMPLATE,
        officialInstructionsTemplateDefault: true,
        officialThinkingLevels: ['minimal', 'medium', 'high'],
        modalities: { in: ['text', 'image'], out: ['text', 'image'] },
        supportsTools: false,
        officialImageCapabilities: expect.objectContaining({
          resolutions: ['1K', '2K', '4K'],
          max_n: 1,
          max_input_images: 14,
        }),
      },
    ])
  })
})
