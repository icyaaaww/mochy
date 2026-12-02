import { describe, expect, it } from 'vitest'
import { createAgUiStreamHandler } from './agUiStreamHandler'
import { applyImageContentEvent, resultImageItems } from './agUiImageEvents'
import type { Message } from '@/features/chat/types'
import { upcast } from '@/shared/api/sse/mochyProfile'
import type { AguiEvent, AguiEventOf } from '@/shared/types/agui'

function createMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 'msg-1',
    conversationId: 'branch-1',
    role: 'assistant',
    content: '',
    timestamp: 1000,
    status: 'streaming',
    ...overrides,
  }
}

describe('agUiImageEvents and stream handler image extensions', () => {
  it('deduplicates replayed image_content events by ref while updating signed URLs', () => {
    const msg = createMessage()

    const first = applyImageContentEvent(msg, {
      url: 'https://signed.example.test/v1.png',
      s3_key: 'images/generated/pic.png',
      mime_type: 'image/png',
      ref: 'attachment:/node-1/0',
    })
    expect(first).toBe(true)
    expect(msg.images).toEqual(['https://signed.example.test/v1.png'])
    expect(msg.imageItems).toEqual([
      {
        src: 'https://signed.example.test/v1.png',
        s3Key: 'images/generated/pic.png',
        mimeType: 'image/png',
        ref: 'attachment:/node-1/0',
      },
    ])

    const replay = applyImageContentEvent(msg, {
      url: 'https://signed.example.test/v2.png',
      s3_key: 'images/generated/pic.png',
      mime_type: 'image/png',
      ref: 'attachment:/node-1/0',
    })
    expect(replay).toBe(false)
    expect(msg.images).toEqual(['https://signed.example.test/v2.png'])
    expect(msg.imageItems).toHaveLength(1)
    expect(msg.imageItems?.[0]?.src).toBe('https://signed.example.test/v2.png')
  })

  it.each(['merged', 'split'] as const)(
    'puts a generated image item, its source_ref and image_gen on the tool call (%s result)',
    (form) => {
      const image = {
        url: 'https://signed.example.test/gen.png',
        s3_key: 'images/generated/gen.png',
        mime_type: 'image/png',
        ref: 'attachment:/tool-1/0',
        source_ref: 'attachment:/node-u/0',
      }
      const imageGen = {
        model: 'gpt-image',
        model_name: 'GPT Image',
        params: { aspect_ratio: '16:9', n: 2 },
        revised_prompt: 'revised sunrise',
        blocked_count: 1,
      }
      const result: AguiEvent[] =
        form === 'merged'
          ? [
              {
                type: 'TOOL_CALL_RESULT',
                messageId: 'n2',
                toolCallId: 'tc-1',
                role: 'tool',
                content: [
                  { type: 'text', text: 'done' },
                  {
                    type: 'image',
                    source: { type: 'url', value: image.url, mimeType: 'image/png' },
                  },
                ],
                metadata: { 'mochy.images': [image], 'mochy.display': { image_gen: imageGen } },
              },
            ]
          : [
              {
                type: 'TOOL_CALL_RESULT',
                messageId: 'n2',
                toolCallId: 'tc-1',
                role: 'tool',
                content: 'done',
              },
              {
                type: 'CUSTOM',
                name: 'mochy.tool_result_metadata',
                value: { tool_call_id: 'tc-1', images: [image], image_gen: imageGen },
              },
            ]
      const handler = createAgUiStreamHandler({
        getConversationId: () => 'branch-1',
        messagesMap: { value: {} as Record<string, Message[]> },
        onRunComplete: () => {},
      })
      const events: AguiEvent[] = [
        { type: 'RUN_STARTED', threadId: 't', runId: 'r', metadata: { 'mochy.profile': 3 } },
        {
          type: 'TOOL_CALL_START',
          toolCallId: 'tc-1',
          toolCallName: 'generate_image',
          parentMessageId: 'n1',
        },
        { type: 'TOOL_CALL_END', toolCallId: 'tc-1' },
        ...result,
      ]
      for (const event of events) handler.handleEvent(event)

      const tc = handler.findTC('tc-1')?.tc
      expect(tc?.images).toEqual(['https://signed.example.test/gen.png'])
      expect(tc?.imageItems).toEqual([
        {
          src: 'https://signed.example.test/gen.png',
          s3Key: 'images/generated/gen.png',
          mimeType: 'image/png',
          ref: 'attachment:/tool-1/0',
          sourceRef: 'attachment:/node-u/0',
        },
      ])
      expect(tc?.meta?.imageGen).toEqual(imageGen)
    }
  )

  it('reads RUN_STARTED image params from a profile 3 stream', () => {
    const messagesMap = { value: { 'branch-1': [] as Message[] } }
    const handler = createAgUiStreamHandler({
      getConversationId: () => 'branch-1',
      messagesMap,
      onRunComplete: () => {},
    })
    handler.handleEvent({
      type: 'RUN_STARTED',
      threadId: 'tree-1',
      runId: 'run-1',
      metadata: { 'mochy.profile': 3, 'mochy.imageParams': { aspectRatio: '1:1', n: 1 } },
    })
    expect(handler.state.streamImageParams).toEqual({ aspect_ratio: '1:1', n: 1 })
    expect(messagesMap.value['branch-1']?.[0]?.runImageParams).toEqual({
      aspect_ratio: '1:1',
      n: 1,
    })
  })

  it('propagates RUN_STARTED.imageParams onto the streaming assistant placeholder and handles CUSTOM image events', () => {
    const messagesMap = { value: { 'branch-1': [] as Message[] } }
    const streamHandler = createAgUiStreamHandler({
      getConversationId: () => 'branch-1',
      messagesMap,
      onRunComplete: () => {},
    })
    // The events as a server before profile 3 writes them.
    const handler = {
      state: streamHandler.state,
      handleEvent: (event: Parameters<typeof upcast>[0]) =>
        streamHandler.handleEvent(upcast(event)),
    }

    handler.handleEvent({
      type: 'RUN_STARTED',
      threadId: 'tree-1',
      sessionId: 'branch-1',
      runId: 'run-1',
      model: 'gpt-image',
      mode: 'chat',
      imageParams: { aspectRatio: '16:9', n: 2, resolution: '2K' },
    })

    const list = messagesMap.value['branch-1'] ?? []
    expect(handler.state.streamImageParams).toEqual({
      aspect_ratio: '16:9',
      n: 2,
      resolution: '2K',
    })
    expect(list).toHaveLength(1)
    expect(list[0]?.runImageParams).toEqual({
      aspect_ratio: '16:9',
      n: 2,
      resolution: '2K',
    })

    handler.handleEvent({
      type: 'CUSTOM',
      name: 'image_content',
      value: {
        messageId: 'm-img',
        url: 'https://signed.example.test/out0.png',
        s3_key: 'images/generated/out0.png',
        mime_type: 'image/png',
        ref: 'attachment:/m-img/0',
      },
    })

    expect(list[0]?.imageItems).toEqual([
      {
        src: 'https://signed.example.test/out0.png',
        s3Key: 'images/generated/out0.png',
        mimeType: 'image/png',
        ref: 'attachment:/m-img/0',
      },
    ])

    // Post-commit CUSTOM message_display populates live imageGen metadata.
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'message_display',
      value: {
        messageId: 'm-img',
        image_gen: {
          model: 'gpt-image',
          model_name: 'GPT Image',
          requested_count: 2,
          revised_prompt: 'neon city',
        },
      },
    })
    expect(list[0]?.imageGen).toEqual({
      model: 'gpt-image',
      model_name: 'GPT Image',
      requested_count: 2,
      revised_prompt: 'neon city',
    })

    // round_discard clears discarded row and resets active placeholder imageGen.
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'round_discard',
      value: { message_id: 'm-img', preserved: false },
    })
    expect(list.some((m) => m.imageGen !== undefined)).toBe(false)
  })

  it('retains failed-sign image_content events with s3_key/ref so the grid shows an expired Refresh state', () => {
    const msg = createMessage()
    const added = applyImageContentEvent(msg, {
      s3_key: 'images/generated/unsigned.png',
      mime_type: 'image/png',
      ref: 'attachment:/node-fail/0',
    })
    expect(added).toBe(true)
    expect(msg.images).toEqual([])
    expect(msg.imageItems).toEqual([
      {
        src: '',
        s3Key: 'images/generated/unsigned.png',
        mimeType: 'image/png',
        ref: 'attachment:/node-fail/0',
      },
    ])
  })

  it('keeps the origin key and source reference image_content carries', () => {
    const msg = createMessage()
    applyImageContentEvent(msg, {
      url: 'https://signed.example.test/c.png',
      s3_key: 'images/scaled/c.png',
      mime_type: 'image/png',
      ref: 'attachment:/node-2/0',
      source_ref: 'attachment:/node-1/0',
      origin_key: 'key:images/generated/a.png',
    })
    expect(msg.imageItems?.[0]).toMatchObject({
      sourceRef: 'attachment:/node-1/0',
      originKey: 'key:images/generated/a.png',
    })
  })
})

