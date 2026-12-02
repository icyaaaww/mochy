import { describe, expect, it } from 'vitest'
import { sizeImage } from '@/test/imageSize'
import { croppedShape, MAX_SHOWN_RATIO, scaledUp, shownRatio } from './imageShape'

describe('croppedShape', () => {
  it('cuts a long screenshot and a panorama past 2.5:1', () => {
    expect(croppedShape(1080, 3240)).toBe('tall')
    expect(croppedShape(3000, 1000)).toBe('wide')
  })

  it('keeps every ordinary photo, phone screenshot and generated ratio whole', () => {
    const whole: Array<[number, number]> = [
      [1024, 1024],
      [768, 1024],
      [1080, 1920],
      [1080, 2400],
      [2520, 1080],
      [300, 200],
      [16, 16],
    ]
    for (const [w, h] of whole) {
      expect(croppedShape(w, h)).toBeNull()
    }
  })

  it('cuts only beyond the limit, not at it', () => {
    expect(croppedShape(MAX_SHOWN_RATIO * 100, 100)).toBeNull()
    expect(croppedShape(100, MAX_SHOWN_RATIO * 100)).toBeNull()
    expect(croppedShape(MAX_SHOWN_RATIO * 100 + 1, 100)).toBe('wide')
  })

  it('leaves an image of unknown size alone', () => {
    expect(croppedShape(0, 100)).toBeNull()
    expect(croppedShape(100, 0)).toBeNull()
  })
})

describe('scaledUp', () => {
  const drawn = (natural: [number, number], shown: [number, number]) => {
    const img = document.createElement('img')
    sizeImage(img, natural, shown)
    return scaledUp(img)
  }

  it('flags a picture drawn larger than it is on either side', () => {
    expect(drawn([20, 20], [48, 48])).toBe(true)
    expect(drawn([30, 200], [48, 48])).toBe(true)
    expect(drawn([200, 30], [48, 48])).toBe(true)
  })

  it('leaves a picture drawn at or below its own size alone', () => {
    expect(drawn([48, 48], [48, 48])).toBe(false)
    expect(drawn([1024, 768], [48, 48])).toBe(false)
  })

  it('leaves a picture that has not loaded alone', () => {
    expect(drawn([0, 0], [48, 48])).toBe(false)
  })
})

describe('shownRatio', () => {
  it('keeps a ratio within the shown range as it is', () => {
    expect(shownRatio(16 / 9)).toBeCloseTo(16 / 9)
    expect(shownRatio(9 / 16)).toBeCloseTo(9 / 16)
    expect(shownRatio(1)).toBe(1)
  })

  it('cuts one beyond it to the range a landed image is shown in', () => {
    expect(shownRatio(1 / 3)).toBe(1 / MAX_SHOWN_RATIO)
    expect(shownRatio(4)).toBe(MAX_SHOWN_RATIO)
  })
})
