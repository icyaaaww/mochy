import type { FrameLocator, Locator, Page } from '@playwright/test'
import { test, expect } from './fixtures/cdp'
import { extractUserText, installAgentApi } from './fixtures/agent-api'
import {
  nativeAssistantRow,
  nativeToolRow,
  nativeUserRow,
  type NativeMessagePart,
} from './fixtures/entries'

// 1x1 valid PNG data URL for deterministic offline image rendering in Playwright.
const TINY_PNG =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='

const IMAGE_MODELS = [
  {
    id: 'model-a',
    key: 'model-a',
    name: 'Claude Sonnet',
    description: '',
    position: 0,
    version: 1,
    priority: { enabled: false },
    thinking_levels: ['off', 'low', 'medium', 'high'],
    modalities: { in: ['text', 'image'], out: ['text'] },
    supports_tools: true,
  },
  {
    id: 'gpt-image',
    key: 'gpt-image',
    name: 'GPT Image',
    description: '',
    position: 1,
    version: 1,
    priority: { enabled: false },
    modalities: { in: ['text', 'image'], out: ['image'] },
    supports_tools: false,
    official_image_capabilities: {
      aspect_ratios: ['1:1', '16:9'],
      qualities: ['medium', 'high'],
      backgrounds: ['opaque', 'transparent'],
      max_n: 4,
      max_input_images: 4,
    },
  },
  {
    id: 'imagen-t2i',
    key: 'imagen-t2i',
    name: 'Imagen T2I',
    description: '',
    position: 2,
    version: 1,
    priority: { enabled: false },
    modalities: { in: ['text'], out: ['image'] },
    supports_tools: false,
    official_image_capabilities: {
      aspect_ratios: ['1:1', '16:9'],
      max_n: 4,
      max_input_images: 0,
    },
  },
]

