import { describe, expect, it } from 'vitest'
import { findModelByRef, modelRefIndex } from './modelRef'

const models = [
  { id: 'sonnet', catalogId: 'mdl_1' },
  { id: 'opus', catalogId: 'mdl_2' },
  { id: 'local' },
]

describe('modelRefIndex', () => {
  it('finds an entry by its model key or by its catalog id', () => {
    const find = modelRefIndex(models)
    expect(find('sonnet')).toBe(models[0])
    expect(find('mdl_1')).toBe(models[0])
    expect(find('mdl_2')).toBe(models[1])
    expect(find('local')).toBe(models[2])
  })

  it('finds nothing for a ref no entry has, nor for an empty ref', () => {
    const find = modelRefIndex(models)
    expect(find('mdl_gone')).toBeUndefined()
    expect(find(undefined)).toBeUndefined()
    expect(find('')).toBeUndefined()
    expect(modelRefIndex([])('mdl_1')).toBeUndefined()
  })

  it('takes an exact key before a catalog id, and an earlier entry before a later one', () => {
    const tricky = [
      { id: 'a', catalogId: 'b' },
      { id: 'b', catalogId: 'x' },
      { id: 'c', catalogId: 'x' },
      { id: 'a', catalogId: 'y' },
    ]
    const find = modelRefIndex(tricky)
    expect(find('a')).toBe(tricky[0])
    expect(find('b')).toBe(tricky[1])
    expect(find('c')).toBe(tricky[2])
    expect(find('x')).toBe(tricky[1])
    expect(find('y')).toBe(tricky[3])
    expect(findModelByRef(tricky, 'b')).toBe(tricky[1])
    expect(findModelByRef(tricky, 'x')).toBe(tricky[1])
    expect(findModelByRef(tricky, undefined)).toBeUndefined()
  })

  it('findModelByRef matches modelRefIndex semantics for empty, unknown, and duplicate refs', () => {
    const tricky = [
      { id: 'a', catalogId: 'b' },
      { id: 'b', catalogId: 'x' },
      { id: 'c', catalogId: 'x' },
      { id: 'a', catalogId: 'y' },
    ]
    expect(findModelByRef(models, 'sonnet')).toBe(models[0])
    expect(findModelByRef(models, 'mdl_2')).toBe(models[1])
    expect(findModelByRef(models, 'mdl_gone')).toBeUndefined()
    expect(findModelByRef(models, '')).toBeUndefined()
    expect(findModelByRef([], 'mdl_1')).toBeUndefined()
    expect(findModelByRef(tricky, 'a')).toBe(tricky[0])
    expect(findModelByRef(tricky, 'b')).toBe(tricky[1])
    expect(findModelByRef(tricky, 'x')).toBe(tricky[1])
    expect(findModelByRef(tricky, 'y')).toBe(tricky[3])
  })
})