describe('a profile 3 tool result', () => {
  const result = (
    content: AguiEventOf<'TOOL_CALL_RESULT'>['content'],
    images?: unknown
  ): AguiEventOf<'TOOL_CALL_RESULT'> => ({
    type: 'TOOL_CALL_RESULT',
    messageId: 'n2',
    toolCallId: 'tc-1',
    role: 'tool',
    content,
    ...(images ? { metadata: { 'mochy.images': images } } : {}),
  })
  const urlPart = (value: string) => ({
    type: 'image' as const,
    source: { type: 'url' as const, value, mimeType: 'image/png' },
  })

  it('takes its images, in order and an unsigned one in place, from mochy.images alone', () => {
    const items = resultImageItems(
      result(
        [{ type: 'text', text: 'done' }, urlPart('https://signed.example.test/b.png')],
        [
          { s3_key: 'k/a.png', mime_type: 'image/png', ref: 'attachment:/t1/0', origin_key: 'o-a' },
          {
            url: 'https://signed.example.test/b.png',
            s3_key: 'k/b.png',
            mime_type: 'image/png',
            ref: 'attachment:/t1/1',
            origin_key: 'o-b',
          },
        ]
      )
    )
    expect(items).toEqual([
      {
        src: '',
        s3Key: 'k/a.png',
        mimeType: 'image/png',
        ref: 'attachment:/t1/0',
        originKey: 'o-a',
      },
      {
        src: 'https://signed.example.test/b.png',
        s3Key: 'k/b.png',
        mimeType: 'image/png',
        ref: 'attachment:/t1/1',
        originKey: 'o-b',
      },
    ])
  })

  it('takes no image from content parts without mochy.images', () => {
    expect(resultImageItems(result([urlPart('https://signed.example.test/x.png')]))).toEqual([])
  })
})
