import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { describe, expect, it } from 'vitest'
import BrandMark, { type BrandArt } from './BrandMark.vue'

const flat: BrandArt = {
  svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="1 1 46 46" data-avatar-viewbox="-2 -2 52 52"><path fill="currentColor" d="M0 0h48v48z"/></svg>',
}
const gradient: BrandArt = {
  svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" data-avatar-viewbox="-2 -2 52 52"><defs><linearGradient id="mb-x-g0"><stop stop-color="#08B962"/></linearGradient></defs><path fill="url(#mb-x-g0)" d="M0 0h48v48z"/></svg>',
}

const svgOf = (art: BrandArt, context: 'tile' | 'avatar') =>
  mount(BrandMark, { props: { art, context } }).element as SVGSVGElement

describe('BrandMark', () => {
  it('frames the mark for a channel tile or for a circle', () => {
    expect(svgOf(flat, 'tile').getAttribute('viewBox')).toBe('1 1 46 46')
    expect(svgOf(flat, 'avatar').getAttribute('viewBox')).toBe('-2 -2 52 52')
  })

  it('draws the file inline, hidden from assistive tech', () => {
    const svg = svgOf(flat, 'avatar')
    expect(svg.getAttribute('aria-hidden')).toBe('true')
    expect(svg.querySelector('path')?.getAttribute('fill')).toBe('currentColor')
    expect(svg.querySelector('svg')).toBeNull()
  })

  it('gives every mark on the page its own gradient ids, and points its paint at them', () => {
    const page = mount(
      defineComponent({
        render: () => [
          h(BrandMark, { art: gradient, context: 'tile' }),
          h(BrandMark, { art: gradient, context: 'avatar' }),
        ],
      })
    )
    const marks = page.findAllComponents(BrandMark).map((m) => m.element as SVGSVGElement)
    const ids = marks.map((svg) => svg.querySelector('[id]')?.id)
    expect(new Set(ids).size).toBe(2)
    marks.forEach((svg, i) => {
      expect(ids[i]).toMatch(/-mb-x-g0$/)
      expect(svg.querySelector('[fill^="url("]')?.getAttribute('fill')).toBe(`url(#${ids[i]})`)
    })
  })

  it('sits on paper, with an edge only on a channel tile', () => {
    const tile = svgOf(flat, 'tile').style
    expect(tile.backgroundColor).toBe('var(--brand-paper-tile)')
    expect(tile.boxShadow).toBe('var(--brand-paper-edge)')
    expect(tile.color).toBe('var(--brand-mono-fg)')
    const circle = svgOf(flat, 'avatar').style
    expect(circle.backgroundColor).toBe('var(--brand-paper-im)')
    expect(circle.boxShadow).toBe('')
  })

  it('keeps a brand on its own ground and ink, with no edge even on a tile', () => {
    const own = { ...flat, ground: 'var(--brand-kimi-ground)', ink: 'var(--brand-kimi-fg)' }
    for (const context of ['tile', 'avatar'] as const) {
      const style = svgOf(own, context).style
      expect(style.backgroundColor).toBe('var(--brand-kimi-ground)')
      expect(style.color).toBe('var(--brand-kimi-fg)')
      expect(style.boxShadow).toBe('')
    }
  })
})
