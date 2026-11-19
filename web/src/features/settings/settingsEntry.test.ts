import { describe, expect, it } from 'vitest'
import { settingsEntry } from './settingsEntry'

const models = [
  { id: 'gpt-5', name: 'GPT-5' },
  { id: 'kimi', name: 'Kimi K3' },
]
const writer = { id: 'a1', name: '写作助手' }

describe('settingsEntry', () => {
  it('opens the saved Agent in use, named, in Agent mode', () => {
    expect(settingsEntry({ mode: 'agent', agent: writer, model: 'gpt-5', models })).toEqual({
      label: '编辑「写作助手」',
      short: '管理 Agent',
      section: 'agents',
      sub: ['a1'],
    })
  })

  it('opens the saved Agent even when its model is gone or unchosen', () => {
    for (const model of ['', 'deleted'])
      expect(settingsEntry({ mode: 'agent', agent: writer, model, models }).sub).toEqual(['a1'])
  })

  it('opens the model in use for the temporary Agent', () => {
    expect(settingsEntry({ mode: 'agent', model: 'kimi', models })).toEqual({
      label: '「Kimi K3」的设置',
      short: '管理模型',
      section: 'models',
      sub: ['kimi'],
    })
  })

  it('opens the model in use in Chat mode, a saved Agent selected or not', () => {
    for (const agent of [writer, undefined])
      expect(settingsEntry({ mode: 'chat', agent, model: 'gpt-5', models })).toEqual({
        label: '「GPT-5」的设置',
        short: '管理模型',
        section: 'models',
        sub: ['gpt-5'],
      })
  })

  it('leaves the model list when the model is not in it, or none is chosen', () => {
    for (const model of ['', 'deleted'])
      for (const mode of ['agent', 'chat'] as const)
        expect(settingsEntry({ mode, model, models })).toEqual({
          label: '模型设置',
          short: '管理模型',
          section: 'models',
          sub: [],
        })
    expect(settingsEntry({ mode: 'chat', model: 'gpt-5', models: [] }).sub).toEqual([])
  })
})
