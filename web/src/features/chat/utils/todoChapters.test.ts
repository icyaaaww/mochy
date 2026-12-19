import { describe, expect, it } from 'vitest'
import type { Message, TodoMeta, ToolCallState } from '../types'
import { conversationDisplayMessages } from './conversationDisplayMessages'
import {
  countChapterSteps,
  isTodoWriteMessage,
  projectTodoChapters,
  type ChatVirtualRow,
} from './todoChapters'

let seq = 1
function makeMsg(overrides: Partial<Message> = {}): Message {
  const id = overrides.id ?? `m-${seq++}`
  return {
    id,
    conversationId: 'c-1',
    role: 'assistant',
    content: '',
    timestamp: seq * 1000,
    status: 'sent',
    ...overrides,
  }
}

function makeTodoMsg(
  callId: string,
  meta: TodoMeta | undefined,
  extra: Partial<Message> = {},
  toolExtra: Partial<ToolCallState> = {}
): Message {
  return makeMsg({
    id: extra.id ?? `msg-${callId}`,
    role: 'assistant',
    content: '',
    tool_calls: [
      {
        id: callId,
        name: 'update_plan',
        args: '{}',
        status: meta ? 'done' : 'running',
        ...(meta ? { result: 'ok', meta: { todo: meta } } : {}),
        ...toolExtra,
      },
    ],
    ...extra,
  })
}

function makeWorkTool(id: string, name: string, extra: Partial<ToolCallState> = {}): Message {
  return makeMsg({
    id: `msg-${id}`,
    role: 'assistant',
    content: '',
    tool_calls: [
      {
        id,
        name,
        args: '{}',
        status: 'done',
        result: 'ok',
        ...extra,
      },
    ],
  })
}

const noDivider = () => undefined

