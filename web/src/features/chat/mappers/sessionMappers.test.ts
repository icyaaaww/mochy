import { describe, expect, it } from 'vitest'
import type { NativeMessageRow, SessionMessage } from '@/features/chat/wire'
import {
  buildSessionUserDisplayContent,
  extractUserAttachments,
  inboxNoticeToMessage,
  mapSessionMessages,
  markContextStart,
  sessionMessageToMessage,
  branchToActivity,
  branchToConversation,
} from '@/features/chat/mappers/sessionMappers'
import { nodeView } from '@/features/chat/mappers/nodeView'
import { systemNoticeLabel } from '@/features/chat/utils/systemNotice'
import { nativeRow, nativeToolResultRow } from '../__tests__/nativeRowFixture'

describe('sessionMappers', () => {
  it('renders a peer message with the original text and exact sender session', () => {
    const raw: SessionMessage = {
      role: 'user',
      content: '<session-message>encoded input</session-message>',
      extra: {
        _display: { session_message: { from_session_id: 'source', message: 'reply here' } },
      },
    }
    const message = sessionMessageToMessage(raw, 'target', 0)
    expect([message.content, message.inputText, message.fromSessionId]).toEqual([
      'reply here',
      'reply here',
      'source',
    ])
    expect(
      sessionMessageToMessage({ ...raw, extra: {} }, 'target', 0).fromSessionId
    ).toBeUndefined()
  })

  it.each([undefined, 'https://s3.example.com/image.jpg?expired=1'])(
    'extractUserAttachments: 保留存储标识，不依赖预览 URL (%s)',
    (url) => {
      const attachments = extractUserAttachments({
        role: 'user',
        content: '',
        user_input_multi_content: [
          {
            type: 'image_url',
            image: { mime_type: 'image/jpeg', url, extra: { s3_key: 'u/user/images/image.jpg' } },
          },
        ],
      })
      expect(attachments).toEqual([
        {
          mimeType: 'image/jpeg',
          data: '',
          url,
          s3Key: 'u/user/images/image.jpg',
        },
      ])
    }
  )

  it('restores image-only messages without extra text and keeps pictures in their original order', () => {
    const message = sessionMessageToMessage(
      {
        role: 'user',
        content: '',
        user_input_multi_content: ['third', 'first', 'second'].map((key) => ({
          type: 'image_url',
          image: { mime_type: 'image/png', extra: { s3_key: key } },
        })),
      },
      'history',
      0
    )
    expect(message.content).toBe('')
    expect(message.inputText).toBe('')
    expect(message.attachments?.map((p) => p.s3Key)).toEqual(['third', 'first', 'second'])
  })

  it('gives split text, tool calls, and fallback messages distinct stable IDs', () => {
    const source = nativeRow({
      no: 1,
      parent_no: 42,
      role: 'assistant',
      parts: [
        { t: 'text', text: 'checking' },
        { t: 'tool_call', call: 'call-a', name: 'WebFetch', args: '{}' },
        { t: 'tool_call', call: 'call-b', name: 'WebFetch', args: '{}' },
      ],
    })
    const mapped = mapSessionMessages(
      [
        source,
        nativeRow({ role: 'user', text: 'no database ID' }),
        nativeRow({ no: 3, role: 'user', text: 'has database ID' }),
        nativeToolResultRow('call-a', 'result a'),
        nativeToolResultRow('call-b', 'result b'),
      ],
      'c1'
    )
    expect(new Set(mapped.map((message) => message.id)).size).toBe(mapped.length)
    expect(mapped[0]!.id).toBe('c1-1')
    expect(mapped[1]).toMatchObject({ dbId: 1, parentDbId: 42 })
    expect(mapped[1]!.tool_calls![0]!.result).toBe('result a')
    expect(mapped[2]!.tool_calls![0]!.result).toBe('result b')
    const withoutText = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          parent_no: 42,
          role: 'assistant',
          parts: [
            { t: 'tool_call', call: 'call-a', name: 'WebFetch', args: '{}' },
            { t: 'tool_call', call: 'call-b', name: 'WebFetch', args: '{}' },
          ],
        }),
      ],
      'c1'
    )
    expect(withoutText.map((message) => message.id)).toEqual(
      mapped.slice(1, 3).map((message) => message.id)
    )
  })

  it('folds each tool result into its own call wherever the result appears', () => {
    const call = (id: string) =>
      nativeRow({
        role: 'assistant',
        parts: [{ t: 'tool_call', call: id, name: 'Bash', args: '{}' }],
      })
    const mapped = mapSessionMessages(
      [
        call('a'),
        call('b'),
        nativeRow({ role: 'user', text: 'between' }),
        nativeToolResultRow('b', 'result b'),
        nativeToolResultRow('a', 'result a'),
        nativeToolResultRow('missing', 'orphan'),
      ],
      'c1'
    )
    const results = mapped.flatMap((m) => m.tool_calls ?? []).map((tc) => [tc.id, tc.result])
    expect(results).toEqual([
      ['a', 'result a'],
      ['b', 'result b'],
    ])
  })

  it('fills an empty tool call name from the tool_result part name', () => {
    const mapped = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'tc-1', name: '', args: '{}' }],
        }),
        nativeToolResultRow('tc-1', 'ok', { name: 'Read' }),
      ],
      'c1'
    )
    expect(mapped[0]?.tool_calls?.[0]).toMatchObject({ name: 'Read', result: 'ok' })
  })

  it('gives a reused tool call id the result of its latest call', () => {
    const call = nativeRow({
      role: 'assistant',
      parts: [{ t: 'tool_call', call: 'same', name: 'Bash', args: '{}' }],
    })
    const mapped = mapSessionMessages([call, nativeToolResultRow('same', 'first'), call], 'c1')
    const second = mapSessionMessages([call, call, nativeToolResultRow('same', 'later')], 'c1')
    expect(mapped.map((m) => m.tool_calls?.[0]?.result)).toEqual(['first', undefined])
    expect(second.map((m) => m.tool_calls?.[0]?.result)).toEqual([undefined, 'later'])
  })

  it("puts a round's token usage on the first entry it maps to, assistants only", () => {
    const usage = { input: 900, output: 40, cache_read: 800 }
    const toolsOnly = nativeRow({
      no: 7,
      role: 'assistant',
      parts: [
        { t: 'tool_call', call: 'call-a', name: 'Read', args: '{}' },
        { t: 'tool_call', call: 'call-b', name: 'Read', args: '{}' },
      ],
      usage,
    })
    const split = mapSessionMessages([toolsOnly], 'c1')
    expect(split.map((m) => m.usage)).toEqual([
      { prompt: 900, completion: 40, cached: 800 },
      undefined,
    ])

    const withText = mapSessionMessages(
      [
        nativeRow({
          no: 7,
          role: 'assistant',
          parts: [
            { t: 'text', text: 'reading' },
            { t: 'tool_call', call: 'call-a', name: 'Read', args: '{}' },
            { t: 'tool_call', call: 'call-b', name: 'Read', args: '{}' },
          ],
          usage,
        }),
      ],
      'c1'
    )
    expect(withText.map((m) => m.usage?.prompt)).toEqual([900, undefined, undefined])

    expect(
      sessionMessageToMessage({ role: 'user', content: 'q', response_meta: { usage } }, 'c1', 0)
        .usage
    ).toBeUndefined()
    expect(
      sessionMessageToMessage({ role: 'assistant', content: 'a' }, 'c1', 0).usage
    ).toBeUndefined()
  })

  it('restores abandoned attempts without attaching a later tool result to them', () => {
    const mapped = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          id: 'old',
          incomplete: true,
          superseded: true,
          parts: [
            { t: 'reasoning', text: 'thought' },
            { t: 'text', text: 'half' },
            { t: 'tool_call', call: 'call', name: 'Read', args: '{"pa' },
          ],
        }),
        nativeToolResultRow('call', 'unrelated result', { no: 2 }),
        nativeRow({ no: 3, role: 'assistant', id: 'fresh', text: 'fresh' }),
      ],
      'c1'
    )
    expect(mapped.map((m) => m.superseded)).toEqual([true, true, undefined])
    expect(mapped[0]?.reasoning_content).toBe('thought')
    expect(mapped[1]?.tool_calls?.[0]).toMatchObject({ notExecuted: true, args: '{"pa' })
    expect(mapped[1]?.tool_calls?.[0]?.result).toBeUndefined()
  })

  it('mapSessionMessages: incomplete 标到正文和拆出的 tool call 上，缺省时显式清空', () => {
    const mapped = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          incomplete: true,
          parts: [
            { t: 'text', text: '先看看' },
            { t: 'tool_call', call: 'call-a', name: 'Bash', args: '{}' },
          ],
        }),
        nativeRow({ no: 2, role: 'assistant', text: '完整' }),
      ],
      'c1'
    )
    expect(mapped.map((m) => m.incomplete)).toEqual([true, true, undefined])
    // The key is present so a reload overwrites a live flag when merging.
    expect(mapped[2]).toHaveProperty('incomplete')
  })

  // Requirement: history carries a thought's recorded time on the row that shows the thought.
  it('mapSessionMessages: reasoning_ms 落在带思考的那一行，没有记录或没有思考时为空', () => {
    const mapped = mapSessionMessages(
      [
        nativeRow({ no: 1, role: 'assistant', text: '答', reasoning: '想', reasoning_ms: 4200 }),
        nativeRow({
          no: 2,
          role: 'assistant',
          reasoning_ms: 900,
          parts: [
            { t: 'reasoning', text: '想工具' },
            { t: 'tool_call', call: 'call-a', name: 'Bash', args: '{}' },
          ],
        }),
        nativeRow({ no: 3, role: 'assistant', text: '旧消息', reasoning: '想' }),
        nativeRow({ no: 4, role: 'assistant', text: '无思考', reasoning_ms: 100 }),
      ],
      'c1'
    )
    const thought = mapped.filter((m) => m.reasoning_content)
    expect(thought.map((m) => m.reasoningMs)).toEqual([4200, 900, undefined])
    expect(mapped.find((m) => m.content === '无思考')?.reasoningMs).toBeUndefined()
  })

  it('extractUserAttachments: 提取 base64 图片', () => {
    const attachments = extractUserAttachments({
      role: 'user',
      content: '',
      user_input_multi_content: [
        { type: 'text', text: 'hi' },
        { type: 'image_url', image: { base64data: 'AAA', mime_type: 'image/jpeg' } },
      ],
    })

    expect(attachments).toEqual([{ mimeType: 'image/jpeg', data: 'AAA', url: undefined }])
  })

  it('extractUserAttachments: 优先使用 URL', () => {
    const attachments = extractUserAttachments({
      role: 'user',
      content: '',
      user_input_multi_content: [
        {
          type: 'image_url',
          image: { url: 'https://s3.example.com/img.jpg', mime_type: 'image/jpeg' },
        },
        {
          type: 'image_url',
          image: {
            url: 'https://s3.example.com/img2.jpg',
            base64data: 'BBB',
            mime_type: 'image/png',
          },
        },
      ],
    })

    expect(attachments).toHaveLength(2)
    expect(attachments[0]!.url).toBe('https://s3.example.com/img.jpg')
    expect(attachments[0]!.data).toBe('')
    expect(attachments[1]!.url).toBe('https://s3.example.com/img2.jpg')
    expect(attachments[1]!.data).toBe('BBB')
  })

  it('maps assistant image parts (base64 data URI and signed URL)', () => {
    const mapped = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          parts: [
            { t: 'image', data: 'IMG1', mime: 'image/png' },
            { t: 'image', url: 'https://s3.example.com/gen.png', mime: 'image/png' },
          ],
        }),
      ],
      'c1'
    )
    expect(mapped[0]?.images).toEqual([
      'data:image/png;base64,IMG1',
      'https://s3.example.com/gen.png',
    ])
  })

  it('buildSessionUserDisplayContent: 优先使用 msg.content', () => {
    const content = buildSessionUserDisplayContent({
      role: 'user',
      content: '  hello  ',
    })
    expect(content).toBe('  hello  ')
  })

  it('buildSessionUserDisplayContent: content 为空时使用 text parts', () => {
    const content = buildSessionUserDisplayContent({
      role: 'user',
      content: '   ',
      user_input_multi_content: [
        { type: 'text', text: 'hi' },
        { type: 'text', text: '!' },
      ],
    })
    expect(content).toBe('hi!')
  })

  it('buildSessionUserDisplayContent: 只有图片时保留空正文', () => {
    const content = buildSessionUserDisplayContent({
      role: 'user',
      content: '',
      user_input_multi_content: [
        { type: 'image_url', image: { base64data: 'IMG', mime_type: 'image/png' } },
      ],
    })
    expect(content).toBe('')
  })

  it('without a view, names only replies with a public id and reads delivery only from canonical user inbox ids', () => {
    const mapped = mapSessionMessages(
      [
        nativeRow({ no: 1, role: 'assistant', id: 'v0r3', text: 'unnamed', view: undefined }),
        nativeRow({ no: 2, role: 'assistant', id: 'reply-a', text: 'named', view: undefined }),
        nativeRow({ no: 3, role: 'user', text: 'q', client_id: 'inbox_42', view: undefined }),
        nativeRow({ no: 4, role: 'user', text: 'q', client_id: 'inbox_x', view: undefined }),
        nativeRow({ no: 5, role: 'user', text: 'q', client_id: 'inbox_0', view: undefined }),
        nativeRow({ no: 6, role: 'user', text: 'q', client_id: 'inbox_007', view: undefined }),
        nativeRow({
          no: 7,
          role: 'assistant',
          text: 'a',
          client_id: 'inbox_5',
          view: undefined,
        }),
        nativeRow({
          no: 8,
          role: 'system',
          id: 'sys-1',
          text: 's',
          client_id: 'inbox_5',
          view: undefined,
        }),
      ],
      'c'
    )
    expect(mapped.map((m) => [m.id, m.sourceMessageId, m.inboxId])).toEqual([
      ['c-1', undefined, undefined],
      ['reply-a', 'reply-a', undefined],
      ['inbox_42', 'inbox_42', 42],
      ['inbox_x', 'inbox_x', undefined],
      ['inbox_0', 'inbox_0', undefined],
      ['inbox_007', 'inbox_007', undefined],
      ['c-7', undefined, undefined],
      ['c-8', undefined, undefined],
    ])
    expect(
      nodeView({
        role: 'tool',
        client_id: 'inbox_5',
        display: { system_reminder: true },
      })
    ).toEqual({ uid: 'inbox_5' })
  })

  it('branchToConversation / branchToActivity: 条目即枝，带所在树、预览；运行状态另成一份，带树版本号', () => {
    const branch = {
      session_id: 'session_1',
      tree_id: 'tree_1',
      title: 't',
      last_message: 'last',
      pinned: true,
      updated_at: '2026-02-26T00:00:01Z',
      running: true,
      has_unread: false,
      unread_runs: [],
    }
    const conv = branchToConversation(branch)

    expect(conv).toMatchObject({ id: 'session_1', treeId: 'tree_1', sessionId: 'session_1' })
    expect(conv.pinned).toBe(true)
    expect(conv.lastMessage?.content).toBe('last')
    expect(conv).not.toHaveProperty('activity')
    expect(branchToActivity(branch, 7)).toMatchObject({ version: 7, running: true })
  })

  it('sessionMessageToMessage: tool role 会被映射成 assistant', () => {
    const msg = sessionMessageToMessage(
      {
        role: 'tool',
        content: 'tool says',
      },
      'c1',
      0
    )

    expect(msg.role).toBe('assistant')
    expect(msg.content).toBe('tool says')
  })

  it('mapSessionMessages: 从 display.web_fetch 还原 tool call 的展示元数据', () => {
    const messages = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'tc-1', name: 'WebFetch', args: '{}' }],
        }),
        nativeToolResultRow('tc-1', '# body', {
          display: {
            web_fetch: {
              title: 'Real Title',
              favicon: 'https://e.com/fav.ico',
              host: 'e.com',
              url: 'https://e.com',
            },
          },
        }),
      ],
      'c1'
    )

    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'tc-1')?.tool_calls?.[0]
    expect(tc?.result).toBe('# body')
    expect(tc?.meta?.webFetch).toMatchObject({
      title: 'Real Title',
      favicon: 'https://e.com/fav.ico',
      host: 'e.com',
    })
  })

  it('mapSessionMessages: 无 display 时 tool call 不带 meta', () => {
    const messages = mapSessionMessages(
      [
        nativeRow({
          no: 2,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'tc-2', name: 'WebFetch', args: '{}' }],
        }),
        nativeToolResultRow('tc-2', 'plain'),
      ],
      'c1'
    )

    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'tc-2')?.tool_calls?.[0]
    expect(tc?.result).toBe('plain')
    expect(tc?.meta).toBeUndefined()
    expect(tc?.images).toBeUndefined()
  })

  it('mapSessionMessages: Read 读图的结果带回签名后的图片', () => {
    const messages = mapSessionMessages(
      [
        nativeRow({
          no: 3,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'tc-3', name: 'Read', args: '{}' }],
        }),
        nativeToolResultRow('tc-3', 'Read image: /tmp/a.png (8x8, 69B)', {
          images: [
            {
              t: 'image',
              url: 'https://s3.example.com/u/1/a.png?signed=1',
              mime: 'image/png',
              key: 'u/1/a.png',
            },
          ],
        }),
      ],
      'c1'
    )

    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'tc-3')?.tool_calls?.[0]
    expect(tc?.result).toBe('Read image: /tmp/a.png (8x8, 69B)')
    expect(tc?.images).toEqual(['https://s3.example.com/u/1/a.png?signed=1'])
  })
})

