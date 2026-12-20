import { describe, expect, it } from 'vitest'
import type { Agent, AgentConfiguration } from '@/features/agent'
import type { CatalogModel, Provider } from '@/features/provider'
import type { ModelWorld } from '../models/modelRules'
import {
  agentSummary,
  agentWarning,
  draftOf,
  memoryRowsOf,
  modelNameOf,
  nameProblem,
  requestOf,
  thinkingOn,
} from './agentRules'

const model = (id: string, over: Partial<CatalogModel> = {}): CatalogModel => ({
  id,
  name: id.toUpperCase(),
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})
const channel = (models: string[], over: Partial<Provider> = {}): Provider => ({
  id: 'p1',
  name: 'AiHubMix',
  enabled: true,
  executionMode: 'server',
  machineId: '',
  inlineImages: false,
  baseUrl: 'https://aihubmix.com/v1',
  hasApiKey: true,
  supportedFormats: ['openai'],
  endpoints: {},
  bindings: models.map((modelId) => ({ modelId, supportedFormats: ['openai'] })),
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})
// Two models; only the second has a channel to send through.
const world = (over: Partial<ModelWorld> = {}): ModelWorld => ({
  entries: [{ id: 'p1', provider: channel(['claude']) }],
  catalog: [
    model('grok'),
    model('claude', { officialThinkingLevels: ['low', 'medium', 'high', 'xhigh', 'max'] }),
  ],
  machines: [],
  machinesLoaded: true,
  ...over,
})
const agent = (over: Partial<Agent> = {}): Agent => ({
  id: 'a1',
  version: 1,
  name: '代码助手',
  description: '读代码',
  system_prompt: '先读代码再动手。',
  model: 'claude',
  thinking: 'auto',
  tools: ['runner'],
  skills: ['review'],
  created_at: '',
  updated_at: '',
  ...over,
})
const defaults: AgentConfiguration = {
  model: 'grok',
  thinking: 'medium',
  system_prompt: '你是一个有帮助的助手。',
  tools: ['web', 'runner'],
  skills: [],
}

describe('a new agent', () => {
  it('starts on the first model that can send now, not the server default model', () => {
    expect(draftOf(world(), undefined, defaults).model).toBe('claude')
  })

  it('takes the rest of the default configuration', () => {
    expect(draftOf(world(), undefined, defaults)).toEqual({
      name: '',
      description: '',
      system_prompt: '你是一个有帮助的助手。',
      model: 'claude',
      image_model: '',
      thinking: 'medium',
      tools: ['web', 'runner'],
      skills: [],
      memory_sections: [],
      envPolicy: 'default',
    })
  })

  it('starts on the first model when none can send, and empty only with no models', () => {
    expect(draftOf(world({ entries: [] }), undefined, defaults).model).toBe('grok')
    expect(draftOf(world({ entries: [], catalog: [] }), undefined, null).model).toBe('')
  })

  it('thinks at the default level when the configuration has not loaded', () => {
    const d = draftOf(world(), undefined, null)
    expect(d).toMatchObject({ thinking: 'high', tools: [], skills: [], system_prompt: '' })
  })

  it('does not share its lists with the defaults', () => {
    const d = draftOf(world(), undefined, defaults)
    d.tools.push('s3')
    expect(defaults.tools).toEqual(['web', 'runner'])
  })
})

describe('an existing agent', () => {
  it('is edited as saved', () => {
    expect(draftOf(world(), agent(), defaults)).toEqual({
      name: '代码助手',
      description: '读代码',
      system_prompt: '先读代码再动手。',
      model: 'claude',
      image_model: '',
      thinking: 'auto',
      tools: ['runner'],
      skills: ['review'],
      memory_sections: [],
      envPolicy: 'default',
    })
  })

  it('edits its memory sections on a list of its own', () => {
    const saved = agent({ memory_sections: ['work', 'home'] })
    const d = draftOf(world(), saved, defaults)
    expect(d.memory_sections).toEqual(['work', 'home'])
    d.memory_sections.pop()
    expect(saved.memory_sections).toEqual(['work', 'home'])
  })

  it('saved without a model shows none until one is chosen', () => {
    expect(draftOf(world(), agent({ model: undefined }), defaults).model).toBe('')
  })

  it('saved before levels reads none as high and a switch as off or high', () => {
    expect(draftOf(world(), agent({ thinking: null }), defaults).thinking).toBe('high')
    expect(draftOf(world(), agent({ thinking: false as never }), defaults).thinking).toBe('off')
  })

  it('without tools or skills edits empty lists', () => {
    const d = draftOf(world(), agent({ tools: undefined, skills: undefined }), defaults)
    expect(d).toMatchObject({ tools: [], skills: [] })
  })
})