async function installImageFixtures(page: Page) {
  const { histories } = await installAgentApi(page)
  const sentBodies: Array<{ path: string; body: Record<string, unknown> }> = []
  const runEvents = new Map<string, string>()

  await page.route('**/api/models', (r) => r.fulfill({ json: IMAGE_MODELS }))
  await page.route('**/api/tools', (r) =>
    r.fulfill({ json: { tools: [], groups: ['web', 'runner', 'image'] } })
  )

  const handleImageRun = (
    branchId: string,
    treeId: string,
    runId: string,
    execId: string,
    agent: Record<string, unknown>,
    seq: number
  ) => {
    const msgId = `img-reply-${seq}`
    const imageParams = (agent.image_params ?? {}) as Record<string, unknown>
    const events = [
      {
        type: 'RUN_STARTED',
        threadId: treeId,
        sessionId: branchId,
        runId,
        execId,
        mode: 'chat',
        model: 'gpt-image',
        imageParams: {
          ...(imageParams.aspect_ratio ? { aspectRatio: imageParams.aspect_ratio } : {}),
          ...(imageParams.n ? { n: imageParams.n } : {}),
        },
      },
      {
        type: 'CUSTOM',
        name: 'image_content',
        value: {
          messageId: msgId,
          url: TINY_PNG,
          s3_key: `images/generated/${msgId}.png`,
          mime_type: 'image/png',
          ref: `attachment:/${msgId}/0`,
          origin_key: `key:images/generated/${msgId}.png`,
        },
      },
      {
        type: 'CUSTOM',
        name: 'message_display',
        value: {
          messageId: msgId,
          image_gen: {
            model: 'gpt-image',
            model_name: 'GPT Image',
            ...(Object.keys(imageParams).length ? { params: imageParams } : {}),
          },
        },
      },
      { type: 'RUN_FINISHED', threadId: treeId, runId },
    ]
    runEvents.set(
      runId,
      events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('') + 'data: [DONE]\n\n'
    )
  }

  // The turn as the server stores it: the client re-reads history when the run ends.
  const recordImageTurn = (branchId: string, body: Record<string, unknown>, msgId: string) => {
    const history = histories.get(branchId) ?? []
    const userNo = (history.at(-1)?.no ?? 0) + 1
    history.push(
      nativeUserRow(branchId, userNo, extractUserText(body.message), {
        parentNo: history.at(-1)?.no ?? 0,
        ...(typeof body.client_id === 'string' ? { clientId: body.client_id } : {}),
      }),
      nativeAssistantRow(branchId, userNo + 1, '', {
        parentNo: userNo,
        id: msgId,
        model: 'gpt-image',
        mode: 'chat',
        parts: [
          {
            t: 'image',
            key: `images/generated/${msgId}.png`,
            url: TINY_PNG,
            mime: 'image/png',
            ref: `attachment:/${msgId}/0`,
            origin_key: `key:images/generated/${msgId}.png`,
          },
        ],
      })
    )
    histories.set(branchId, history)
  }

  // The agent turn as the server stores it: the calls, the two tool results with their
  // pictures (the Read's a scaled copy of the generated one), then the reply text.
  const recordAgentTurn = (
    branchId: string,
    body: Record<string, unknown>,
    ids: { msgId: string; tcGenId: string; tcReadId: string }
  ) => {
    const history = histories.get(branchId) ?? []
    const no = (history.at(-1)?.no ?? 0) + 1
    const origin = { model: 'model-a', mode: 'agent' }
    const tool = (row: number, call: string, name: string, text: string, image: object) => {
      const out = nativeToolRow(branchId, row, call, text)
      out.node.id = `${call}-node`
      out.node.parts = [{ t: 'tool_result', call, name, text }, image as NativeMessagePart]
      return out
    }
    history.push(
      nativeUserRow(branchId, no, extractUserText(body.message), {
        parentNo: history.at(-1)?.no ?? 0,
        ...(typeof body.client_id === 'string' ? { clientId: body.client_id } : {}),
      }),
      nativeAssistantRow(branchId, no + 1, '', {
        ...origin,
        id: `${ids.msgId}-calls`,
        parts: [
          {
            t: 'tool_call',
            call: ids.tcGenId,
            name: 'generate_image',
            args: JSON.stringify({ prompt: 'a mountain lake', aspect_ratio: '16:9' }),
          },
          {
            t: 'tool_call',
            call: ids.tcReadId,
            name: 'Read',
            args: JSON.stringify({ file_path: 'attachment:/tool-lake/0' }),
          },
        ],
      }),
      tool(no + 2, ids.tcGenId, 'generate_image', JSON.stringify({ ok: true }), {
        t: 'image',
        key: 'images/generated/tool-lake.png',
        url: TINY_PNG,
        mime: 'image/png',
        ref: 'attachment:/tool-lake/0',
        origin_key: 'key:images/generated/tool-lake.png',
      }),
      tool(no + 3, ids.tcReadId, 'Read', 'Read image: attachment:/tool-lake/0', {
        t: 'image',
        key: 'images/scaled/tool-lake.jpg',
        url: TINY_PNG,
        mime: 'image/jpeg',
        ref: 'attachment:/tool-read/0',
        source_ref: 'attachment:/tool-lake/0',
        origin_key: 'key:images/generated/tool-lake.png',
      }),
      nativeAssistantRow(branchId, no + 4, '已为你生成图片。', { ...origin, id: ids.msgId })
    )
    histories.set(branchId, history)
  }

  await page.route('**/api/branches/*/messages', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback()
    const body = (route.request().postDataJSON() ?? {}) as Record<string, unknown>
    const url = new URL(route.request().url())
    sentBodies.push({ path: url.pathname, body })

    const agent = (body.agent ?? {}) as Record<string, unknown>
    const runId =
      typeof body.key === 'string' && body.key ? body.key : `run-img-${sentBodies.length}`
    const execId = `exec-img-${sentBodies.length}`
    const branchId = url.pathname.split('/')[3] ?? 'tree-a'
    const treeId = `tree_${branchId}`

    if (agent.model === 'gpt-image') {
      handleImageRun(branchId, treeId, runId, execId, agent, sentBodies.length)
      recordImageTurn(branchId, body, `img-reply-${sentBodies.length}`)
    } else {
      const msgId = `agent-reply-${sentBodies.length}`
      const tcGenId = `tc-gen-${sentBodies.length}`
      const tcReadId = `tc-read-${sentBodies.length}`
      const events = [
        {
          type: 'RUN_STARTED',
          threadId: treeId,
          sessionId: branchId,
          runId,
          execId,
          mode: 'agent',
          model: String(agent.model ?? 'model-a'),
        },
        {
          type: 'TOOL_CALL_START',
          toolCallId: tcGenId,
          toolCallName: 'generate_image',
          parentMessageId: msgId,
        },
        {
          type: 'TOOL_CALL_ARGS',
          toolCallId: tcGenId,
          delta: JSON.stringify({ prompt: 'a mountain lake', aspect_ratio: '16:9' }),
        },
        { type: 'TOOL_CALL_END', toolCallId: tcGenId },
        {
          type: 'TOOL_CALL_RESULT',
          toolCallId: tcGenId,
          content: JSON.stringify({ ok: true, model_name: 'GPT Image' }),
        },
        {
          type: 'CUSTOM',
          name: 'tool_result_metadata',
          value: {
            tool_call_id: tcGenId,
            images: [
              {
                url: TINY_PNG,
                s3_key: 'images/generated/tool-lake.png',
                mime_type: 'image/png',
                ref: 'attachment:/tool-lake/0',
                origin_key: 'key:images/generated/tool-lake.png',
              },
            ],
            image_gen: {
              model: 'gpt-image',
              model_name: 'GPT Image',
              params: { aspect_ratio: '16:9' },
              revised_prompt: 'crisp mountain lake at dawn',
            },
          },
        },
        // The model looks at what it made: a Read of the attachment gives a scaled copy.
        {
          type: 'TOOL_CALL_START',
          toolCallId: tcReadId,
          toolCallName: 'Read',
          parentMessageId: msgId,
        },
        {
          type: 'TOOL_CALL_ARGS',
          toolCallId: tcReadId,
          delta: JSON.stringify({ file_path: 'attachment:/tool-lake/0' }),
        },
        { type: 'TOOL_CALL_END', toolCallId: tcReadId },
        {
          type: 'TOOL_CALL_RESULT',
          toolCallId: tcReadId,
          content: 'Read image: attachment:/tool-lake/0',
        },
        {
          type: 'CUSTOM',
          name: 'tool_result_metadata',
          value: {
            tool_call_id: tcReadId,
            images: [
              {
                url: TINY_PNG,
                s3_key: 'images/scaled/tool-lake.jpg',
                mime_type: 'image/jpeg',
                ref: 'attachment:/tool-read/0',
                source_ref: 'attachment:/tool-lake/0',
                origin_key: 'key:images/generated/tool-lake.png',
              },
            ],
          },
        },
        { type: 'TEXT_MESSAGE_START', messageId: msgId, role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: msgId, delta: '已为你生成图片。' },
        { type: 'TEXT_MESSAGE_END', messageId: msgId },
        { type: 'RUN_FINISHED', threadId: treeId, runId },
      ]
      runEvents.set(
        runId,
        events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('') + 'data: [DONE]\n\n'
      )
      recordAgentTurn(branchId, body, { msgId, tcGenId, tcReadId })
    }

    return route.fulfill({
      status: 202,
      json: { run: runId, exec: execId, tree: treeId, branch: branchId, queued: false },
    })
  })

  await page.route('**/api/branches/*/regenerate', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback()
    const body = (route.request().postDataJSON() ?? {}) as Record<string, unknown>
    const url = new URL(route.request().url())
    sentBodies.push({ path: url.pathname, body })

    const agent = (body.agent ?? {}) as Record<string, unknown>
    const runId =
      typeof body.key === 'string' && body.key ? body.key : `run-regen-${sentBodies.length}`
    const execId = `exec-regen-${sentBodies.length}`
    const branchId = `branch-regen-${sentBodies.length}`
    const treeId = typeof body.tree === 'string' && body.tree ? body.tree : 'tree_tree-a'

    handleImageRun(branchId, treeId, runId, execId, agent, sentBodies.length)
    return route.fulfill({
      status: 202,
      json: { run: runId, exec: execId, tree: treeId, branch: branchId, queued: false },
    })
  })

  await page.route('**/api/branches/*/events**', async (route) => {
    const url = new URL(route.request().url())
    const run = url.searchParams.get('run')
    if (run && runEvents.has(run)) {
      const body = runEvents.get(run) ?? 'data: [DONE]\n\n'
      runEvents.delete(run)
      return route.fulfill({ contentType: 'text/event-stream', body })
    }
    return route.fallback()
  })

  return { sentBodies }
}

