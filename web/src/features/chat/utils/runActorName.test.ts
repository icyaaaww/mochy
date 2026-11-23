import { describe, expect, it } from 'vitest'
import { modelActivityName, runActorName } from './runActorName'
const agents = [{ id: 'code', name: '代码助手' }]
const models = [{ id: 'claude-id', catalogId: 'mdl_claude', name: 'Claude Sonnet' }]
describe('run actor name', () => {
  it('uses the active saved Agent name, including the name sent by the backend', () => {
    expect(runActorName({ mode: 'agent', agent: 'code', model: 'claude-id' }, agents, models)).toBe(
      '代码助手'
    )
    expect(
      runActorName({ mode: 'agent', agent: 'code', agent_name: '服务端名称' }, agents, models)
    ).toBe('服务端名称')
    expect(runActorName({ mode: 'agent' }, agents, models)).toBe('Agent')
  })
  it('uses the first model-name word for chat and falls back to AI', () => {
    expect(runActorName({ mode: 'chat', agent: 'code', model: 'claude-id' }, agents, models)).toBe(
      'Claude'
    )
    expect(runActorName({ mode: 'chat', model: 'mdl_claude' }, agents, models)).toBe('Claude')
    expect(runActorName({ model: 'other-model' }, agents, models)).toBe('AI')
    expect(
      runActorName({ mode: 'chat' }, agents, [{ id: 'no-catalog-id', name: 'Wrong Model' }])
    ).toBe('AI')
  })
})

describe('model activity name', () => {
  it.each([
    ['Claude Sonnet 4.6', 'Claude'],
    ['GPT-5.4', 'GPT'],
    ['DeepSeek_V4', 'DeepSeek'],
    ['Qwen—3.5', 'Qwen'],
    ['Gemini–3 Pro', 'Gemini'],
    ['模型－预览版', '模型'],
    ['Claude\u00a0Sonnet', 'Claude'],
    ['  Qwen3.5  ', 'Qwen3.5'],
    ['—无法拆出的完整名称', '—无法拆出的完整名称'],
    ['🤖 模型完整版', '🤖 模型完整版'],
    ['超长但没有分隔符的完整模型名称', '超长但没有分隔符的完整模型名称'],
    ['   ', 'AI'],
  ])('formats %s as %s', (name, expected) => {
    expect(modelActivityName(name)).toBe(expected)
  })
  it('does not use a model id or blank catalog name as the fallback', () => {
    expect(
      runActorName({ mode: 'chat', model: 'model-id' }, [], [{ id: 'model-id', name: '  ' }])
    ).toBe('AI')
    expect(runActorName({ mode: 'agent', agent_name: '  ' }, [], [])).toBe('Agent')
  })
})
