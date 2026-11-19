import { describe, expect, it } from 'vitest'
import { readThinking, thinkingLevels, thinkingSummary, thinkingWithin } from './thinking'

describe('readThinking', () => {
  it.each([
    // None chosen, as saved before levels: the default, high.
    [null, 'high'],
    [undefined, 'high'],
    ['', 'high'],
    // Before levels thinking was a switch: on was high.
    [true, 'high'],
    ['on', 'high'],
    [false, 'off'],
    ['off', 'off'],
    ['low', 'low'],
    ['minimal', 'minimal'],
    ['xhigh', 'xhigh'],
    ['max', 'max'],
    // Auto is a choice of its own now: sent as it is.
    ['auto', 'auto'],
    // A word of a ladder the user made is a level like any other.
    ['ultra', 'ultra'],
    ['think-2', 'think-2'],
    // Not a word a ladder can hold.
    ['High', 'high'],
    ['has space', 'high'],
    [1, 'high'],
  ])('%j reads as %s', (stored, level) => expect(readThinking(stored)).toBe(level))
})

describe('thinkingSummary', () => {
  it('says the level by the word that is sent', () => {
    expect(thinkingSummary('off')).toBe('思考 off')
    expect(thinkingSummary('medium')).toBe('思考 medium')
    expect(thinkingSummary('auto')).toBe('思考 auto')
    expect(thinkingSummary('think-2')).toBe('思考 think-2')
  })
})

// The same table the backend's Level.Within is tested against: what a model answers with.
describe('thinkingWithin', () => {
  const upToHigh = ['off', 'low', 'medium', 'high']
  const noOff = ['low', 'medium', 'high', 'xhigh', 'max']
  const toggle = ['off', 'high']
  it.each([
    ['supported is kept', 'xhigh', thinkingLevels, 'xhigh'],
    ['no levels to choose: the choice stands', 'medium', [], 'medium'],
    ['above the top lands on the top', 'max', upToHigh, 'high'],
    ['off without off is the lightest', 'off', noOff, 'low'],
    ['tie goes to the stronger', 'medium', ['low', 'high'], 'high'],
    ['thinking on a toggle is on', 'low', toggle, 'high'],
    ['above a toggle is on', 'max', toggle, 'high'],
    ['off on a toggle is off', 'off', toggle, 'off'],
    ['minimal lands on its neighbour', 'minimal', ['off', 'low', 'high'], 'low'],
    ['auto stands on any ladder', 'auto', upToHigh, 'auto'],
    ['a word of the ladder is kept', 'think-2', ['off', 'think-1', 'think-2'], 'think-2'],
    ['a word of another ladder reads as the default', 'think-9', upToHigh, 'high'],
    ['the default lands near where it is missing', 'think-9', ['off', 'low', 'max'], 'max'],
    ['a ladder of own words only: its strongest', 'high', ['off', 'lite', 'deep'], 'deep'],
  ] as const)('%s', (_, level, supported, want) =>
    expect(thinkingWithin(level, supported)).toBe(want)
  )
})