async function chooseChatModel(page: Page, modelId: string, bucket: 'text' | 'image') {
  await page.getByTestId('responder').click()
  await expect(page.getByTestId('settings-entry')).toBeVisible()
  const tab = page.getByTestId(bucket === 'image' ? 'chat-tab-image' : 'chat-tab-text')
  if (await tab.isVisible()) await tab.click()
  await page.locator(`[data-model="${modelId}"]`).click()
}

test('Chat pure-image generation -> lightbox -> 1-click reference image -> I2I follow-up -> regenerate branch', async ({
  page,
}) => {
  const { sentBodies } = await installImageFixtures(page)
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeEnabled()

  // Switch to Chat mode and choose GPT Image.
  await page.getByRole('button', { name: '切换为 Chat' }).click()
  await chooseChatModel(page, 'gpt-image', 'image')

  // Configure image params (16:9).
  await page.getByTestId('image-params').click()
  await page.getByRole('radio', { name: '16:9', exact: true }).click()
  await page.keyboard.press('Escape')

  // Generate an image.
  const composer = page.getByRole('textbox', { name: '消息', exact: true })
  await expect(composer).toHaveAttribute('placeholder', /描述想画的画面/)
  await composer.fill('cyberpunk alley in rain')
  await page.getByRole('button', { name: '发送消息' }).click()

  const images = page.getByTestId('chat-image-list').last()
  await expect(images.locator('img')).toHaveCount(1)

  // Open lightbox and click "引作参考图". The keyboard opens it: on a 1x1 picture the
  // hover 引用 pill covers the middle of the cell.
  await images.getByRole('button', { name: /^查看/ }).first().press('Enter')
  const lightbox = page.getByTestId('image-lightbox')
  await expect(lightbox).toBeVisible()
  await page.getByTestId('lightbox-use-ref').click()
  await expect(lightbox).toBeHidden()

  // Send follow-up edit using the zero-reupload reference image.
  await composer.fill('add neon umbrella')
  await page.getByRole('button', { name: '发送消息' }).click()

  await expect.poll(() => sentBodies.length).toBe(2)
  const firstAgent = sentBodies[0]?.body.agent as Record<string, unknown>
  expect(firstAgent.image_params).toEqual({ aspect_ratio: '16:9' })

  // The reference goes out as a quote of the generated image: nothing re-uploaded.
  expect(sentBodies[1]?.body.message).toEqual({
    parts: [
      { t: 'text', text: 'add neon umbrella' },
      { t: 'image', quoted: { node: 'img-reply-1', idx: 0 } },
    ],
  })

  // Right-click the generated image bubble and trigger "重试" to fork a regenerated branch.
  await page.getByTestId('chat-image-list').last().click({ button: 'right' })
  await page.getByRole('menuitem', { name: '重试' }).click()

  await expect.poll(() => sentBodies.length).toBe(3)
  expect(sentBodies[2]?.path).toMatch(/\/regenerate$/)
  const regenAgent = sentBodies[2]?.body.agent as Record<string, unknown>
  expect(regenAgent.model).toBe('gpt-image')
  expect(regenAgent.image_params).toEqual({ aspect_ratio: '16:9' })
})

