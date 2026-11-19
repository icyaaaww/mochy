import { expect, it } from 'vitest'
import { writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { clearQuestionRecovery, questionRecovery } from './questionRecoveryStorage'

it('binds each open question to its original user through an account switch', () => {
  clearQuestionRecovery()
  writeJsonCache('authUser', { sub: 'first' })
  const first = questionRecovery('conversation', 'call')
  first.write({ drafts: [{ selected: ['first answer'], other: '', otherChosen: false }] })
  writeJsonCache('authUser', { sub: 'second' })
  const second = questionRecovery('conversation', 'call')
  expect(second.read()).toBeUndefined()
  second.write({ drafts: [{ selected: ['second answer'], other: '', otherChosen: false }] })
  first.write()
  expect(first.read()).toBeUndefined()
  expect(second.read()?.drafts[0]?.selected).toEqual(['second answer'])
  clearQuestionRecovery()
})
