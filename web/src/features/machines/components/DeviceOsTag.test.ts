import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import DeviceOsTag from './DeviceOsTag.vue'

const tag = (os: string, arch: string) => mount(DeviceOsTag, { props: { os, arch } })
const glyph = (w: ReturnType<typeof tag>) => w.find('svg')

describe('DeviceOsTag', () => {
  it('names a Mac by its system and architecture, after the Apple mark', () => {
    const w = tag('darwin', 'arm64')
    expect(w.text()).toBe('macOS · arm64')
    expect(glyph(w).attributes('data-icon')).toBe('os-apple')
  })

  it('names a Windows computer after the Windows mark', () => {
    const w = tag('windows', 'amd64')
    expect(w.text()).toBe('Windows · amd64')
    expect(glyph(w).attributes('data-icon')).toBe('os-windows')
  })

  it('names Linux after the Linux mark', () => {
    const w = tag('linux', 'x86_64')
    expect(w.text()).toBe('Linux · x86_64')
    expect(glyph(w).attributes('data-icon')).toBe('os-linux')
  })

  it('shows a system it does not know as reported, without a mark', () => {
    const w = tag('freebsd', 'amd64')
    expect(w.text()).toBe('freebsd · amd64')
    expect(glyph(w).exists()).toBe(false)
  })

  it('leaves out a missing architecture and its separator', () => {
    expect(tag('darwin', '').text()).toBe('macOS')
  })

  it('draws nothing when neither the system nor the architecture is known', () => {
    expect(tag('', '').html()).not.toContain('<span')
  })

  it('draws every mark the same way: a 13px silhouette filled in the text colour, no outline', () => {
    for (const os of ['darwin', 'windows', 'linux']) {
      const svg = glyph(tag(os, 'arm64'))
      expect(svg.attributes()).toMatchObject({ width: '13', height: '13', fill: 'currentColor' })
      expect(svg.html()).not.toContain('stroke')
    }
  })

  it('keeps the mark out of the accessible name: the words say the system', () => {
    for (const os of ['darwin', 'windows', 'linux']) {
      expect(glyph(tag(os, 'arm64')).attributes('aria-hidden')).toBe('true')
    }
  })
})