it('restores tool output metadata independently of web metadata', () => {
  const output = {
    path: '/tmp/result.txt',
    environment_id: 'env',
    original_bytes: 40000,
    saved_bytes: 40000,
    complete: true,
    preview: 'preview',
  }
  for (const toolName of ['exec_command', 'WebFetch']) {
    const messages = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'saved', name: toolName, args: '{}' }],
        }),
        nativeToolResultRow('saved', 'preview and pointer', {
          display: { tool_output: output, web_fetch: { title: 'Title' } },
        }),
      ],
      'c1'
    )
    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'saved')?.tool_calls?.[0]
    expect(tc?.meta?.toolOutput).toEqual(output)
    expect(tc?.meta?.webFetch?.title).toBe('Title')
    expect(tc?.result).toBe('preview and pointer')
  }
})

it('without a view, hides user notices, omits injections, and keeps non-user reminders visible', () => {
  const mapped = mapSessionMessages(
    [
      nativeRow({ no: 1, role: 'user', text: 'queued', client_id: 'inbox_1', view: undefined }),
      nativeRow({
        no: 2,
        role: 'user',
        text: '<system-reminder kind="task_notification">done</system-reminder>',
        client_id: 'inbox_2',
        display: { system_reminder: true },
        view: undefined,
      }),
      nativeRow({
        no: 3,
        role: 'user',
        text: 'not a notice',
        display: { system_reminder: false },
        view: undefined,
      }),
      nativeRow({
        no: 4,
        role: 'assistant',
        text: 'imported reply with display',
        display: { system_reminder: true },
        view: undefined,
      }),
      nativeRow({
        no: 5,
        role: 'system',
        text: 'system note',
        display: { system_reminder: true },
        view: undefined,
      }),
      nativeRow({
        no: 6,
        role: 'injection',
        text: '<todo_reminder>hidden</todo_reminder>',
        view: undefined,
      }),
    ],
    'conv'
  )
  expect(mapped.map((m) => [m.role, !!m.hidden, !!m.notice])).toEqual([
    ['user', false, false],
    ['user', true, true],
    ['user', false, false],
    ['assistant', false, false],
    ['system', false, false],
  ])
  expect(mapped[0]!.inboxId).toBe(1)
  expect(mapped[1]!.inboxId).toBe(2)
  // Kept verbatim: the bubble shows it as raw text, escaping only where it renders markdown.
  expect(mapped[1]!.content).toBe(
    '<system-reminder kind="task_notification">done</system-reminder>'
  )
})