test('Pure T2I-only model disables upload and requires prompt text', async ({ page }) => {
  await installImageFixtures(page)
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeEnabled()

  await page.getByRole('button', { name: '切换为 Chat' }).click()
  await chooseChatModel(page, 'imagen-t2i', 'image')

  const uploadBtn = page.getByRole('button', { name: '上传图片' })
  await expect(uploadBtn).toBeDisabled()
  await expect(uploadBtn).toHaveAttribute('title', '当前模型不支持上传图片')
  await expect(page.getByRole('button', { name: '发送消息' })).toBeDisabled()
})

test('Agent mode auto-switches from non-tool model, picks image model, and renders tool images', async ({
  page,
}) => {
  const { sentBodies } = await installImageFixtures(page)
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeEnabled()

  // Pick pure-image model in Chat mode, then click Agent track -> auto-switches back to Claude Sonnet.
  await page.getByRole('button', { name: '切换为 Chat' }).click()
  await chooseChatModel(page, 'gpt-image', 'image')

  await page.getByRole('button', { name: '切换为 Agent' }).click()
  await expect(page.getByText(/已切换至 Claude Sonnet 进入 Agent 模式/)).toBeVisible()

  // Open SessionPanel -> 能力 -> enable image tool and pick GPT Image.
  await page.getByRole('button', { name: /^会话面板/ }).click()
  await page.getByRole('button', { name: /能力/ }).click()
  await page.locator('[data-cap="image"]').click()
  await page.getByTestId('session-image-model-trigger').click()
  await page.locator('[data-image-model="gpt-image"]').click()
  await page.keyboard.press('Escape')

  // Ask Agent to generate an image and look at it.
  await page
    .getByRole('textbox', { name: '消息', exact: true })
    .fill('draw a mountain lake and check it')
  await page.getByRole('button', { name: '发送消息' }).click()

  await expect(page.getByTestId('tool-image-gen-images')).toBeVisible()
  // The Read card names the attachment whole.
  await expect(page.getByText('attachment:/tool-lake/0').first()).toBeVisible()
  await expect(
    page.locator('[data-message-surface="assistant"]').getByText('已为你生成图片。')
  ).toBeVisible()

  const sentAgent = sentBodies[0]?.body.agent as Record<string, unknown>
  expect(sentAgent.image_model).toBe('gpt-image')
})

// ---------------------------------------------------------------------------
// The real app against the image demo's model of the attachment contract: the app runs
// in the demo's frame on its simulated server (src/dev/image-demo), driven through the
// demo protocol the guide page speaks. That server numbers attachments, signs links,
// resolves quotes and references and streams profile 3 as the demo models them; these
// tests read what the app sent and what it shows. They check the frontend, not the
// server: the server's side of the contract is held by its own Go tests
// (internal/run/httpapi/quote_test.go, internal/conversation/httpapi/messages_refs_test.go).
// "The server" below is the simulated one.

