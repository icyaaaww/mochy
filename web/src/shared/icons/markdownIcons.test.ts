import { afterEach, describe, expect, it } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { MdPreview } from 'md-editor-v3'
import { sanitizeMarkdownHtml } from '@/shared/lib/markdownSanitizer'
import { markdownIcons } from './markdownIcons'

describe('markdown icons', () => {
  let wrapper: VueWrapper | undefined
  afterEach(() => wrapper?.unmount())

  it.each(Object.entries(markdownIcons))('%s is a Hugeicons svg md-editor can size', (_, svg) => {
    const root = document.createElement('div')
    root.innerHTML = svg as string
    const el = root.firstElementChild
    expect(el?.tagName.toLowerCase()).toBe('svg')
    expect(el?.getAttribute('class')).toBe('md-editor-icon')
    expect(el?.getAttribute('data-icon-library')).toBe('hugeicons')
    expect(el?.querySelector('path')?.getAttribute('stroke-width')).toBe('1.5')
    expect(root.querySelector('[key]')).toBeNull()
  })

  it('replaces the Lucide copy icon on rendered code blocks, through the sanitizer', async () => {
    wrapper = mount(MdPreview, {
      props: {
        id: 'icons-test',
        modelValue: '```ts\nconst a = 1\n```',
        sanitize: sanitizeMarkdownHtml,
        customIcon: markdownIcons,
      },
      attachTo: document.body,
    })
    await flushPromises()
    const button = wrapper.element.querySelector('.md-editor-copy-button')
    expect(button?.getAttribute('data-is-icon')).toBe('true')
    expect(button?.querySelector('svg')?.getAttribute('data-icon-library')).toBe('hugeicons')
    expect(wrapper.element.querySelector('[class*="lucide"]')).toBeNull()
  })
})