it('restores background receipt metadata without parsing its text', () => {
  const messages = mapSessionMessages(
    [
      nativeRow({
        role: 'assistant',
        parts: [{ t: 'tool_call', call: 'call', name: 'exec_command', args: '{}' }],
      }),
      nativeToolResultRow('call', 'plain receipt', {
        display: { background_task: { task_id: 'task', status: 'running' } },
      }),
    ],
    'conv'
  )
  expect(messages.find((m) => m.tool_calls?.length)?.tool_calls?.[0]).toMatchObject({
    result: 'plain receipt',
    meta: { backgroundTask: { task_id: 'task', status: 'running' } },
  })
})

it.each(['completed', 'failed', 'cancelled', 'timed_out', 'interrupted'])(
  'restores typed %s notifications and keeps original text',
  (status) => {
    const reminder = { type: 'background_task', task_id: 'task', status, output: 'DONE\n' }
    const [message] = mapSessionMessages(
      [
        nativeRow({
          role: 'user',
          text: '<system-reminder>DONE</system-reminder>',
          display: { system_reminder: reminder },
        }),
      ],
      'conv'
    )
    expect(message).toMatchObject({ notice: true, hidden: true, systemReminder: reminder })
    expect(message?.content).toBe('<system-reminder>DONE</system-reminder>')
  }
)