type DemoMessage = { type: string; [key: string]: unknown }
type DemoWrite = { method: string; path: string; body?: Record<string, unknown> }

const DEMO_APP = 'iframe[title="生图演示应用"]'
// Two distinct 1x1 PNGs: the uploads a user adds around a quote.
const PNG_RED =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg=='
const PNG_BLUE =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPj/HwADBwIAMCbHYQAAAABJRU5ErkJggg=='

async function openDemo(page: Page, route: string) {
  await page.setViewportSize({ width: 1680, height: 1100 })
  // The guide page hosts the frame; its reports reach this page as messages.
  await page.addInitScript(() => {
    const seen: DemoMessage[] = []
    Object.assign(window, { demoReports: seen })
    window.addEventListener('message', (event: MessageEvent<DemoMessage>) => {
      if (window.parent === window && String(event.data?.type).startsWith('demo:'))
        seen.push(event.data)
    })
  })
  await page.goto('/image-demo.html')
  const reports = (type: string) =>
    page.evaluate(
      (t) =>
        ((window as unknown as { demoReports: DemoMessage[] }).demoReports ?? []).filter(
          (r) => r.type === t
        ),
      type
    )
  const ready = async (times: number) =>
    expect.poll(async () => (await reports('demo:ready')).length, { timeout: 20_000 }).toBe(times)
  await ready(1)
  const command = (message: DemoMessage) =>
    page.evaluate(
      (m) => document.querySelector('iframe')?.contentWindow?.postMessage(m, location.origin),
      message
    )
  const app = page.frameLocator(DEMO_APP)
  const writes = async () => (await reports('demo:request')) as unknown as DemoWrite[]
  const open = async (path: string) => {
    await command({ type: 'demo:open', path })
    await expect.poll(async () => (await reports('demo:route')).at(-1)?.path).toBe(path)
    await expect(app.getByTestId('responder')).toBeEnabled()
  }
  await open(route)
  return { app, command, writes, ready, open }
}

const composerOf = (app: FrameLocator) => app.getByRole('textbox', { name: '消息', exact: true })

async function send(app: FrameLocator, text: string) {
  await composerOf(app).fill(text)
  await app.getByRole('button', { name: '发送消息' }).click()
}

/** Sends `text` and returns the body the app posted to `path` (a branch's messages endpoint). */
async function sendAndCapture(
  app: FrameLocator,
  writes: () => Promise<DemoWrite[]>,
  path: string,
  text: string
) {
  const posts = async () => (await writes()).filter((w) => w.method === 'POST' && w.path === path)
  const before = (await posts()).length
  await send(app, text)
  await expect.poll(async () => (await posts()).length).toBe(before + 1)
  return (await posts()).at(-1)?.body as Record<string, unknown>
}

async function chooseImageCount(app: FrameLocator, count: number) {
  await app.getByTestId('image-params').click()
  await app.getByRole('radio', { name: `${count} 张`, exact: true }).click()
  await app.getByRole('radio', { name: `${count} 张`, exact: true }).press('Escape')
}

/** Shoots `target` as it is now, attached to the test as `<name>`. */
async function shoot(target: Locator, name: string) {
  // Centred, so the chat header floating over the list's top edge stays off the shot.
  await target.evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await test.info().attach(name, {
    body: await target.screenshot({ animations: 'disabled' }),
    contentType: 'image/png',
  })
}

/** Shoots `target` in light and dark, attached to the test as `<name>-light` / `<name>-dark`. */
async function shootBothThemes(
  command: (m: DemoMessage) => Promise<unknown>,
  target: Locator,
  name: string
) {
  for (const dark of [false, true]) {
    await command({ type: 'demo:theme', dark })
    await expect(target).toBeVisible()
    // Let the theme's transitions settle before the shot.
    await target.page().waitForTimeout(400)
    await shoot(target, `${name}-${dark ? 'dark' : 'light'}`)
  }
  await command({ type: 'demo:theme', dark: false })
}

// Hovering a picture far up scrolls the list there, which leaves bottom-following; the
// reader scrolls back down with the wheel, which follows the bottom again.
async function toBottom(app: FrameLocator) {
  await app.locator('[data-message-id]').last().hover()
  await app.locator('[data-message-id]').last().page().mouse.wheel(0, 20_000)
}

const quoteOf = (cell: Locator) => cell.getByTestId('chat-image-quote')

async function quote(cell: Locator) {
  await cell.hover()
  await quoteOf(cell).click()
}

/** The last reply row once its run ended and history replaced the streamed rows. */
const settledRows = (app: FrameLocator) => app.locator('[data-message-id^="msg_"]')

