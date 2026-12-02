import type { ImageCapabilities, ModelModalities } from '@/shared/models/imageCapabilities'

// What GET /api/models lists, in the server's native shape: the fields the client
// reads for image badges, Agent filtering, the image-params control and uploads.
export interface DemoModel {
  id: string
  key: string
  name: string
  description: string
  position: number
  version: number
  priority: { enabled: boolean }
  context_window?: number
  thinking_levels: string[]
  modalities: ModelModalities
  supports_tools: boolean
  official_image_capabilities?: ImageCapabilities
}

const model = (
  key: string,
  name: string,
  position: number,
  fields: Partial<DemoModel> & Pick<DemoModel, 'modalities' | 'supports_tools'>
): DemoModel => ({
  id: key,
  key,
  name,
  description: '',
  position,
  version: 1,
  priority: { enabled: false },
  thinking_levels: [],
  ...fields,
})

export const MODELS: DemoModel[] = [
  model('claude', 'Claude Sonnet', 0, {
    context_window: 200_000,
    thinking_levels: ['off', 'low', 'medium', 'high'],
    modalities: { in: ['text', 'image'], out: ['text'] },
    supports_tools: true,
  }),
  model('text-only', 'DeepSeek Chat', 1, {
    context_window: 128_000,
    modalities: { in: ['text'], out: ['text'] },
    supports_tools: true,
  }),
  model('gpt-image', 'GPT Image', 2, {
    modalities: { in: ['text', 'image'], out: ['image'] },
    supports_tools: false,
    official_image_capabilities: {
      aspect_ratios: ['1:1', '3:2', '2:3', '16:9', '9:16'],
      qualities: ['low', 'medium', 'high'],
      backgrounds: ['opaque', 'transparent'],
      max_n: 4,
      max_input_images: 4,
    },
  }),
  model('imagen', 'Imagen', 3, {
    modalities: { in: ['text'], out: ['image'] },
    supports_tools: false,
    official_image_capabilities: {
      aspect_ratios: ['1:1', '16:9', '9:16', '4:3', '3:4'],
      resolutions: ['1K', '2K'],
      max_n: 4,
      max_input_images: 0,
    },
  }),
  model('gemini-image', 'Gemini Image', 4, {
    context_window: 32_768,
    modalities: { in: ['text', 'image'], out: ['text', 'image'] },
    supports_tools: false,
    official_image_capabilities: {
      aspect_ratios: ['1:1', '16:9'],
      resolutions: ['1K', '2K', '4K'],
      max_input_images: 3,
    },
  }),
]

export const findModel = (key: string | undefined) => MODELS.find((m) => m.key === key)

export const DEFAULT_MODEL = 'claude'

export const TOOL_GROUPS = ['web', 'runner', 'image']

const STAMP = '2026-11-20T08:00:00Z'

export interface AgentSpec {
  name: string
  description: string
  instructions: string
  model: string
  image_model?: string
  thinking: string
  mode: 'agent'
  tool_groups: string[]
  skills: string[]
}

export interface AgentRecord {
  id: string
  kind: 'custom'
  version: number
  read_only: false
  spec: AgentSpec
  created_at: string
  updated_at: string
}

export const PRESET_ID = 'demo-agent-preset'

export const initialAgents = (): AgentRecord[] => [
  {
    id: PRESET_ID,
    kind: 'custom',
    version: 1,
    read_only: false,
    spec: {
      name: '画图助手',
      description: '按描述出图，再检查构图',
      instructions:
        '先理解用户想要的画面，用 generate_image 出图，必要时用 Read 读取图片的 attachment:/ 引用检查结果。',
      model: 'claude',
      image_model: 'gpt-image',
      thinking: '',
      mode: 'agent',
      tool_groups: ['web', 'image'],
      skills: [],
    },
    created_at: STAMP,
    updated_at: STAMP,
  },
]

export const DEFAULT_CONFIG = {
  model: DEFAULT_MODEL,
  thinking: '',
  instructions: '',
  tool_groups: ['web', 'runner'],
  skills: [] as string[],
}

export const SKILLS = [{ name: 'writing', description: '把草稿改写成清楚的中文' }]

// The deployment's own channel: it serves every model, so none is shown as unusable.
export const OFFICIAL_CHANNEL = {
  id: 'demo-official',
  name: '演示渠道',
  label: '演示',
  models: MODELS.map((m) => m.key),
  balance: null,
  position: null,
}

export const CAPABILITIES = {
  form: 'single',
  identity: 'local',
  sandboxes: ['docker'],
  web_search: true,
  blob_public_url: false,
  cloud_space: false,
}

export const SEARCH_SETTINGS = {
  method: 'auto',
  model: '',
  provider: '',
  fetch_method: 'auto',
  fetch_provider: '',
  keys: {},
  deployment: '',
  deployment_fetch: '',
  providers: [],
  fetch_providers: [],
}