it('restores awaiting-input notices of a running command', () => {
  const reminder = { type: 'background_task_input', task_id: 'task', tail: 'Continue? [y/N] ' }
  const [message] = mapSessionMessages(
    [
      nativeRow({
        role: 'user',
        text: '<system-reminder>may be waiting for input</system-reminder>',
        display: { system_reminder: reminder },
      }),
    ],
    'conv'
  )
  expect(message).toMatchObject({ notice: true, hidden: true, systemReminder: reminder })
})

// A silent read prints nothing, so its reminder carries an empty tail.
it('keeps an awaiting-input reminder whose tail is empty', () => {
  const reminder = { type: 'background_task_input', task_id: 'task', tail: '' }
  const [message] = mapSessionMessages(
    [
      nativeRow({
        role: 'user',
        text: '<system-reminder>may be waiting for input</system-reminder>',
        display: { system_reminder: reminder },
      }),
    ],
    'conv'
  )
  expect(message).toMatchObject({ notice: true, hidden: true, systemReminder: reminder })
})

it.each([
  { type: 'future_kind' },
  { type: 'background_task', task_id: 42, status: 'completed', output: 'DONE' },
  { type: 'background_task_input', task_id: '', tail: 'x' },
  { type: 'background_task_input', task_id: 'task' },
])('falls back to a generic notice for unknown or malformed reminder metadata', (reminder) => {
  const [message] = mapSessionMessages(
    [
      nativeRow({
        role: 'user',
        text: 'original notice',
        display: { system_reminder: reminder },
      }),
    ],
    'conv'
  )
  expect(message).toMatchObject({ notice: true, content: 'original notice' })
  expect(message?.systemReminder).toBeUndefined()
})

