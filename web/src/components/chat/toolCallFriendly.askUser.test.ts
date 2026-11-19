import { describe, expect, it } from 'vitest'
import { parseToolPayload } from './toolCallFormat'
import { buildFriendlyToolView, type FriendlyAskUserView } from './toolCallFriendly'

function askView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyAskUserView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'ask-user') throw new Error(`expected ask-user view, got ${view?.kind}`)
  return view
}

const args = {
  questions: [
    {
      question: 'Which DB?',
      header: 'DB',
      multiSelect: false,
      options: [
        { label: 'Postgres', description: 'relational', preview: 'CREATE TABLE t ()' },
        { label: 'MySQL', description: 'also relational' },
      ],
    },
    {
      question: 'Features?',
      header: 'Features',
      multiSelect: true,
      options: [{ label: 'Auth', description: '' }],
    },
  ],
}

describe('AskUserQuestion friendly view', () => {
  it.each(['AskUserQuestion', 'ask_user_question'])('recognizes %s', (name) => {
    const view = askView(name, args)
    expect(view.displayName).toBe('提问')
    expect(view.questions).toHaveLength(2)
    expect(view.questions[0]).toEqual({
      question: 'Which DB?',
      header: 'DB',
      multiSelect: false,
      options: [
        { label: 'Postgres', description: 'relational', preview: 'CREATE TABLE t ()' },
        { label: 'MySQL', description: 'also relational' },
      ],
    })
    expect(view.questions[1]!.multiSelect).toBe(true)
  })

  it('keeps already usable entries from partially streamed args', () => {
    const partial = parseToolPayload(
      '{"questions":[{"question":"Which DB?","header":"DB","options":[{"label":"Postgres","description":"x"},{"lab'
    )
    const view = askView('AskUserQuestion', partial, undefined, { status: 'running' })
    expect(view.questions[0]!.options.map((o) => o.label)).toEqual(['Postgres'])
  })

  it.each([
    ['no args', undefined],
    ['questions not an array', { questions: 'x' }],
    ['question without text', { questions: [{ header: 'x', options: [] }] }],
  ])('yields no questions for %s', (_, input) => {
    expect(askView('AskUserQuestion', input, undefined, { status: 'running' }).questions).toEqual(
      []
    )
  })

  it('drops options without a label and defaults missing fields', () => {
    const view = askView('AskUserQuestion', {
      questions: [{ question: 'Q?', options: [{ label: '' }, { label: 'A' }, 'junk'] }],
    })
    expect(view.questions[0]).toEqual({
      question: 'Q?',
      header: '',
      multiSelect: false,
      options: [{ label: 'A', description: '' }],
    })
  })
})