test.describe('image demo: the app on the demo’s attachment contract, in a real browser', () => {
  test.describe.configure({ timeout: 120_000 })

  test('a file sent ahead of images is attachment 0: the first photo is quoted as /1', async ({
    page,
  }) => {
    const { app, command, writes } = await openDemo(page, '/chat/c/demo-history')
    // seed-h-u3 holds a text file, then two photos.
    const photos = app.locator('[data-message-id="seed-h-u3"]').getByTestId('chat-image')
    await expect(photos).toHaveCount(2)
    await quote(photos.first())
    await expect(app.getByTestId('composer-image')).toHaveCount(1)
    await expect(app.getByTestId('composer-image-quote')).toHaveCount(1)
    await shoot(app.locator('[data-message-id="seed-h-u3"]'), 'numbering-file-then-photos')

    const body = await sendAndCapture(
      app,
      writes,
      '/api/branches/demo-history/messages',
      '参考第一张照片再画一张'
    )
    expect(body.message).toEqual({
      parts: [
        { t: 'text', text: '参考第一张照片再画一张' },
        { t: 'image', quoted: { node: 'seed-h-u3', idx: 1 } },
      ],
    })
    // The server took the quote: the sent message shows it as a quote strip, also once
    // history replaced the sent row.
    await toBottom(app)
    await expect(app.getByTestId('sent-quote-strip')).toHaveCount(1)
    await expect(settledRows(app)).toHaveCount(1, { timeout: 20_000 })
    await toBottom(app)
    await expect(app.getByTestId('sent-quote-strip')).toHaveCount(1)
    await shootBothThemes(command, app.getByTestId('sent-quote-strip').last(), 'strip')
  })

  test('the first image failing to sign shows the expired card; the second keeps /1', async ({
    page,
  }) => {
    const { app, command, writes } = await openDemo(page, '/chat/c/demo-draw')
    await chooseImageCount(app, 2)
    await command({ type: 'demo:fault', fault: 'unsigned' })
    await send(app, '两只纸鹤')

    const reply = settledRows(app).last()
    await expect(reply).toBeVisible({ timeout: 20_000 })
    const replyId = await reply.getAttribute('data-message-id')
    const cells = reply.getByTestId('chat-image')
    await expect(cells).toHaveCount(2)
    await expect(cells.first()).toContainText('图片链接已过期')
    await expect(cells.first().locator('img')).toHaveCount(0)
    await expect(cells.nth(1).locator('img')).toBeVisible()
    await shoot(reply, 'unsigned-first-image')

    // The second picture is still attachment 1 of its node, not renumbered to 0.
    await quote(cells.nth(1))
    const body = await sendAndCapture(
      app,
      writes,
      '/api/branches/demo-draw/messages',
      '把第二张再细化'
    )
    expect(body.message).toEqual({
      parts: [
        { t: 'text', text: '把第二张再细化' },
        { t: 'image', quoted: { node: replyId, idx: 1 } },
      ],
    })
  })

  test('generate → Read → quote → ordered mixed send → split reply → reload', async ({ page }) => {
    const { app, command, writes, ready } = await openDemo(page, '/chat/c/demo-agent')
    await app.getByTestId('responder').click()
    await app.locator('[data-instance="demo-agent-preset"]').click()
    await send(app, '画一张海边灯塔')
    const reply = app.locator('[data-message-id]').filter({ hasText: '检查时看的缩放预览' })
    await expect(reply).toHaveCount(1, { timeout: 30_000 })
    await expect(settledRows(app).filter({ hasText: '检查时看的缩放预览' })).toHaveCount(1, {
      timeout: 20_000,
    })

    // generate_image shows the picture; the Read of it in the same turn is one grey row.
    const generated = app.getByTestId('tool-image-gen-images').last()
    await expect(generated.getByTestId('chat-image').locator('img')).toBeVisible()
    const readRow = app
      .locator('[data-message-id]')
      .filter({ has: app.getByTestId('tool-image-repeated') })
      .last()
    await expect(readRow.getByTestId('tool-image-repeated')).toHaveText(/图片已在上方显示/)
    await expect(readRow.getByTestId('chat-image')).toHaveCount(0)
    await shoot(
      app.locator('[data-message-id]').filter({ has: generated }).last(),
      'dedup-generate'
    )
    await shoot(readRow, 'dedup-read-grey-row')
    const readPath = (
      await readRow
        .getByText(/^attachment:\//)
        .first()
        .textContent()
    )?.trim()
    const original = /^attachment:\/([A-Za-z0-9_-]+)\/(\d+)$/.exec(readPath ?? '')
    expect(original, `Read names its attachment: ${readPath}`).not.toBeNull()
    // Its text never pops up as a preview: the result carries a picture.
    await readRow
      .getByText(/^attachment:\//)
      .first()
      .hover()
    await expect(app.getByText(/scaled to/).filter({ visible: true })).toHaveCount(0)

    // The details still show the picture, and the lightbox says it is a scaled preview.
    await readRow.getByRole('button', { name: '展开工具详情' }).click()
    const thumbnail = readRow.getByTestId('tool-images-full').getByRole('button', { name: /预览$/ })
    await expect(thumbnail.locator('img')).toBeVisible()
    await thumbnail.click()
    await expect(app.getByTestId('lightbox-source')).toContainText('视觉缩放预览')
    await shoot(app.getByTestId('image-lightbox'), 'lightbox-read-copy')
    await app.getByTestId('lightbox-close').click()
    await expect(app.getByTestId('image-lightbox')).toBeHidden()

    // The workspace's tool source shows the picture too.
    await readRow.locator('[data-message-surface="assistant"]').first().click({ button: 'right' })
    await app.getByRole('menuitem', { name: '工具原文' }).click()
    const source = app.locator('aside').filter({ has: app.getByTestId('tool-source-call-id') })
    await expect(source.locator('img').first()).toBeVisible()
    await shoot(source, 'tool-source-read')
    await source.getByRole('button', { name: '关闭工具原文' }).click()
    await expect(source).toHaveCount(0)

    // new image 1, a quote of the Read copy (which quotes its original) 2, new image 3.
    const picker = app.locator('input[type="file"][accept*="image/"]').first()
    await picker.setInputFiles({
      name: 'one.png',
      mimeType: 'image/png',
      buffer: Buffer.from(PNG_RED, 'base64'),
    })
    await expect(app.getByTestId('composer-image')).toHaveCount(1)
    // A Read thumbnail quotes from its lightbox; the composer gets the original.
    await thumbnail.click()
    await app.getByTestId('lightbox-use-ref').click()
    await expect(app.getByTestId('image-lightbox')).toBeHidden()
    await picker.setInputFiles({
      name: 'three.png',
      mimeType: 'image/png',
      buffer: Buffer.from(PNG_BLUE, 'base64'),
    })
    const tray = app.getByTestId('composer-image')
    await expect(tray).toHaveCount(3)
    await expect(app.getByTestId('upload-clock')).toHaveCount(0, { timeout: 10_000 })
    await expect(tray.nth(1).getByTestId('composer-image-quote')).toHaveCount(1)
    await expect(app.getByTestId('composer-image-quote')).toHaveCount(1)
    await shootBothThemes(command, tray.first().locator('..'), 'tray')

    const body = await sendAndCapture(
      app,
      writes,
      '/api/branches/demo-agent/messages',
      '新图 1、引用图 2、新图 3'
    )
    const parts = (body.message as { parts: Array<Record<string, unknown>> }).parts
    expect(parts.map((p) => p.t)).toEqual(['text', 'image', 'image', 'image'])
    expect(parts[1]).toMatchObject({ t: 'image', mime: 'image/png' })
    expect(parts[1]?.key).toBeTruthy()
    expect(parts[2]).toEqual({
      t: 'image',
      quoted: { node: original?.[1], idx: Number(original?.[2]) },
    })
    expect(parts[3]?.key).toBeTruthy()
    expect(parts[3]?.key).not.toBe(parts[1]?.key)

    await toBottom(app)
    const sent = app
      .locator('[data-message-id]')
      .filter({ has: app.getByTestId('sent-ordered-band') })
    const band = sent.getByTestId('sent-ordered-band')
    await expect(band.getByTestId('sent-band-cell')).toHaveCount(3)
    await expect(
      band.getByTestId('sent-band-cell').nth(1).getByTestId('sent-band-quote')
    ).toHaveCount(1)
    await expect(band.getByTestId('sent-band-quote')).toHaveCount(1)
    // That run answers too; wait for it to settle before editing.
    await expect(settledRows(app).filter({ hasText: '检查时看的缩放预览' })).toHaveCount(2, {
      timeout: 30_000,
    })
    await shootBothThemes(command, band, 'band')

    // Editing refills the same order, the quote still a quote.
    await sent
      .locator('[data-message-surface="user"]')
      .filter({ hasText: '新图 1、引用图 2、新图 3' })
      .click({ button: 'right' })
    await app.getByRole('menuitem', { name: '编辑' }).click()
    await expect(tray).toHaveCount(3)
    await expect(tray.nth(1).getByTestId('composer-image-quote')).toHaveCount(1)
    await expect(app.getByTestId('composer-image-quote')).toHaveCount(1)
    await shoot(tray.first().locator('..'), 'edit-refill')
    await app.getByRole('button', { name: '取消编辑' }).click()
    await expect(tray).toHaveCount(0)

    // The first reply writes its picture at top level and its Read copy inside a quote.
    const expectSplitReply = async () => {
      const first = settledRows(app)
        .filter({ hasText: '检查时看的缩放预览' })
        .filter({ has: app.getByTestId('chat-image-list') })
        .first()
      await expect(first).toBeVisible()
      const surfaces = first.locator('[data-message-surface="assistant"]')
      const kinds = await surfaces.evaluateAll((els) =>
        // A picture inside the text is an <img> of the text part, not a picture block.
        els.map((el) => (el.querySelector('[data-testid="chat-image-list"]') ? 'images' : 'text'))
      )
      expect(kinds).toEqual(['text', 'images', 'text'])
      await expect(surfaces.nth(0)).toContainText('画好了')
      await expect(surfaces.nth(1).getByTestId('chat-image').locator('img')).toBeVisible()
      await expect(surfaces.nth(2)).toContainText('构图没问题')
      const quoted = surfaces.nth(2).locator('blockquote img[data-attachment-ref]')
      await expect(quoted).toHaveAttribute('src', /^data:image\//)
      return first
    }
    const split = await expectSplitReply()
    await shootBothThemes(command, split, 'split')

    // Reload: the page starts over, the server keeps the conversation; history shows the same.
    await command({ type: 'demo:reload' })
    await ready(2)
    await expect(app.getByTestId('responder')).toBeEnabled()
    await expectSplitReply()
    await expect(
      app.locator('[data-message-id]').filter({ has: app.getByTestId('tool-image-repeated') })
    ).toHaveCount(2)
    await shoot(
      app
        .locator('[data-message-id]')
        .filter({ has: app.getByTestId('chat-image-list') })
        .last(),
      'after-reload'
    )
    const reloaded = app
      .locator('[data-message-id]')
      .filter({ hasText: '新图 1、引用图 2、新图 3' })
    await expect(reloaded.getByTestId('sent-band-cell')).toHaveCount(3)
    await expect(
      reloaded.getByTestId('sent-band-cell').nth(1).getByTestId('sent-band-quote')
    ).toHaveCount(1)
  })

  test('a connection dropped during a live image stream resumes without losing or repeating a picture', async ({
    page,
  }) => {
    const { app, command, writes } = await openDemo(page, '/chat/c/demo-draw')
    await chooseImageCount(app, 4)
    await command({ type: 'demo:fault', fault: 'drop' })
    await send(app, '四只纸鹤')

    // The app reconnected from the last event it read.
    await expect
      .poll(async () =>
        (await writes()).some((w) => w.path.includes('/events') && !!w.body?.['Last-Event-ID'])
      )
      .toBe(true)
    const reply = settledRows(app).last()
    await expect(reply).toBeVisible({ timeout: 20_000 })
    await expect(reply.getByTestId('chat-image')).toHaveCount(4)
    await expect(reply.getByTestId('chat-image').locator('img')).toHaveCount(4)
    const srcs = await reply
      .getByTestId('chat-image')
      .locator('img')
      .evaluateAll((imgs) => imgs.map((img) => (img as HTMLImageElement).src))
    expect(new Set(srcs).size).toBe(4)
    await shoot(reply, 'reconnect-four-pictures')
  })

  test('a quote queued during a run keeps its quote when delivered', async ({ page }) => {
    const { app, command, writes } = await openDemo(page, '/chat/c/demo-draw')
    const seeded = app.locator('[data-message-id="seed-draw-a1"]').getByTestId('chat-image')
    // The conversation's last responder, the image model, answers once its history is in.
    await expect(seeded).toBeVisible()
    await expect(app.getByTestId('responder')).toHaveAttribute('aria-label', /GPT Image/)
    // A slow generation keeps the run going while the next turn is written.
    await command({ type: 'demo:fault', fault: 'slow' })
    await send(app, '一只纸鹤')
    await quote(seeded)
    const body = await sendAndCapture(app, writes, '/api/branches/demo-draw/messages', '再来一张')
    expect(body).toMatchObject({ queue: true })
    expect(body.message).toEqual({
      parts: [
        { t: 'text', text: '再来一张' },
        { t: 'image', quoted: { node: 'seed-draw-a1', idx: 0 } },
      ],
    })
    // The queued turn waits for the run's end, then is delivered with its quote.
    await toBottom(app)
    const delivered = app.locator('[data-message-id]').filter({ hasText: '再来一张' })
    await expect(settledRows(app)).toHaveCount(2, { timeout: 40_000 })
    await toBottom(app)
    await expect(delivered.getByTestId('sent-quote-strip')).toBeVisible()
    await shoot(delivered, 'queued-quote-delivered')
  })
})