it.each([
  ['completed', '后台任务已完成'],
  ['failed', '后台任务失败'],
  ['running', '后台任务通知'],
])(
  'normalizes boolean-marker notices from sibling status identically for live plain output and wrapped history (%s)',
  (status, label) => {
    const display = { system_reminder: true, source: 'background_task:exec-1', status }
    const live = inboxNoticeToMessage(
      {
        role: 'user',
        content: 'task stdout',
        extra: { _message_uid: 'inbox_9', _display: display },
      },
      'conv',
      0
    )
    const [reloaded] = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'user',
          client_id: 'inbox_9',
          text: `<system-reminder kind="task_notification" source="background_task:exec-1" status="${status}">\ntask stdout\n</system-reminder>`,
          display,
          view: { uid: 'inbox_9', notice: true, inbox_seq: 9 },
        }),
      ],
      'conv'
    )
    const expectedReminder = {
      type: 'task_notification',
      status,
      source: 'background_task:exec-1',
    }
    expect(live.systemReminder).toEqual(expectedReminder)
    expect(reloaded?.systemReminder).toEqual(expectedReminder)
    expect(systemNoticeLabel(live)).toBe(label)
    expect(reloaded ? systemNoticeLabel(reloaded) : undefined).toBe(label)
  }
)

it('keeps wrapper parsing fallback for boolean-marker notices without sibling status', () => {
  const [wrapped, plain] = mapSessionMessages(
    [
      nativeRow({
        no: 1,
        role: 'user',
        text: '<system-reminder kind="task_notification" status="failed">boom</system-reminder>',
        display: { system_reminder: true },
        view: { notice: true },
      }),
      nativeRow({
        no: 2,
        role: 'user',
        text: 'plain notice',
        display: { system_reminder: true },
        view: { notice: true },
      }),
    ],
    'conv'
  )
  expect(wrapped?.systemReminder).toBeUndefined()
  expect(wrapped ? systemNoticeLabel(wrapped) : undefined).toBe('后台任务失败')
  expect(plain?.systemReminder).toBeUndefined()
  expect(plain ? systemNoticeLabel(plain) : undefined).toBeUndefined()
})

