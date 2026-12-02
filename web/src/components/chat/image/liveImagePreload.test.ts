import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { decodeLiveImage, resetLiveImages } from './liveImagePreload'

// jsdom fetches no images and has no HTMLImageElement.decode: each test gives the
// pictures it decodes a size and settles them by hand.
type Decode = { src: string; resolve: () => void; reject: () => void }
let decodes: Decode[] = []

function stubDecode(width = 1024, height = 576) {
  decodes = []
  HTMLImageElement.prototype.decode = vi.fn(function (this: HTMLImageElement) {
    return new Promise<void>((resolve, reject) => {
      decodes.push({
        src: this.src,
        resolve: () => {
          Object.defineProperty(this, 'naturalWidth', { value: width })
          Object.defineProperty(this, 'naturalHeight', { value: height })
          resolve()
        },
        reject: () => reject(new Error('EncodingError')),
      })
    })
  })
}

beforeEach(() => resetLiveImages())
afterEach(() => {
  delete (HTMLImageElement.prototype as Partial<HTMLImageElement>).decode
})

describe('decodeLiveImage', () => {
  it('gives the natural size once the picture is fetched and decoded', async () => {
    stubDecode(1024, 576)
    const pending = decodeLiveImage('https://cdn.example.test/a.jpg')
    expect(pending).toBeInstanceOf(Promise)
    expect(decodes.map((d) => d.src)).toEqual(['https://cdn.example.test/a.jpg'])
    decodes[0]!.resolve()
    await expect(pending).resolves.toEqual({ width: 1024, height: 576 })
  })

  it('decodes a picture once while several places wait for it', async () => {
    stubDecode()
    const first = decodeLiveImage('https://cdn.example.test/a.jpg')
    const second = decodeLiveImage('https://cdn.example.test/a.jpg')
    expect(second).toBe(first)
    expect(decodes).toHaveLength(1)
    decodes[0]!.resolve()
    await first
  })

  it('knows a decoded network picture at once afterwards, for a row that remounts', async () => {
    stubDecode(800, 600)
    const pending = decodeLiveImage('https://cdn.example.test/a.jpg')
    decodes[0]!.resolve()
    await pending
    expect(decodeLiveImage('https://cdn.example.test/a.jpg')).toEqual({ width: 800, height: 600 })
    expect(decodes).toHaveLength(1)
  })

  it('keeps no inline picture: its URL is its bytes', async () => {
    stubDecode()
    const src = 'data:image/png;base64,iVBORw0KGgo='
    const pending = decodeLiveImage(src)
    decodes[0]!.resolve()
    await pending
    expect(decodeLiveImage(src)).toBeInstanceOf(Promise)
    expect(decodes).toHaveLength(2)
  })

  it('keeps the latest 64 network pictures', async () => {
    stubDecode()
    for (let i = 0; i <= 64; i++) {
      const pending = decodeLiveImage(`https://cdn.example.test/${i}.jpg`)
      decodes.at(-1)!.resolve()
      await pending
    }
    expect(decodeLiveImage('https://cdn.example.test/64.jpg')).not.toBeInstanceOf(Promise)
    expect(decodeLiveImage('https://cdn.example.test/0.jpg')).toBeInstanceOf(Promise)
  })

  it('answers null for a picture that fails, and tries it again when asked again', async () => {
    stubDecode()
    const pending = decodeLiveImage('https://cdn.example.test/broken.jpg')
    decodes[0]!.reject()
    await expect(pending).resolves.toBeNull()
    expect(decodeLiveImage('https://cdn.example.test/broken.jpg')).toBeInstanceOf(Promise)
    expect(decodes).toHaveLength(2)
  })

  it('answers null at once where the browser cannot decode ahead', () => {
    expect(decodeLiveImage('https://cdn.example.test/a.jpg')).toBeNull()
  })
})