describe('saving', () => {
  it('sends the name trimmed and every field, leaving an empty image model out', () => {
    const d = { ...draftOf(world(), agent(), defaults), name: '  代码助手 2 ' }
    expect(requestOf(d)).toEqual({
      name: '代码助手 2',
      description: d.description,
      system_prompt: d.system_prompt,
      model: d.model,
      thinking: d.thinking,
      tools: d.tools,
      skills: d.skills,
      memory_sections: [],
      envPolicy: 'default',
    })
  })

  it('always sends the memory sections, [] when none are chosen, so none are kept by omission', () => {
    const chosen = draftOf(world(), agent({ memory_sections: ['work'] }), defaults)
    expect(requestOf(chosen).memory_sections).toEqual(['work'])
    requestOf(chosen).memory_sections?.push('home')
    expect(chosen.memory_sections).toEqual(['work'])
    const none = draftOf(world(), agent(), defaults)
    expect(requestOf(none).memory_sections).toEqual([])
  })

  it('sends a chosen image model', () => {
    const d = { ...draftOf(world(), agent(), defaults), image_model: 'gpt-image' }
    expect(requestOf(d).image_model).toBe('gpt-image')
  })

  it('needs a name, unique among the agents but its own', () => {
    const agents = [agent(), agent({ id: 'a2', name: '调研' })]
    expect(nameProblem('  ', agents)).toBe('请填写名称')
    expect(nameProblem('调研', agents)).toBe('已有同名 Agent')
    expect(nameProblem(' 调研 ', agents, 'a1')).toBe('已有同名 Agent')
    expect(nameProblem('调研', agents, 'a2')).toBe('')
    expect(nameProblem('写作', agents)).toBe('')
  })
})

describe('memory section rows', () => {
  const listed = [
    { name: 'go-infra', description: 'Go 工具链与部署' },
    { name: 'work-mochy', description: 'Mochy 项目的架构约定与进度' },
  ]

  it('lists the sections in the server order, then the chosen ones it no longer has', () => {
    expect(memoryRowsOf(listed, ['old-name', 'work-mochy'])).toEqual([
      { name: 'go-infra', description: 'Go 工具链与部署', missing: false },
      { name: 'work-mochy', description: 'Mochy 项目的架构约定与进度', missing: false },
      { name: 'old-name', description: '', missing: true },
    ])
  })

  it('with no sections, keeps only the missing chosen ones', () => {
    expect(memoryRowsOf([], [])).toEqual([])
    expect(memoryRowsOf([], ['gone'])).toEqual([{ name: 'gone', description: '', missing: true }])
  })

  it('while the list is unknown, shows the chosen ones without calling them missing', () => {
    const chosen = [{ name: 'work', description: '', missing: false }]
    expect(memoryRowsOf(undefined, ['work'])).toEqual(chosen)
    expect(memoryRowsOf(null, ['work'])).toEqual(chosen)
  })
})

describe("an agent's row", () => {
  it('names the model, how hard it thinks and how many tools', () => {
    const a = { model: 'claude', thinking: 'auto', tools: ['web', 'runner', 's3'] }
    expect(agentSummary(world(), a)).toBe('CLAUDE · 思考 auto · 3 个工具')
  })

  it('says the level the model will use, by its word', () => {
    expect(thinkingOn(world(), 'claude', 'off')).toBe('low')
    expect(thinkingOn(world(), 'claude', null)).toBe('high')
    expect(agentSummary(world(), { model: 'claude', thinking: 'xhigh', tools: [] })).toBe(
      'CLAUDE · 思考 xhigh'
    )
  })

  it('leaves out thinking for a model with no levels, and tools when there are none', () => {
    expect(agentSummary(world(), { model: 'grok', thinking: 'high', tools: [] })).toBe('GROK')
  })

  it('names a model the list does not have by its ID', () => {
    expect(modelNameOf(world(), 'gone-1')).toBe('gone-1')
  })

  it('warns as the model list does, after the model name while it is listed', () => {
    expect(agentWarning(world(), 'claude')).toBe('')
    expect(agentWarning(world(), 'grok')).toBe('GROK · 无可用渠道')
  })

  it('a deleted model asks for another', () => {
    expect(agentWarning(world(), 'gone-1')).toBe('模型已删除，请重新选择')
  })

  it('no model asks for one', () => {
    expect(agentWarning(world(), '')).toBe('未选择模型，请选择')
  })

  it('a channel that cannot send now is a warning too', () => {
    const p = channel(['claude'], { executionMode: 'machine', machineId: 'gone' })
    expect(agentWarning(world({ entries: [{ id: 'p1', provider: p }] }), 'claude')).toBe(
      'CLAUDE · 「AiHubMix」不可用'
    )
  })
})