it('restores a settled AskUserQuestion card from display metadata', () => {
  const askUser = {
    status: 'answered',
    answers: [{ selected: ['Postgres'] }],
  }
  const messages = mapSessionMessages(
    [
      nativeRow({
        role: 'assistant',
        parts: [{ t: 'tool_call', call: 'call', name: 'AskUserQuestion', args: '{}' }],
      }),
      nativeToolResultRow('call', 'User has answered your questions', {
        display: { ask_user_question: askUser },
      }),
    ],
    'conv'
  )
  expect(messages.find((m) => m.tool_calls?.length)?.tool_calls?.[0]?.meta?.askUser).toEqual(
    askUser
  )
})

it.each(['cancelled', 'superseded'] as const)(
  'restores a %s AskUserQuestion card from display metadata',
  (status) => {
    const messages = mapSessionMessages(
      [
        nativeRow({
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'call', name: 'AskUserQuestion', args: '{}' }],
        }),
        nativeToolResultRow('call', 'closed', {
          display: { ask_user_question: { status } },
        }),
      ],
      'conv'
    )
    expect(messages.find((m) => m.tool_calls?.length)?.tool_calls?.[0]?.meta?.askUser).toEqual({
      status,
    })
  }
)

describe('sub-agent mapping', () => {
  const branch = {
    session_id: 'session_child',
    tree_id: 'tree_child',
    title: 'Explore',
    last_message: '',
    pinned: false,
    updated_at: '2026-09-29T00:00:00Z',
    running: false,
    has_unread: false,
    unread_runs: [],
  }

  it('branchToConversation: 子 agent 起的枝带上 origin，用户的枝不带（后端对用户枝不下发）', () => {
    const origin = {
      kind: 'agent',
      parent_tree_id: 'tree_parent',
      parent_session_id: 'session_parent',
      spawned_by_agent_name: 'common',
      task: 'Explore',
    }
    expect(branchToConversation({ ...branch, origin }).origin).toEqual(origin)
    expect(branchToConversation(branch).origin).toBeUndefined()
  })

  it('mapSessionMessages: 从 display.subagent 还原 Agent 工具的子会话元数据', () => {
    const subagent = { status: 'completed', agent_name: 'common' }
    const messages = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          parts: [{ t: 'tool_call', call: 'tc-a', name: 'Agent', args: '{}' }],
        }),
        nativeToolResultRow('tc-a', 'status: completed', { display: { subagent } }),
      ],
      'c1'
    )
    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'tc-a')?.tool_calls?.[0]
    expect(tc?.meta?.subagent).toEqual(subagent)
  })
})

