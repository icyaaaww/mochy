import { describe, expect, it } from 'vitest'
import type { Conversation, Message } from '../types'
import {
  PREVIEW_CHARS,
  conversationTitle,
  lastTextPreview,
  matchedFormerTitle,
  previewMessage,
} from './conversationPreview'

const conversation = (title: string | undefined, lastMessage?: string) =>
  ({
    id: 'c1',
    title,
    lastMessage: lastMessage === undefined ? undefined : { content: lastMessage },
  }) as unknown as Conversation

describe('conversationTitle', () => {
  it('keeps a real title', () => {
    expect(conversationTitle(conversation('  部署排查  '))).toBe('部署排查')
  })

  it('shows the stored placeholder title as 新对话', () => {
    expect(conversationTitle(conversation('New Chat', '你好'))).toBe('新对话')
  })

  it('falls back to the last message when there is no title', () => {
    expect(conversationTitle(conversation('', '帮我看下日志'))).toBe('帮我看下日志')
  })

  it('truncates a long last message to 28 characters', () => {
    const long = '一'.repeat(40)
    expect(conversationTitle(conversation(undefined, long))).toBe(`${'一'.repeat(28)}...`)
  })

  it('calls an untitled conversation without messages 新对话', () => {
    expect(conversationTitle(conversation(undefined))).toBe('新对话')
    expect(conversationTitle(conversation('   ', '   '))).toBe('新对话')
  })
})

// Requirements: the list keeps the first 100 characters of the last text bubble and
// nothing else of it (no tools, attachments or reasoning); a tool turn or a hidden
// message is not a text bubble; characters are code points, so emoji stay whole.
const message = (id: string, extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: 'c',
  role: 'assistant',
  content: id,
  timestamp: 1,
  status: 'sent',
  ...extra,
})

describe('previewMessage', () => {
  it('keeps the first 100 characters and identity, dropping everything else', () => {
    const long = 'a'.repeat(PREVIEW_CHARS + 50)
    const preview = previewMessage(
      message('m1', {
        content: long,
        reasoning_content: 'thinking',
        tool_calls: [
          { id: 't', name: 'Read', status: 'done', args: '{}', result: 'x'.repeat(1e5) },
        ],
        attachments: [],
      })
    )
    expect(preview).toEqual({
      id: 'm1',
      conversationId: 'c',
      role: 'assistant',
      content: 'a'.repeat(PREVIEW_CHARS),
      timestamp: 1,
    })
  })

  it('keeps a short message whole', () => {
    expect(previewMessage(message('hi')).content).toBe('hi')
  })

  it('counts an emoji as one character and never splits it', () => {
    const content = '😀'.repeat(PREVIEW_CHARS + 1)
    expect(previewMessage(message('e', { content })).content).toBe('😀'.repeat(PREVIEW_CHARS))
  })
})

describe('lastTextPreview', () => {
  it('is undefined with no text bubble', () => {
    expect(lastTextPreview([])).toBeUndefined()
    expect(lastTextPreview([message('t', { content: '' })])).toBeUndefined()
  })

  it('skips trailing tool turns and hidden messages for the last text bubble', () => {
    const preview = lastTextPreview([
      message('u', { role: 'user', content: 'question' }),
      message('a', { content: 'answer' }),
      message('tool', { content: '  ', tool_calls: [] }),
      message('notice', { role: 'user', content: 'system', hidden: true }),
    ])
    expect(preview?.id).toBe('a')
    expect(preview?.content).toBe('answer')
  })

  it('takes a user message when it is the last text', () => {
    expect(
      lastTextPreview([
        message('a', { content: 'answer' }),
        message('u', { role: 'user', content: 'next' }),
      ])?.content
    ).toBe('next')
  })
})

describe('matchedFormerTitle', () => {
  it('returns the newest matching former title case-insensitively when current title does not match', () => {
    const conv = {
      title: '数据库索引优化',
      previousTitles: ['Redis 缓存穿透排查', '初始缓存问题'],
    }
    expect(matchedFormerTitle(conv, 'redis')).toBe('Redis 缓存穿透排查')
    expect(matchedFormerTitle(conv, '初始')).toBe('初始缓存问题')
  })

  it('returns undefined when current title already matches or query is blank', () => {
    const conv = {
      title: '缓存穿透与索引优化',
      previousTitles: ['缓存穿透排查'],
    }
    expect(matchedFormerTitle(conv, '缓存')).toBeUndefined()
    expect(matchedFormerTitle(conv, '   ')).toBeUndefined()
    expect(matchedFormerTitle(conv, undefined)).toBeUndefined()
  })
})