describe('todoChapters projection', () => {
  it('keeps the closing plan update on screen until the next visible message or stream end', () => {
    const step = { step: 1, content: 'Check' }
    const init = makeTodoMsg('start', {
      action: 'init',
      todos: [{ content: step.content, status: 'in_progress' }],
      started: step,
      active: step,
    })
    const close = makeTodoMsg('end', {
      action: 'complete',
      todos: [{ content: step.content, status: 'completed' }],
      completed: [step],
    })
    const reply = makeMsg({ content: 'Done' })
    const ids = (runActive: boolean, ...tail: Message[]) =>
      projectTodoChapters({
        displayMessages: [init, close, ...tail],
        runActive,
        dividerStateOf: noDivider,
      }).rows.map((row) => row.id)
    close.contentEnd = 35_000
    for (const tail of [[], [reply]]) {
      const { chapters } = projectTodoChapters({
        displayMessages: [init, close, ...tail],
        runActive: true,
        dividerStateOf: noDivider,
      })
      expect(chapters.get('todo-ch:start')?.finishedAt).toBe(35_000)
    }
    expect(ids(true)).toEqual(['todo-ch:start', init.id, close.id])
    expect(ids(true, reply)).toEqual(['todo-ch:start', reply.id])
    expect(ids(false)).toEqual(['todo-ch:start'])
  })

  it('folds completed steps with TodoWrite tucked inside, counts work steps, and exposes final reply outside', () => {
    const user = makeMsg({ id: 'u1', role: 'user', content: 'Fix auth refresh' })
    const init = makeTodoMsg('tw-1', {
      action: 'init',
      todos: [
        { content: 'Locate refresh path', status: 'in_progress' },
        { content: 'Edit token grace', status: 'pending' },
        { content: 'Run checks', status: 'pending' },
      ],
      active: { step: 1, content: 'Locate refresh path' },
      started: { step: 1, content: 'Locate refresh path' },
    })
    const read1 = makeWorkTool('r1', 'Read')
    const read2 = makeWorkTool('r2', 'Read')
    const grep1 = makeWorkTool('g1', 'Grep')
    const adv2 = makeTodoMsg('tw-2', {
      action: 'advance',
      todos: [
        { content: 'Locate refresh path', status: 'completed' },
        { content: 'Edit token grace', status: 'in_progress' },
        { content: 'Run checks', status: 'pending' },
      ],
      active: { step: 2, content: 'Edit token grace' },
      started: { step: 2, content: 'Edit token grace' },
      completed: [{ step: 1, content: 'Locate refresh path' }],
    })
    const edit1 = makeWorkTool('e1', 'Edit')

    const legacy = init.tool_calls?.[0]
    if (!legacy) throw new Error('Missing initial plan')
    legacy.name = 'TodoWrite'
    init.contentEnd = 10_000
    adv2.contentEnd = 25_000
    const mid = projectTodoChapters({
      displayMessages: [user, init, read1, read2, grep1, adv2, edit1],
      runActive: true,
      dividerStateOf: noDivider,
    })

    // User, collapsed Ch1, expanded Ch2, adv2 (TodoWrite inside Ch2), edit1.
    expect(mid.rows.map((r) => r.kind)).toEqual([
      'message',
      'chapter',
      'chapter',
      'message',
      'message',
    ])

    expect(mid.chapters.get('todo-ch:tw-1')).toMatchObject({
      startedAt: 10_000,
      finishedAt: 25_000,
    })
    expect(mid.chapters.get('todo-ch:tw-2')).toMatchObject({
      startedAt: 25_000,
      finishedAt: undefined,
    })
    const ch1 = mid.rows[1]!
    const ch2 = mid.rows[2]!
    const tw2Row = mid.rows[3]!
    expect(ch1.kind === 'chapter' && ch1.chapter.status).toBe('completed')
    expect(ch1.kind === 'chapter' && ch1.chapter.expanded).toBe(false)
    expect(ch1.kind === 'chapter' && ch1.chapter.stepCount).toBe(3)
    expect(ch1.kind === 'chapter' && ch1.chapter.memberMessageIds[0]).toBe(init.id)
    expect(ch2.kind === 'chapter' && ch2.chapter.status).toBe('in_progress')
    expect(ch2.kind === 'chapter' && ch2.chapter.expanded).toBe(true)
    expect(ch2.kind === 'chapter' && ch2.chapter.stepCount).toBe(1)
    expect(tw2Row.kind === 'message' && tw2Row.msg.id).toBe(adv2.id)
    expect(tw2Row.kind === 'message' && tw2Row.chapterId).toBe('todo-ch:tw-2')

    const complete = makeTodoMsg('tw-3', {
      action: 'complete',
      todos: [
        { content: 'Locate refresh path', status: 'completed' },
        { content: 'Edit token grace', status: 'completed' },
        { content: 'Run checks', status: 'completed' },
      ],
      completed: [{ step: 2, content: 'Edit token grace' }],
    })
    complete.contentEnd = 40_000
    const finalAnswer = makeMsg({ id: 'ans', role: 'assistant', content: 'All fixed.' })

    const done = projectTodoChapters({
      displayMessages: [user, init, read1, read2, grep1, adv2, edit1, complete, finalAnswer],
      runActive: false,
      dividerStateOf: noDivider,
    })

    expect(done.rows.map((r) => r.kind)).toEqual(['message', 'chapter', 'chapter', 'message'])
    expect(done.chapters.get('todo-ch:tw-2')).toMatchObject({
      startedAt: 25_000,
      finishedAt: 40_000,
    })
    const doneCh2 = done.rows[2]!
    expect(doneCh2.kind === 'chapter' && doneCh2.chapter.memberMessageIds).toContain(complete.id)
    const lastRow = done.rows[3]!
    expect(lastRow.kind === 'message' && lastRow.msg.id).toBe('ans')
    expect(lastRow.kind === 'message' && lastRow.chapterId).toBeUndefined()
  })

  it('renders an in-flight streaming TodoWrite live right below the active chapter until settled', () => {
    const init = makeTodoMsg('tw-live-1', {
      action: 'init',
      todos: [
        { content: 'Step 1', status: 'in_progress' },
        { content: 'Step 2', status: 'pending' },
      ],
      active: { step: 1, content: 'Step 1' },
      started: { step: 1, content: 'Step 1' },
    })
    const read1 = makeWorkTool('r-live', 'Read')
    const streamingNext = makeTodoMsg('tw-live-2', undefined)

    const proj = projectTodoChapters({
      displayMessages: [init, read1, streamingNext],
      overrides: new Map([['todo-ch:tw-live-1', false]]),
      runActive: true,
      dividerStateOf: noDivider,
    })

    // Even when chapter 1 is manually folded, the streaming TodoWrite stays visible at tail.
    expect(proj.rows.map((r) => r.kind)).toEqual(['chapter', 'message'])
    expect(proj.rows[1]?.kind === 'message' && proj.rows[1].msg.id).toBe(streamingNext.id)
    expect(proj.rows[1]?.kind === 'message' && proj.rows[1].chapterId).toBeUndefined()
  })

  it('marks cleared or mid-way abandoned chapters as cancelled while preserving previously completed chapters', () => {
    const init = makeTodoMsg('tw-x1', {
      action: 'init',
      todos: [
        { content: 'Inspect token flow', status: 'in_progress' },
        { content: 'Rotate signing key (wrong path)', status: 'pending' },
        { content: 'Run tests', status: 'pending' },
      ],
      active: { step: 1, content: 'Inspect token flow' },
      started: { step: 1, content: 'Inspect token flow' },
    })
    const read1 = makeWorkTool('r-x1', 'Read')
    const adv2 = makeTodoMsg('tw-x2', {
      action: 'advance',
      todos: [
        { content: 'Inspect token flow', status: 'completed' },
        { content: 'Rotate signing key (wrong path)', status: 'in_progress' },
        { content: 'Run tests', status: 'pending' },
      ],
      active: { step: 2, content: 'Rotate signing key (wrong path)' },
      started: { step: 2, content: 'Rotate signing key (wrong path)' },
      completed: [{ step: 1, content: 'Inspect token flow' }],
    })
    const wrongEdit = makeWorkTool('e-x2', 'Edit')
    // Extreme rewrite: agent realizes direction is wrong, wipes old steps including #1 and #2, starts new plan.
    const rewrite = makeTodoMsg('tw-x3', {
      action: 'replace',
      todos: [
        { content: 'Add rotation grace CAS', status: 'in_progress' },
        { content: 'Add concurrency tests', status: 'pending' },
      ],
      active: { step: 1, content: 'Add rotation grace CAS' },
      started: { step: 1, content: 'Add rotation grace CAS' },
    })

    const proj = projectTodoChapters({
      displayMessages: [init, read1, adv2, wrongEdit, rewrite],
      runActive: true,
      dividerStateOf: noDivider,
    })

    const chapters = proj.rows.filter(
      (r): r is Extract<ChatVirtualRow, { kind: 'chapter' }> => r.kind === 'chapter'
    )
    expect(chapters.map((c) => [c.chapter.title, c.chapter.status, c.chapter.stepCount])).toEqual([
      ['Inspect token flow', 'completed', 1],
      ['Rotate signing key (wrong path)', 'cancelled', 1],
      ['Add rotation grace CAS', 'in_progress', 0],
    ])
  })

  it('keeps an active chapter continuous when front-pruning completed items shifts its step number', () => {
    const init = makeTodoMsg('tw-p1', {
      action: 'init',
      todos: [
        { content: 'Done earlier', status: 'completed' },
        { content: 'Current task', status: 'in_progress' },
        { content: 'Later', status: 'pending' },
      ],
      active: { step: 2, content: 'Current task' },
      started: { step: 2, content: 'Current task' },
    })
    const read1 = makeWorkTool('r-p1', 'Read')
    // Agent removes "Done earlier" from todos while keeping "Current task" active at index 1.
    const prune = makeTodoMsg('tw-p2', {
      action: 'replace',
      todos: [
        { content: 'Current task', status: 'in_progress' },
        { content: 'Updated later', status: 'pending' },
      ],
      active: { step: 1, content: 'Current task' },
      started: { step: 1, content: 'Current task' },
    })

    const proj = projectTodoChapters({
      displayMessages: [init, read1, prune],
      runActive: true,
      dividerStateOf: noDivider,
    })

    const chapters = proj.rows.filter(
      (r): r is Extract<ChatVirtualRow, { kind: 'chapter' }> => r.kind === 'chapter'
    )
    expect(chapters).toHaveLength(1)
    expect(chapters[0]!.chapter.status).toBe('in_progress')
    expect(chapters[0]!.chapter.title).toBe('Current task')
    expect(chapters[0]!.chapter.memberMessageIds).toContain(prune.id)
  })

  it('marks an unfinished chapter cancelled even when a full-list replace sets action=complete with unrelated items', () => {
    const init = makeTodoMsg('tw-rep-1', {
      action: 'init',
      todos: [{ content: 'Old unfinished step', status: 'in_progress' }],
      active: { step: 1, content: 'Old unfinished step' },
      started: { step: 1, content: 'Old unfinished step' },
    })
    const replaceDone = makeTodoMsg('tw-rep-2', {
      action: 'complete',
      todos: [{ content: 'Unrelated completed step', status: 'completed' }],
      completed: [{ step: 1, content: 'Unrelated completed step' }],
    })

    const proj = projectTodoChapters({
      displayMessages: [init, replaceDone],
      runActive: false,
      dividerStateOf: noDivider,
    })
    expect(proj.rows[0]?.kind === 'chapter' && proj.rows[0].chapter.status).toBe('cancelled')
  })

  it('closes active chapter as cancelled on user send-now interjection and keeps user bubble outside', () => {
    const init = makeTodoMsg('tw-i1', {
      action: 'init',
      todos: [
        { content: 'Original step', status: 'in_progress' },
        { content: 'Later step', status: 'pending' },
      ],
      active: { step: 1, content: 'Original step' },
      started: { step: 1, content: 'Original step' },
    })
    const read1 = makeWorkTool('r-i1', 'Read')
    const userInterject = makeMsg({ id: 'u-int', role: 'user', content: 'Change tolerance to 30s' })
    const replace = makeTodoMsg('tw-i2', {
      action: 'replace',
      todos: [{ content: 'Update tolerance to 30s', status: 'in_progress' }],
      active: { step: 1, content: 'Update tolerance to 30s' },
      started: { step: 1, content: 'Update tolerance to 30s' },
    })

    const proj = projectTodoChapters({
      displayMessages: [init, read1, userInterject, replace],
      runActive: true,
      dividerStateOf: noDivider,
    })

    expect(proj.rows.map((r) => r.kind)).toEqual(['chapter', 'message', 'chapter', 'message'])
    const cancelled = proj.rows[0]!
    const interjectRow = proj.rows[1]!
    expect(cancelled.kind === 'chapter' && cancelled.chapter.status).toBe('cancelled')
    expect(cancelled.kind === 'chapter' && cancelled.chapter.stepCount).toBe(1)
    expect(interjectRow.kind === 'message' && interjectRow.msg.id).toBe('u-int')
    expect(interjectRow.kind === 'message' && interjectRow.chapterId).toBeUndefined()
  })

  it('force-expands chapters holding pending AskUserQuestion or an interior fork', () => {
    const init = makeTodoMsg('tw-ask', {
      action: 'init',
      todos: [{ content: 'Confirm strategy', status: 'in_progress' }],
      active: { step: 1, content: 'Confirm strategy' },
      started: { step: 1, content: 'Confirm strategy' },
    })
    const ask = makeWorkTool('ask-1', 'AskUserQuestion', {
      status: 'running',
      meta: { askUser: { status: 'pending' } },
    })

    const blocked = projectTodoChapters({
      displayMessages: [init, ask],
      overrides: new Map([['todo-ch:tw-ask', false]]),
      runActive: true,
      dividerStateOf: noDivider,
    })
    expect(blocked.rows[0]?.kind === 'chapter' && blocked.rows[0].chapter.status).toBe('blocked')
    expect(blocked.rows[0]?.kind === 'chapter' && blocked.rows[0].chapter.forceExpanded).toBe(true)

    const forkedWork = makeMsg({
      id: 'm-forked',
      startsBranch: true,
      tool_calls: [{ id: 'f1', name: 'Read', args: '{}', status: 'done', result: 'ok' }],
    })
    const close = makeTodoMsg('tw-ask-done', {
      action: 'complete',
      todos: [{ content: 'Confirm strategy', status: 'completed' }],
      completed: [{ step: 1, content: 'Confirm strategy' }],
    })
    const forked = projectTodoChapters({
      displayMessages: [init, forkedWork, close],
      runActive: false,
      dividerStateOf: noDivider,
    })
    expect(forked.rows[0]?.kind === 'chapter' && forked.rows[0].chapter.forceExpanded).toBe(true)
    expect(forked.rows[0]?.kind === 'chapter' && forked.rows[0].chapter.expanded).toBe(true)
  })

  it('keeps active chapter in_progress while running after a tool failure and marks failed once stopped', () => {
    const init = makeTodoMsg('tw-err', {
      action: 'init',
      todos: [
        { content: 'Fix bug', status: 'in_progress' },
        { content: 'Verify', status: 'pending' },
      ],
      active: { step: 1, content: 'Fix bug' },
      started: { step: 1, content: 'Fix bug' },
    })
    const failedCmd = makeWorkTool('cmd-fail', 'exec_command', {
      status: 'done',
      result: JSON.stringify({ error: 'exit 1' }),
    })
    const explanation = makeMsg({ id: 'm-exp', content: 'Command failed due to missing env.' })

    const runningWithFail = projectTodoChapters({
      displayMessages: [init, failedCmd, explanation],
      overrides: new Map([['todo-ch:tw-err', false]]),
      runActive: true,
      dividerStateOf: noDivider,
    })
    expect(
      runningWithFail.rows[0]?.kind === 'chapter' && runningWithFail.rows[0].chapter.status
    ).toBe('in_progress')
    expect(
      runningWithFail.rows[0]?.kind === 'chapter' && runningWithFail.rows[0].chapter.forceExpanded
    ).toBe(true)

    // A silent TodoWrite after a failed command must not mask the unresolved failure.
    const silentAfterFail = makeTodoMsg('tw-err-silent', {
      action: 'replace',
      todos: [
        { content: 'Fix bug', status: 'in_progress' },
        { content: 'Verify after env fix', status: 'pending' },
      ],
      active: { step: 1, content: 'Fix bug' },
    })
    const failedTail = projectTodoChapters({
      displayMessages: [init, failedCmd, explanation, silentAfterFail],
      runActive: false,
      dividerStateOf: noDivider,
    })
    expect(failedTail.rows[0]?.kind === 'chapter' && failedTail.rows[0].chapter.status).toBe(
      'failed'
    )
    expect(failedTail.rows[0]?.kind === 'chapter' && failedTail.rows[0].chapter.forceExpanded).toBe(
      true
    )

    const recoveredAdvance = makeTodoMsg('tw-recover', {
      action: 'advance',
      todos: [
        { content: 'Fix bug', status: 'completed' },
        { content: 'Verify', status: 'in_progress' },
      ],
      active: { step: 2, content: 'Verify' },
      started: { step: 2, content: 'Verify' },
      completed: [{ step: 1, content: 'Fix bug' }],
    })
    const recovered = projectTodoChapters({
      displayMessages: [init, failedCmd, recoveredAdvance],
      runActive: true,
      dividerStateOf: noDivider,
    })
    expect(recovered.rows[0]?.kind === 'chapter' && recovered.rows[0].chapter.status).toBe(
      'completed'
    )
    expect(recovered.rows[0]?.kind === 'chapter' && recovered.rows[0].chapter.expanded).toBe(false)
  })

  it('reverse-claims partial tail chapter and upgrades id with alias continuity when older page prepends', () => {
    const rTail = makeWorkTool('r-tail', 'Read')
    const adv3 = makeTodoMsg('tw-close-2', {
      action: 'advance',
      todos: [
        { content: 'Step 1', status: 'completed' },
        { content: 'Step 2', status: 'completed' },
        { content: 'Step 3', status: 'in_progress' },
      ],
      active: { step: 3, content: 'Step 3' },
      started: { step: 3, content: 'Step 3' },
      completed: [{ step: 2, content: 'Step 2' }],
    })

    const partial = projectTodoChapters({
      displayMessages: [rTail, adv3],
      runActive: true,
      dividerStateOf: noDivider,
    })
    const pCh = partial.rows[0]!
    expect(pCh.kind === 'chapter' && pCh.id).toBe('todo-ch-close:tw-close-2')
    expect(pCh.kind === 'chapter' && pCh.chapter.isPartialTail).toBe(true)
    expect(pCh.kind === 'chapter' && pCh.chapter.title).toBe('Step 2')

    const open2 = makeTodoMsg('tw-open-2', {
      action: 'init',
      todos: [
        { content: 'Step 1', status: 'completed' },
        { content: 'Step 2', status: 'in_progress' },
        { content: 'Step 3', status: 'pending' },
      ],
      active: { step: 2, content: 'Step 2' },
      started: { step: 2, content: 'Step 2' },
    })
    const rEarlier = makeWorkTool('r-early', 'Edit')

    const merged = projectTodoChapters({
      displayMessages: [open2, rEarlier, rTail, adv3],
      overrides: new Map([['todo-ch-close:tw-close-2', true]]),
      runActive: true,
      dividerStateOf: noDivider,
    })

    const mCh = merged.rows[0]!
    expect(mCh.kind === 'chapter' && mCh.id).toBe('todo-ch:tw-open-2')
    expect(mCh.kind === 'chapter' && mCh.chapter.aliases).toContain('todo-ch-close:tw-close-2')
    expect(mCh.kind === 'chapter' && mCh.chapter.expanded).toBe(true)
  })

  it('never drops or duplicates compaction dividers on opening or closing TodoWrite messages', () => {
    const openBoth = makeTodoMsg(
      'tw-d-open-both',
      {
        action: 'init',
        todos: [{ content: 'Step 1', status: 'in_progress' }],
        active: { step: 1, content: 'Step 1' },
        started: { step: 1, content: 'Step 1' },
      },
      {
        compactedAbove: true,
        compactionSummary: 'Opening compaction',
      }
    )
    const openProj = projectTodoChapters({
      displayMessages: [openBoth],
      runActive: true,
      dividerStateOf: (m) => (m.compactedAbove ? 'completed' : undefined),
    })
    // Chapter header owns the divider; inner TodoWrite row does not duplicate it.
    expect(openProj.rows).toHaveLength(2)
    expect(openProj.rows[0]?.divider?.summary).toBe('Opening compaction')
    expect(openProj.rows[1]?.divider).toBeUndefined()

    // Closing TodoWrite with a compaction divider stays inside and force-expands the chapter so the divider is visible.
    const closeWithDivider = makeTodoMsg(
      'tw-d-close',
      {
        action: 'complete',
        todos: [{ content: 'Step 1', status: 'completed' }],
        completed: [{ step: 1, content: 'Step 1' }],
      },
      { compactedAbove: true, compactionSummary: 'Closing compaction' }
    )
    const closeProj = projectTodoChapters({
      displayMessages: [openBoth, closeWithDivider],
      runActive: false,
      dividerStateOf: (m) => (m.compactedAbove ? 'completed' : undefined),
    })
    expect(closeProj.rows[0]?.kind === 'chapter' && closeProj.rows[0].chapter.forceExpanded).toBe(
      true
    )
    expect(closeProj.rows.at(-1)?.divider?.summary).toBe('Closing compaction')
  })

  it('splits conversationDisplayMessages around atomic TodoWrite in both friendly and classic merged modes', () => {
    const init = makeTodoMsg('tw-g1', {
      action: 'init',
      todos: [{ content: 'Edit file', status: 'in_progress' }],
      active: { step: 1, content: 'Edit file' },
      started: { step: 1, content: 'Edit file' },
    })
    const read = makeWorkTool('rg-1', 'Read')
    const edit = makeWorkTool('eg-1', 'Edit')
    const close = makeTodoMsg('tw-g2', {
      action: 'complete',
      todos: [{ content: 'Edit file', status: 'completed' }],
      completed: [{ step: 1, content: 'Edit file' }],
    })
    const answer = makeMsg({ id: 'ans-g', content: 'Finished editing.' })

    const raw = [init, read, edit, close, answer]
    const friendly = conversationDisplayMessages(raw, false)
    const classic = conversationDisplayMessages(raw, true)

    expect(friendly.map((m) => isTodoWriteMessage(m))).toEqual([true, false, false, true, false])
    expect(classic.map((m) => isTodoWriteMessage(m))).toEqual([true, false, true, false])
    expect(classic.at(-1)?.content).toBe('Finished editing.')
    expect(classic.at(-1)?.tool_calls).toBeUndefined()
  })

  it('counts work steps excluding TodoWrite and falls back to prose turns when no work tools ran', () => {
    const todo = makeTodoMsg('tw-c', {
      action: 'init',
      todos: [{ content: 'Step', status: 'in_progress' }],
      active: { step: 1, content: 'Step' },
      started: { step: 1, content: 'Step' },
    })
    const mixed = [
      todo,
      makeWorkTool('t1', 'Read'),
      makeWorkTool('t2', 'Grep'),
      makeWorkTool('t3', 'Edit'),
    ]
    expect(countChapterSteps(mixed)).toBe(3)

    const proseOnly = [todo, makeMsg({ content: 'Investigated logs without tools.' })]
    expect(countChapterSteps(proseOnly)).toBe(1)

    expect(countChapterSteps([todo])).toBe(0)
  })
})