describe('native wire.Node row mapping', () => {
  it('maps native rows directly without reading Pinia, keeping raw model/agent ids for reactive views', () => {
    const rows: NativeMessageRow[] = [
      {
        no: 1,
        parent_no: 0,
        branch_id: 'b1',
        created_at: '2026-11-22T00:00:00Z',
        starts_branch: false,
        node: {
          id: 'n1',
          role: 'user',
          client_id: 'inbox_5',
          parts: [
            { t: 'text', text: 'check image' },
            { t: 'image', key: 'k-img', url: 'https://signed/img.png', mime: 'image/png' },
          ],
          view: { uid: 'inbox_5', inbox_seq: 5 },
        },
      },
      {
        no: 2,
        parent_no: 1,
        branch_id: 'b1',
        created_at: '2026-11-22T00:00:01Z',
        starts_branch: true,
        siblings: {
          current: 2,
          total: 2,
          options: [
            { no: 2, branch_id: 'b1' },
            { no: 9, branch_id: 'b2' },
          ],
        },
        node: {
          id: 'reply-uid',
          role: 'assistant',
          origin: {
            run: 'r1',
            mode: 'agent',
            agent: 'ag-1',
            agent_name: 'Imported Name',
            model: 'm-1',
            upstream: 'Claude Upstream',
          },
          reasoning_ms: 1500,
          usage: { input: 200, cache_read: 100, output: 50, total: 250 },
          parts: [
            { t: 'reasoning', text: 'thinking...' },
            { t: 'text', text: 'calling tool' },
            { t: 'image', data: 'QUJD', mime: 'image/png' },
            { t: 'tool_call', call: 'tc-1', name: 'Read', args: '{"path":"a.png"}' },
          ],
          view: { uid: 'reply-uid' },
        },
      },
      {
        no: 3,
        parent_no: 2,
        branch_id: 'b1',
        created_at: '2026-11-22T00:00:02Z',
        starts_branch: false,
        node: {
          id: 'n3',
          role: 'tool',
          parts: [
            { t: 'tool_result', call: 'tc-1', name: 'Read', status: 'ok', text: 'Read image' },
            { t: 'image', url: 'https://signed/tool.png', mime: 'image/png' },
          ],
          view: {},
        },
      },
      {
        no: 4,
        parent_no: 3,
        branch_id: 'b1',
        created_at: '2026-11-22T00:00:03Z',
        starts_branch: false,
        node: {
          id: 'n4',
          role: 'user',
          client_id: 'inbox_6',
          parts: [{ t: 'text', text: '<system-reminder>done</system-reminder>' }],
          display: {
            system_reminder: {
              type: 'background_task',
              task_id: 't1',
              status: 'completed',
              output: 'ok',
            },
          },
          view: { uid: 'inbox_6', notice: true, inbox_seq: 6 },
        },
      },
    ]

    const mapped = mapSessionMessages(rows, 'b1')
    markContextStart(mapped, { no: 2, uid: 'reply-uid' })

    expect(mapped[0]).toMatchObject({
      id: 'inbox_5',
      dbId: 1,
      inboxId: 5,
      content: 'check image',
      attachments: [
        { mimeType: 'image/png', url: 'https://signed/img.png', s3Key: 'k-img', data: '' },
      ],
    })
    expect(mapped[1]).toMatchObject({
      id: 'reply-uid',
      dbId: 2,
      agent: 'ag-1',
      agent_name: 'Imported Name',
      model: 'Claude Upstream',
      speakerModel: 'm-1',
      reasoning_content: 'thinking...',
      reasoningMs: 1500,
      images: ['data:image/png;base64,QUJD'],
      usage: { prompt: 200, completion: 50, cached: 100 },
      compactedAbove: true,
      startsBranch: true,
      branch: { current: 2, total: 2 },
    })
    expect(mapped[2]?.tool_calls?.[0]).toMatchObject({
      id: 'tc-1',
      result: 'Read image',
      images: ['https://signed/tool.png'],
    })
    expect(mapped[3]).toMatchObject({
      hidden: true,
      notice: true,
      inboxId: 6,
      systemReminder: { type: 'background_task', task_id: 't1', status: 'completed', output: 'ok' },
    })
  })

  it('follows the server view over ids and display when the row carries one', () => {
    const reminder = { type: 'background_task', task_id: 't', status: 'completed', output: 'ok' }
    const mapped = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          id: 'v0r1',
          text: 'a',
          view: { uid: 'reply-a' },
        }),
        nativeRow({ no: 2, role: 'assistant', id: 'reply-b', text: 'b', view: { notice: true } }),
        nativeRow({
          no: 3,
          role: 'user',
          text: 'c',
          client_id: 'inbox_3',
          view: {},
        }),
        nativeRow({
          no: 4,
          role: 'user',
          text: 'd',
          client_id: 'k-4',
          view: { uid: 'k-4', inbox_seq: 9 },
        }),
        nativeRow({
          no: 5,
          role: 'user',
          text: 'e',
          display: { system_reminder: reminder },
          view: {},
        }),
        nativeRow({ no: 6, role: 'user', text: 'f', view: { uid: '', notice: true } }),
        nativeRow({ no: 7, role: 'injection', text: 'g', view: {} }),
      ],
      'c'
    )
    expect(mapped.map((m) => [m.id, m.sourceMessageId, !!m.hidden, !!m.notice, m.inboxId])).toEqual(
      [
        ['reply-a', 'reply-a', false, false, undefined],
        ['c-2', undefined, false, false, undefined],
        ['c-3', undefined, false, false, undefined],
        ['k-4', 'k-4', false, false, 9],
        ['c-5', undefined, false, false, undefined],
        ['c-6', undefined, true, true, undefined],
      ]
    )
    // The reminder is still the bubble's payload; only the view classifies the row.
    expect(mapped[4]?.systemReminder).toEqual(reminder)
  })

  it('strips builtin: agent ids and keeps raw origin.model without eager store lookup', () => {
    const rows: NativeMessageRow[] = [
      nativeRow({
        no: 1,
        role: 'assistant',
        id: 'r1',
        text: 'by catalogId',
        origin: { mode: 'agent', agent: 'builtin:agent', model: 'mdl_a' },
      }),
      nativeRow({
        no: 2,
        parent_no: 1,
        role: 'assistant',
        id: 'r2',
        text: 'by key',
        origin: { mode: 'chat', agent: 'builtin:chat', model: 'model-a' },
      }),
    ]

    const mapped = mapSessionMessages(rows, 'b1')
    expect(mapped[0]).toMatchObject({ model: 'mdl_a', speakerModel: 'mdl_a', agent: undefined })
    expect(mapped[1]).toMatchObject({ model: 'model-a', speakerModel: 'model-a', agent: undefined })
  })
})
