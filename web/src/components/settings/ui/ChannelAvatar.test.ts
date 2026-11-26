import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import BrandMark, { type BrandArt } from '@/shared/ui/BrandMark.vue'
import { getModelIcon } from '@/shared/utils/modelIcons'
import logoMochy from '@/assets/logo_mochy.svg?raw'
import logoOpenRouter from '@/assets/logo_channel_openrouter.svg?raw'
import logoBailian from '@/assets/logo_channel_bailian.svg?raw'
import logoXai from '@/assets/logo_channel_xai.svg?raw'
import ChannelAvatar from './ChannelAvatar.vue'

interface Props {
  name: string
  baseUrl?: string
  presetId?: string
  official?: boolean
  size?: 'sm' | 'md' | 'lg'
}

const tile = (props: Props) => mount(ChannelAvatar, { props })
// The template's leading comment makes the mounted root a fragment in tests: read the tile itself.
const box = (props: Props) => tile(props).get('span')
const markOf = (props: Props) => tile(props).findComponent(BrandMark)
const artOf = (props: Props) => markOf(props).props('art') as BrandArt
const paintOf = (props: Props) => (markOf(props).element as SVGSVGElement).style

describe('ChannelAvatar', () => {
  it.each([
    ['sm', ['ms-avatar', 'ms-avatar-sm']],
    ['md', ['ms-avatar']],
    ['lg', ['ms-avatar', 'ms-avatar-lg']],
  ] as const)('draws the %s tile from its own size, not an outside override', (size, classes) => {
    expect(box({ name: 'x', size }).classes()).toEqual(classes)
  })

  it('is the 32px list tile when no size is given', () => {
    expect(box({ name: 'x' }).classes()).toEqual(['ms-avatar'])
  })

  it('is hidden from assistive tech, since its row names the channel', () => {
    expect(box({ name: 'x' }).attributes('aria-hidden')).toBe('true')
  })

  it('draws the site mark on the Mochy ground for the official channel, whatever its preset', () => {
    for (const presetId of [undefined, 'openai']) {
      const props = { name: 'Mochy', official: true, presetId }
      expect(artOf(props)).toEqual({
        svg: logoMochy,
        ground: 'var(--brand-mochy-ground)',
        ink: 'var(--brand-mochy-fg)',
      })
      expect(paintOf(props).backgroundColor).toBe('var(--brand-mochy-ground)')
      expect(paintOf(props).boxShadow).toBe('')
    }
  })

  it('keeps a channel that ships on its own ground there, with no edge', () => {
    const props = { name: 'OpenRouter', presetId: 'openrouter' }
    expect(artOf(props).svg).toBe(logoOpenRouter)
    expect(paintOf(props).backgroundColor).toBe('var(--brand-openrouter-ground)')
    expect(paintOf(props).color).toBe('var(--brand-openrouter-fg)')
    expect(paintOf(props).boxShadow).toBe('')
  })

  it("puts a vendor's channel on the tile paper, with the paper's edge", () => {
    const props = { name: 'OpenAI', presetId: 'openai' }
    expect(artOf(props)).toEqual(getModelIcon('gpt'))
    expect(paintOf(props).backgroundColor).toBe('var(--brand-paper-tile)')
    expect(paintOf(props).boxShadow).toBe('var(--brand-paper-edge)')
  })

  it("draws a platform's own mark where it is not its models' mark", () => {
    expect(artOf({ name: '阿里云百炼', presetId: 'alibaba-cn' }).svg).toBe(logoBailian)
    expect(artOf({ name: 'xAI', presetId: 'xai' }).svg).toBe(logoXai)
  })

  it.each([
    ['its address', { name: 'My relay', baseUrl: 'https://api.deepseek.com/v1' }, 'deepseek'],
    ['its name', { name: 'Moonshot', baseUrl: 'https://relay.example.com' }, 'kimi'],
    [
      'its name, past a preset it does not know',
      { name: 'Claude relay', presetId: 'nope' },
      'claude',
    ],
  ])('draws the model mark of a vendor that %s names', (_, props, vendor) => {
    expect(artOf(props)).toEqual(getModelIcon(vendor))
  })

  it('frames every mark for the tile, not the circle', () => {
    const props = { name: 'Mochy', official: true }
    const framing = (attr: string) => new RegExp(`\\s${attr}="([^"]*)"`).exec(logoMochy)?.[1]
    const viewBox = (markOf(props).element as SVGSVGElement).getAttribute('viewBox')
    expect(markOf(props).props('context')).toBe('tile')
    expect(viewBox).toBe(framing('viewBox'))
    expect(viewBox).not.toBe(framing('data-avatar-viewbox'))
  })

  it.each([
    ['nothing names a vendor', { name: 'my channel' }, 'M'],
    // A channel is a vendor or a gateway: "llama" in "Ollama" is a model family, not a vendor.
    ['only a model family does', { name: 'ollama', baseUrl: 'https://ollama.example.com' }, 'O'],
  ])('shows the first letter, capitalized, when %s', (_, props, letter) => {
    const w = tile(props)
    expect(w.findComponent(BrandMark).exists()).toBe(false)
    expect(w.text()).toBe(letter)
  })
})
