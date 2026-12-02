import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import type { ModelWorld } from '@/features/settings/models/modelRules'
import ModelPickerSheet from './ModelPickerSheet.vue'
import { model } from './agentPages.testkit'

const world: ModelWorld = {
  entries: [],
  catalog: [model('grok-5', 'Grok 5'), model('claude-opus-5-5', 'Claude Opus 5.5')],
  machines: [],
  machinesLoaded: true,
}

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

const open = (props: { modelValue: string; emptyLabel?: string; emptyHint?: string }) => {
  wrapper = mount(ModelPickerSheet, {
    props: { open: true, world, ...props },
    attachTo: document.body,
  })
  return wrapper
}
const options = () => [...document.querySelectorAll<HTMLElement>('[role="option"]')]
const titles = () => options().map((o) => o.textContent?.replace(/无可用渠道.*/, '').trim())

describe('the model picker’s empty row', () => {
  it('lists only the models without it', () => {
    open({ modelValue: 'grok-5' })
    expect(titles()).toEqual(['Grok 5', 'Claude Opus 5.5'])
  })

  it('comes first under the label given and picks an empty id', async () => {
    const w = open({ modelValue: 'grok-5', emptyLabel: '默认（Grok 5）' })
    expect(titles()).toEqual(['默认（Grok 5）', 'Grok 5', 'Claude Opus 5.5'])
    expect(options()[0]!.getAttribute('aria-selected')).toBe('false')
    options()[0]!.click()
    await w.vm.$nextTick()
    expect(w.emitted('update:modelValue')).toEqual([['']])
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('says under the label what the empty choice does, when told', () => {
    open({ modelValue: '', emptyLabel: '跟随上次选用', emptyHint: '使用最近选择的模型' })
    expect(options()[0]!.textContent).toContain('使用最近选择的模型')
    expect(options()[1]!.textContent).not.toContain('使用最近选择的模型')
  })

  it('is the chosen row, and the tab stop, while the value is empty', () => {
    open({ modelValue: '', emptyLabel: '跟随会话模型' })
    expect(options().map((o) => o.getAttribute('aria-selected'))).toEqual([
      'true',
      'false',
      'false',
    ])
    expect(options().map((o) => o.getAttribute('tabindex'))).toEqual(['0', '-1', '-1'])
  })

  it('leaves a search to the models: no empty row, and no match says so', async () => {
    const w = open({ modelValue: '', emptyLabel: '跟随会话模型' })
    const search = document.querySelector<HTMLInputElement>('input[type="search"]')
    if (!search) throw new Error('no search box')
    search.value = 'claude'
    search.dispatchEvent(new Event('input'))
    await w.vm.$nextTick()
    expect(titles()).toEqual(['Claude Opus 5.5'])
    search.value = 'nothing-like-it'
    search.dispatchEvent(new Event('input'))
    await w.vm.$nextTick()
    expect(titles()).toEqual([])
    expect(document.body.textContent).toContain('没有匹配的模型')
  })
})
