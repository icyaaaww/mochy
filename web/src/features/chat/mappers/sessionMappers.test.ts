import { describe, expect, it } from 'vitest'
import type { SessionMessage } from '@/shared/types'
import {
  buildSessionUserDisplayContent,
  extractAssistantImages,
  extractUserAttachments,
  mapSessionMessages,
  sessionMessageToMessage,
  branchToActivity,
  branchToConversation,
} from '@/features/chat/mappers/sessionMappers'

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
    const source: SessionMessage = {
      id: 1,
      role: 'assistant',
      content: 'checking',
      parent_id: 42,
      tool_calls: [
        { id: 'call-a', function: { name: 'WebFetch', arguments: '{}' } },
        { id: 'call-b', function: { name: 'WebFetch', arguments: '{}' } },
      ],
    }
    const mapped = mapSessionMessages(
      [
        source,
        { role: 'user', content: 'no database ID' },
        { id: 3, role: 'user', content: 'has database ID' },
        { role: 'tool', content: 'result a', tool_call_id: 'call-a' },
        { role: 'tool', content: 'result b', tool_call_id: 'call-b' },
      ],
      'c1'
    )
    expect(new Set(mapped.map((message) => message.id)).size).toBe(mapped.length)
    expect(mapped[0]!.id).toBe('c1-1')
    expect(mapped[1]).toMatchObject({ dbId: 1, parentDbId: 42 })
    expect(mapped[1]!.tool_calls![0]!.result).toBe('result a')
    expect(mapped[2]!.tool_calls![0]!.result).toBe('result b')
    const withoutText = mapSessionMessages([{ ...source, content: '' }], 'c1')
    expect(withoutText.map((message) => message.id)).toEqual(
      mapped.slice(1, 3).map((message) => message.id)
    )
  })

  it('folds each tool result into its own call wherever the result appears', () => {
    const call = (id: string): SessionMessage => ({
      role: 'assistant',
      content: '',
      tool_calls: [{ id, function: { name: 'Bash', arguments: '{}' } }],
    })
    const mapped = mapSessionMessages(
      [
        call('a'),
        call('b'),
        { role: 'user', content: 'between' },
        { role: 'tool', content: 'result b', tool_call_id: 'b' },
        { role: 'tool', content: 'result a', tool_call_id: 'a' },
        { role: 'tool', content: 'orphan', tool_call_id: 'missing' },
      ],
      'c1'
    )
    const results = mapped.flatMap((m) => m.tool_calls ?? []).map((tc) => [tc.id, tc.result])
    expect(results).toEqual([
      ['a', 'result a'],
      ['b', 'result b'],
    ])
  })

  it('gives a reused tool call id the result of its latest call', () => {
    const call: SessionMessage = {
      role: 'assistant',
      content: '',
      tool_calls: [{ id: 'same', function: { name: 'Bash', arguments: '{}' } }],
    }
    const mapped = mapSessionMessages(
      [call, { role: 'tool', content: 'first', tool_call_id: 'same' }, call],
      'c1'
    )
    const second = mapSessionMessages(
      [call, call, { role: 'tool', content: 'later', tool_call_id: 'same' }],
      'c1'
    )
    expect(mapped.map((m) => m.tool_calls?.[0]?.result)).toEqual(['first', undefined])
    expect(second.map((m) => m.tool_calls?.[0]?.result)).toEqual([undefined, 'later'])
  })

  it("puts a round's token usage on the first entry it maps to, assistants only", () => {
    const usage = {
      prompt_tokens: 900,
      completion_tokens: 40,
      prompt_token_details: { cached_tokens: 800 },
    }
    const toolsOnly: SessionMessage = {
      id: 7,
      role: 'assistant',
      content: '',
      tool_calls: [
        { id: 'call-a', function: { name: 'Read', arguments: '{}' } },
        { id: 'call-b', function: { name: 'Read', arguments: '{}' } },
      ],
      response_meta: { usage },
    }
    const split = mapSessionMessages([toolsOnly], 'c1')
    expect(split.map((m) => m.usage)).toEqual([
      { prompt: 900, completion: 40, cached: 800 },
      undefined,
    ])

    const withText = mapSessionMessages([{ ...toolsOnly, content: 'reading' }], 'c1')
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
        {
          id: 1,
          role: 'assistant',
          content: 'half',
          reasoning_content: 'thought',
          extra: { _message_uid: 'old', _incomplete: true, _superseded: true },
          tool_calls: [{ id: 'call', function: { name: 'Read', arguments: '{"pa' } }],
        },
        { id: 2, role: 'tool', tool_call_id: 'call', content: 'unrelated result' },
        { id: 3, role: 'assistant', content: 'fresh', extra: { _message_uid: 'fresh' } },
      ],
      'c1'
    )
    expect(mapped.map((m) => m.superseded)).toEqual([true, true, undefined])
    expect(mapped[0]?.reasoning_content).toBe('thought')
    expect(mapped[1]?.tool_calls?.[0]).toMatchObject({ notExecuted: true, args: '{"pa' })
    expect(mapped[1]?.tool_calls?.[0]?.result).toBeUndefined()
  })

  it('mapSessionMessages: extra._incomplete 标到正文和拆出的 tool call 上，缺省时显式清空', () => {
    const mapped = mapSessionMessages(
      [
        {
          id: 1,
          role: 'assistant',
          content: '先看看',
          tool_calls: [{ id: 'call-a', function: { name: 'Bash', arguments: '{}' } }],
          extra: { _incomplete: true },
        },
        { id: 2, role: 'assistant', content: '完整' },
      ],
      'c1'
    )
    expect(mapped.map((m) => m.incomplete)).toEqual([true, true, undefined])
    // The key is present so a reload overwrites a live flag when merging.
    expect(mapped[2]).toHaveProperty('incomplete')
  })

  // Requirement: history carries a thought's recorded time on the row that shows the thought.
  it('mapSessionMessages: extra._reasoning_ms 落在带思考的那一行，没有记录或没有思考时为空', () => {
    const mapped = mapSessionMessages(
      [
        {
          id: 1,
          role: 'assistant',
          content: '答',
          reasoning_content: '想',
          extra: { _reasoning_ms: 4200 },
        },
        {
          id: 2,
          role: 'assistant',
          content: '',
          reasoning_content: '想工具',
          tool_calls: [{ id: 'call-a', function: { name: 'Bash', arguments: '{}' } }],
          extra: { _reasoning_ms: 900 },
        },
        { id: 3, role: 'assistant', content: '旧消息', reasoning_content: '想' },
        { id: 4, role: 'assistant', content: '无思考', extra: { _reasoning_ms: 100 } },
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

  it('extractAssistantImages: base64 转为 data URI', () => {
    const images = extractAssistantImages({
      role: 'assistant',
      content: '',
      assistant_output_multi_content: [
        { type: 'image_url', image: { base64data: 'IMG1', mime_type: 'image/png' } },
      ],
    })

    expect(images).toEqual(['data:image/png;base64,IMG1'])
  })

  it('extractAssistantImages: 有 URL 时直接使用 URL', () => {
    const images = extractAssistantImages({
      role: 'assistant',
      content: '',
      assistant_output_multi_content: [
        {
          type: 'image_url',
          image: { url: 'https://s3.example.com/gen.png', mime_type: 'image/png' },
        },
      ],
    })

    expect(images).toEqual(['https://s3.example.com/gen.png'])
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

  it('mapSessionMessages: 从 extra._display.web_fetch 还原 tool call 的展示元数据', () => {
    const messages = mapSessionMessages(
      [
        {
          role: 'assistant',
          content: '',
          id: 1,
          tool_calls: [{ id: 'tc-1', function: { name: 'WebFetch', arguments: '{}' } }],
        },
        {
          role: 'tool',
          content: '# body',
          tool_call_id: 'tc-1',
          extra: {
            _display: {
              web_fetch: {
                title: 'Real Title',
                favicon: 'https://e.com/fav.ico',
                host: 'e.com',
                url: 'https://e.com',
              },
            },
          },
        },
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

  it('mapSessionMessages: 无 extra 时 tool call 不带 meta(向后兼容)', () => {
    const messages = mapSessionMessages(
      [
        {
          role: 'assistant',
          content: '',
          id: 2,
          tool_calls: [{ id: 'tc-2', function: { name: 'WebFetch', arguments: '{}' } }],
        },
        { role: 'tool', content: 'plain', tool_call_id: 'tc-2' },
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
        {
          role: 'assistant',
          content: '',
          id: 3,
          tool_calls: [{ id: 'tc-3', function: { name: 'Read', arguments: '{}' } }],
        },
        {
          role: 'tool',
          content: 'Read image: /tmp/a.png (8x8, 69B)',
          tool_call_id: 'tc-3',
          user_input_multi_content: [
            {
              type: 'image_url',
              image: {
                url: 'https://s3.example.com/u/1/a.png?signed=1',
                mime_type: 'image/png',
                extra: { s3_key: 'u/1/a.png' },
              },
            },
          ],
        },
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
        {
          role: 'assistant',
          content: '',
          id: 1,
          tool_calls: [{ id: 'saved', function: { name: toolName, arguments: '{}' } }],
        },
        {
          role: 'tool',
          content: 'preview and pointer',
          tool_call_id: 'saved',
          extra: { _display: { tool_output: output, web_fetch: { title: 'Title' } } },
        },
      ],
      'c1'
    )
    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'saved')?.tool_calls?.[0]
    expect(tc?.meta?.toolOutput).toEqual(output)
    expect(tc?.meta?.webFetch?.title).toBe('Title')
    expect(tc?.result).toBe('preview and pointer')
  }
})

it('mapSessionMessages: inbox 通知折叠为 system context，用户插话照常显示', () => {
  const mapped = mapSessionMessages(
    [
      { role: 'user', content: 'queued', extra: { _inbox_kind: 'user_message', _inbox_id: 1 } },
      {
        role: 'user',
        content: '<system-reminder kind="task_notification">done</system-reminder>',
        extra: { _inbox_kind: 'task_notification', _inbox_id: 2 },
      },
    ],
    'conv'
  )
  expect(mapped.map((m) => [m.role, !!m.hidden, !!m.notice])).toEqual([
    ['user', false, false],
    ['user', true, true],
  ])
  // Kept verbatim: the bubble shows it as raw text, escaping only where it renders markdown.
  expect(mapped[1]!.content).toBe(
    '<system-reminder kind="task_notification">done</system-reminder>'
  )
})

it('restores background receipt metadata without parsing its text', () => {
  const messages = mapSessionMessages(
    [
      {
        role: 'assistant',
        content: '',
        tool_calls: [
          { id: 'call', type: 'function', function: { name: 'exec_command', arguments: '{}' } },
        ],
      },
      {
        role: 'tool',
        tool_call_id: 'call',
        content: 'plain receipt',
        extra: { _display: { background_task: { task_id: 'task', status: 'running' } } },
      },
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
        {
          role: 'user',
          content: '<system-reminder>DONE</system-reminder>',
          extra: { _inbox_kind: 'task_notification', _display: { system_reminder: reminder } },
        },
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
      {
        role: 'user',
        content: '<system-reminder>may be waiting for input</system-reminder>',
        extra: { _inbox_kind: 'task_notification', _display: { system_reminder: reminder } },
      },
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
      {
        role: 'user',
        content: '<system-reminder>may be waiting for input</system-reminder>',
        extra: { _inbox_kind: 'task_notification', _display: { system_reminder: reminder } },
      },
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
      {
        role: 'user',
        content: 'original notice',
        extra: {
          _inbox_kind: 'task_notification',
          _display: { system_reminder: reminder },
        },
      },
    ],
    'conv'
  )
  expect(message).toMatchObject({ notice: true, content: 'original notice' })
  expect(message?.systemReminder).toBeUndefined()
})

it('restores a settled AskUserQuestion card from display metadata', () => {
  const askUser = {
    status: 'answered',
    answers: [{ selected: ['Postgres'] }],
  }
  const messages = mapSessionMessages(
    [
      {
        role: 'assistant',
        content: '',
        tool_calls: [
          { id: 'call', type: 'function', function: { name: 'AskUserQuestion', arguments: '{}' } },
        ],
      },
      {
        role: 'tool',
        tool_call_id: 'call',
        content: 'User has answered your questions',
        extra: { _display: { ask_user_question: askUser } },
      },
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
        {
          role: 'assistant',
          content: '',
          tool_calls: [
            {
              id: 'call',
              type: 'function',
              function: { name: 'AskUserQuestion', arguments: '{}' },
            },
          ],
        },
        {
          role: 'tool',
          tool_call_id: 'call',
          content: 'closed',
          extra: { _display: { ask_user_question: { status } } },
        },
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

  it('mapSessionMessages: 从 extra._display.subagent 还原 Agent 工具的子会话元数据', () => {
    const subagent = { status: 'completed', agent_name: 'common' }
    const messages = mapSessionMessages(
      [
        {
          role: 'assistant',
          content: '',
          id: 1,
          tool_calls: [{ id: 'tc-a', function: { name: 'Agent', arguments: '{}' } }],
        },
        {
          role: 'tool',
          content: 'status: completed',
          tool_call_id: 'tc-a',
          extra: { _display: { subagent } },
        },
      ],
      'c1'
    )
    const tc = messages.find((m) => m.tool_calls?.[0]?.id === 'tc-a')?.tool_calls?.[0]
    expect(tc?.meta?.subagent).toEqual(subagent)
  })
})
