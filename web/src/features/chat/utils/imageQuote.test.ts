import { describe, expect, it } from 'vitest'
import { quoteOf } from './imageQuote'

describe('quoteOf', () => {
  it('names the quoted attachment by its canonical reference, the one quote field', () => {
    expect(quoteOf('attachment:/n_1/3')).toEqual({ quotedRef: 'attachment:/n_1/3' })
    expect(quoteOf('ATTACHMENT:/n1/0')).toEqual({ quotedRef: 'attachment:/n1/0' })
  })

  it.each([undefined, '', 'attachment:/n1/01', 'attachment://n1/0', 'space:/a.png'])(
    'makes no quote of %s',
    (ref) => {
      expect(quoteOf(ref)).toEqual({})
    }
  )
})
