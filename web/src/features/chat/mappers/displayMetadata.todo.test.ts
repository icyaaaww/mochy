import { describe, expect, it } from 'vitest'
import { displayMeta, parseTodoMeta } from './displayMetadata'
import { mapSessionMessages } from './sessionMappers'
import { nativeRow, nativeToolResultRow } from '../__tests__/nativeRowFixture'

const sampleTodo = {
  action: 'advance',
  todos: [
    { content: 'Inspect auth handler', status: 'completed' },
    { content: 'Update tests', status: 'in_progress' },
  ],
  active: { step: 2, content: 'Update tests' },
  started: { step: 2, content: 'Update tests' },
  completed: [{ step: 1, content: 'Inspect auth handler' }],
}

describe('parseTodoMeta', () => {
  it('parses a full todo display snapshot including started', () => {
    expect(parseTodoMeta(sampleTodo)).toEqual(sampleTodo)
  })

  it('omits started when active stays unchanged', () => {
    const unchanged = {
      action: 'update',
      todos: [
        { content: 'Inspect auth handler', status: 'in_progress' },
        { content: 'Update tests', status: 'completed' },
      ],
      active: { step: 1, content: 'Inspect auth handler' },
      completed: [{ step: 2, content: 'Update tests' }],
    }
    expect(parseTodoMeta(unchanged)).toEqual(unchanged)
    expect(parseTodoMeta(unchanged)).not.toHaveProperty('started')
  })

  it.each(['init', 'replace', 'advance', 'update', 'complete', 'clear'] as const)(
    'accepts valid action %s with empty or populated todos',
    (action) => {
      const input = { action, todos: action === 'clear' ? [] : sampleTodo.todos }
      expect(parseTodoMeta(input)).toEqual(input)
    }
  )

  it('drops malformed optional active/started/completed fields while keeping valid snapshot', () => {
    expect(
      parseTodoMeta({
        action: 'update',
        todos: [{ content: 'Run checks', status: 'pending' }],
        active: { step: 0, content: 'bad step' },
        started: { step: 1, content: '' },
        completed: [
          { step: 1, content: 'Valid step' },
          { step: -1, content: 'Negative step' },
          { step: 2, content: '' },
          'not-an-object',
        ],
      })
    ).toEqual({
      action: 'update',
      todos: [{ content: 'Run checks', status: 'pending' }],
      completed: [{ step: 1, content: 'Valid step' }],
    })
  })

  it('omits completed when all entries are invalid or empty', () => {
    expect(
      parseTodoMeta({
        action: 'init',
        todos: [{ content: 'Plan', status: 'in_progress' }],
        completed: [{ step: 0, content: 'Invalid' }],
      })
    ).toEqual({
      action: 'init',
      todos: [{ content: 'Plan', status: 'in_progress' }],
    })
  })

  it.each([
    ['undefined', undefined],
    ['null', null],
    ['array', []],
    ['unknown action', { action: 'reset', todos: [] }],
    ['missing todos', { action: 'init' }],
    ['non-array todos', { action: 'init', todos: 'nope' }],
    ['empty todo content', { action: 'init', todos: [{ content: '', status: 'pending' }] }],
    ['invalid todo status', { action: 'init', todos: [{ content: 'A', status: 'done' }] }],
    ['non-object todo item', { action: 'init', todos: ['A'] }],
  ])('rejects %s', (_name, value) => {
    expect(parseTodoMeta(value)).toBeUndefined()
  })
})

describe('displayMeta and history mapping for todo metadata', () => {
  it('hydrates todo metadata through displayMeta', () => {
    expect(displayMeta({ todo: sampleTodo })).toEqual({ todo: sampleTodo })
    expect(displayMeta({ todo: { action: 'unknown', todos: [] } })).toBeUndefined()
  })

  it('restores ToolCallState.meta.todo from paginated HTTP history display', () => {
    const messages = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'tc-todo', name: 'TodoWrite', args: '{"advance":true}' }],
        }),
        nativeToolResultRow('tc-todo', 'Step #1 completed; now on #2: Update tests.', {
          no: 2,
          parent_no: 1,
          name: 'TodoWrite',
          display: { todo: sampleTodo },
        }),
      ],
      'conv'
    )
    const tc = messages[0]?.tool_calls?.[0]
    expect(tc?.meta?.todo).toEqual(sampleTodo)
  })
})
