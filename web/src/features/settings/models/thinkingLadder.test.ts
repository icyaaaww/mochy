import { describe, expect, it } from 'vitest'
import {
  MAX_LEVELS,
  floorOf,
  insertAt,
  ladderProblem,
  levelProblem,
  moveItem,
  moveTarget,
  nextLevel,
  removeAt,
  renameLevel,
  sameLadder,
  supersetLadder,
} from './thinkingLadder'

describe('the superset a new model starts with', () => {
  it('holds every word gateways take, off first', () => {
    expect(supersetLadder).toEqual(['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'])
  })
})

describe('what a level may be called', () => {
  const ladder = ['off', 'low', 'high']
  it.each([
    ['auto is reserved', 'auto', 1, '「auto」为保留值，用于自动思考'],
    ['off once', 'off', 0, ''],
    ['empty', '', 1, '请填写取值'],
    ['upper case', 'High', 1, '仅限小写字母、数字、- 与 _，最多 20 个字符'],
    ['a space', 'very high', 1, '仅限小写字母、数字、- 与 _，最多 20 个字符'],
    ['over 20', 'a'.repeat(21), 1, '仅限小写字母、数字、- 与 _，最多 20 个字符'],
    ['a repeat', 'high', 1, '与其他档位重复'],
    ['itself in place', 'high', 2, ''],
    ['a word of the user’s own', 'think_2', 1, ''],
  ])('%s', (_, word, index, problem) => expect(levelProblem(ladder, word, index)).toBe(problem))

  it('off only first, and only once', () => {
    expect(levelProblem(['low', 'high'], 'off', 1)).toBe('「off」须位于最左侧')
    expect(levelProblem(['off', 'low'], 'off', 1)).toBe('「off」只能出现一次')
  })
})

describe('a ladder that can be saved', () => {
  it('has 2 to 10 valid levels, or none at all', () => {
    expect(ladderProblem([])).toBe('')
    expect(ladderProblem(['high'])).toBe('至少 2 档')
    expect(ladderProblem(['off', 'high'])).toBe('')
    expect(ladderProblem(Array.from({ length: MAX_LEVELS + 1 }, (_, i) => `l${i}`))).toBe(
      '最多 10 档'
    )
    expect(ladderProblem(['low', 'off'])).toBe('「off」须位于最左侧')
  })
})

describe('adding a level', () => {
  it('adds the first superset word missing, after the last weaker level', () => {
    expect(nextLevel(['off', 'low', 'high'])).toEqual({ word: 'minimal', at: 1 })
    expect(nextLevel(['off', 'minimal', 'low', 'high'])).toEqual({ word: 'medium', at: 3 })
    expect(nextLevel(['low', 'medium', 'high'])).toEqual({ word: 'minimal', at: 0 })
  })

  it('never ahead of off', () => {
    expect(nextLevel(['off', 'max'])).toEqual({ word: 'minimal', at: 1 })
  })

  it('places a superset word after the user’s own words weaker than it, by rank alone', () => {
    // Words of the user's own have no rank: the superset word goes after the last ranked one.
    expect(nextLevel(['off', 'lite', 'deep'])).toEqual({ word: 'minimal', at: 1 })
  })

  it('once the superset is used up, a word of its own at the strong end', () => {
    expect(nextLevel([...supersetLadder])).toEqual({ word: 'level-8', at: 7 })
    expect(nextLevel([...supersetLadder, 'level-8'])).toEqual({ word: 'level-9', at: 8 })
  })
})

describe('moving a level', () => {
  // As the editor moves one: to where the move lands.
  const moveLevel = (ladder: readonly string[], from: number, to: number) =>
    moveItem(ladder, from, moveTarget(ladder, from, to))

  it('moves one place, and to the ends', () => {
    expect(moveLevel(['off', 'low', 'high', 'max'], 1, 2)).toEqual(['off', 'high', 'low', 'max'])
    expect(moveLevel(['low', 'high', 'max'], 2, 0)).toEqual(['max', 'low', 'high'])
    expect(moveLevel(['low', 'high', 'max'], 0, 99)).toEqual(['high', 'max', 'low'])
  })

  it('off stays first, and nothing passes it', () => {
    expect(moveLevel(['off', 'low', 'high'], 0, 2)).toEqual(['off', 'low', 'high'])
    expect(moveLevel(['off', 'low', 'high'], 2, 0)).toEqual(['off', 'high', 'low'])
    expect(floorOf(['off', 'low'])).toBe(1)
    expect(floorOf(['low', 'high'])).toBe(0)
  })
})

describe('an edit leaves the ladder it is given as it was', () => {
  const ladder = Object.freeze(['off', 'low', 'high'])
  it('inserts, removes and renames by index', () => {
    expect(insertAt(ladder, 1, 'minimal')).toEqual(['off', 'minimal', 'low', 'high'])
    expect(insertAt(ladder, 3, 'max')).toEqual(['off', 'low', 'high', 'max'])
    expect(removeAt(ladder, 0)).toEqual(['low', 'high'])
    expect(renameLevel(ladder, 2, 'deep')).toEqual(['off', 'low', 'deep'])
    expect(ladder).toEqual(['off', 'low', 'high'])
  })

  it('moves any list the same way, so keys can follow the words', () => {
    expect(moveItem([10, 11, 12], 2, 1)).toEqual([10, 12, 11])
    expect(moveItem(ladder, 2, 1)).toEqual(['off', 'high', 'low'])
    expect(ladder).toEqual(['off', 'low', 'high'])
  })

  it('says where a move lands: off and the places before it are not reached', () => {
    expect(moveTarget(ladder, 2, 0)).toBe(1)
    expect(moveTarget(ladder, 1, 9)).toBe(2)
    expect(moveTarget(ladder, 0, 2)).toBe(0)
  })
})

describe('ladders alike', () => {
  it('compares word for word; official (null) only equals null', () => {
    expect(sameLadder(null, null)).toBe(true)
    expect(sameLadder(['off', 'high'], ['off', 'high'])).toBe(true)
    expect(sameLadder(['off', 'high'], ['high', 'off'])).toBe(false)
    expect(sameLadder(null, ['off', 'high'])).toBe(false)
  })
})
