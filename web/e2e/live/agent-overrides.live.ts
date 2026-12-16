import { createHash } from 'node:crypto'
import { expect, test } from './fixtures'
import { LIVE_MODEL_ID, LIVE_SKILL, LIVE_UPSTREAM_ID } from './serverHarness'

const SELECTION_STORAGE_KEY = 'eino_flow_ui:v1:last_manual_chat_selection'
const STORAGE_VERSION_KEY = 'eino_flow_ui:storage_version'

interface ApiAgentRecord {
  id: string
  version: number
  spec: {
    name: string
    description: string
    instructions: string
    model: string
    thinking: string
    mode: string
    tool_groups: string[]
    skills: string[]
  }
}

test('heals poisoned preset cache, sends live updated persona hash, and rejects stale concurrent PATCH with 409', async ({
  page,
  liveStack,
}) => {
  const baseUrl = liveStack.server.baseUrl
  const initialPersona = 'Initial live agent persona.'
  const updatedPersona = 'You are a strict live persona verifier.'
  const sseUpdatedPersona = 'You are a live SSE-refreshed persona verifier.'
  const prompt = 'Live override regression prompt'
  const expectedReply = 'LIVE_PERSONA_VERIFIED'

  // 0. Open the app first so the single-form backend grants the `mochy_launch` session cookie
  // to this browser context before issuing authenticated API requests.
  await page.goto(baseUrl)
  await expect(page.getByRole('button', { name: '新建对话' })).toBeVisible()

  // 1. Seed a real saved preset via the live backend API.
  const createRes = await page.request.post(`${baseUrl}/api/agents`, {
    data: {
      spec: {
        name: 'Live Persona Agent',
        description: 'Live override regression test',
        instructions: initialPersona,
        model: LIVE_MODEL_ID,
        thinking: 'high',
        mode: 'agent',
        tool_groups: [],
        skills: [],
      },
    },
  })
  expect(createRes.ok()).toBe(true)
  const created = (await createRes.json()) as ApiAgentRecord
  expect(created.id).toBeTruthy()
  expect(created.version).toBe(1)

  // 2. Inject legacy poisoned localStorage containing full copies (empty instruction) and temporary.instruction.
  await page.evaluate(
    ({ selectionKey, versionKey, presetId, modelId }) => {
      window.localStorage.setItem(versionKey, '1')
      window.localStorage.setItem(
        selectionKey,
        JSON.stringify({
          mode: 'agent',
          agentId: presetId,
          modelId,
          temporary: {
            tools: [],
            skills: [],
            thinking: 'on',
            instruction: 'POISONED_TEMP_PROMPT',
          },
          copies: {
            [presetId]: {
              model: modelId,
              thinking: 'off',
              tools: [],
              skills: [],
              instruction: '',
            },
          },
        })
      )
    },
    {
      selectionKey: SELECTION_STORAGE_KEY,
      versionKey: STORAGE_VERSION_KEY,
      presetId: created.id,
      modelId: LIVE_MODEL_ID,
    }
  )

  // 3. Edit the preset's system prompt on the real Settings page and save (v1 -> v2).
  await page.goto(`${baseUrl}/chat/settings/agents/${encodeURIComponent(created.id)}`)
  const promptBox = page.getByRole('textbox', { name: '系统提示词' })
  await expect(promptBox).toHaveValue(initialPersona)
  await promptBox.fill(updatedPersona)

  const putPromise = page.waitForResponse(
    (res) =>
      res.request().method() === 'PUT' &&
      new URL(res.url()).pathname === `/api/agents/${created.id}`
  )
  await page.getByRole('button', { name: '保存', exact: true }).click()
  const putRes = await putPromise
  expect(putRes.status()).toBe(200)
  await expect(page.getByRole('region', { name: '未保存的修改' })).toBeHidden()

  // 4. Open a fresh chat draft; verify self-healed storage and preset selection, then update the
  // preset externally via PUT (v2 -> v3) while the chat page stays open to verify real SSE
  // `agent.presets` refresh before sending a real turn.
  const handle = liveStack.upstream.enqueue({ chunks: [expectedReply] })
  const activityStreamOpened = page.waitForResponse(
    (res) =>
      res.request().method() === 'POST' &&
      new URL(res.url()).pathname === '/api/activity/stream' &&
      res.status() === 200
  )
  await page.goto(baseUrl)
  await activityStreamOpened
  const newChatButton = page.getByRole('button', { name: '新建对话' })
  await expect(newChatButton).toBeVisible()
  await newChatButton.click()

  const responder = page.getByTestId('responder')
  await expect(responder).toBeEnabled()
  await expect(responder).toContainText('Live Persona Agent')

  const healedStorage = await page.evaluate((key) => {
    const raw = window.localStorage.getItem(key)
    return raw ? JSON.parse(raw) : null
  }, SELECTION_STORAGE_KEY)
  expect(healedStorage).not.toBeNull()
  expect(healedStorage.copies).toBeUndefined()
  expect(healedStorage.temporary?.instruction).toBeUndefined()

  const sseRefreshPromise = page.waitForResponse(
    (res) =>
      res.request().method() === 'GET' &&
      new URL(res.url()).pathname === '/api/agents' &&
      res.status() === 200
  )
  const ssePutRes = await page.request.put(
    `${baseUrl}/api/agents/${encodeURIComponent(created.id)}`,
    {
      data: {
        version: 2,
        spec: {
          name: 'Live Persona Agent SSE',
          description: 'Updated via external PUT while chat page stays open',
          instructions: sseUpdatedPersona,
          model: LIVE_MODEL_ID,
          thinking: 'high',
          mode: 'agent',
          tool_groups: [],
          skills: [LIVE_SKILL],
        },
      },
    }
  )
  expect(ssePutRes.status()).toBe(200)
  await sseRefreshPromise
  await expect(responder).toContainText('Live Persona Agent SSE')

  const composer = page.getByRole('textbox', { name: '消息' })
  await composer.fill(prompt)
  await page.getByRole('button', { name: '发送消息' }).click()

  const closed = await handle.closed
  expect(closed.aborted).toBe(false)
  await expect(page).toHaveURL(/\/chat\/c\/[^/]+$/)
  await expect(page.locator('[data-message-id]', { hasText: expectedReply })).toHaveCount(1)
  await expect(page.getByRole('button', { name: '停止生成' })).toBeHidden()

  // 5. Verify the backend recorded instructions_hash matching the SSE-refreshed persona (not poisoned '').
  const branchMatch = page.url().match(/\/chat\/c\/([^/]+)$/)
  expect(branchMatch?.[1]).toBeTruthy()
  const branchId = decodeURIComponent(branchMatch![1]!)
  const messagesRes = await page.request.get(
    `${baseUrl}/api/branches/${encodeURIComponent(branchId)}/messages`
  )
  expect(messagesRes.status()).toBe(200)
  const messagesJson = (await messagesRes.json()) as { instructions_hash?: string }
  const expectedHash = createHash('sha256').update(sseUpdatedPersona).digest('hex')
  expect(messagesJson.instructions_hash).toBe(expectedHash)

  // 6. Open SaveAgentDialog (locks baseVersion=3), bump preset concurrently to v4, then submit PATCH -> expect 409.
  await responder.click()
  await page.getByTestId('save-agent-menu').click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await dialog.getByRole('radio', { name: '更新当前 Agent' }).check()
  await dialog.getByLabel('名称', { exact: true }).fill('Live Persona Agent Stale')

  const bumpRes = await page.request.put(
    `${baseUrl}/api/agents/${encodeURIComponent(created.id)}`,
    {
      data: {
        version: 3,
        spec: {
          name: 'Live Persona Agent SSE',
          description: 'Bumped concurrently to v4',
          instructions: sseUpdatedPersona,
          model: LIVE_MODEL_ID,
          thinking: 'high',
          mode: 'agent',
          tool_groups: [],
          skills: [LIVE_SKILL],
        },
      },
    }
  )
  expect(bumpRes.status()).toBe(200)
  const bumped = (await bumpRes.json()) as ApiAgentRecord
  expect(bumped.version).toBe(4)

  const patchPromise = page.waitForResponse(
    (res) =>
      res.request().method() === 'PATCH' &&
      new URL(res.url()).pathname === `/api/agents/${created.id}`
  )
  await page.getByTestId('confirm-save').click()
  const patchRes = await patchPromise
  expect(patchRes.status()).toBe(409)
  await expect(dialog.getByRole('alert')).toContainText('已被其他操作修改')

  // 7. Re-read preset from server and confirm the SSE-refreshed persona and v4 state are intact.
  const listRes = await page.request.get(`${baseUrl}/api/agents`)
  expect(listRes.status()).toBe(200)
  const listJson = (await listRes.json()) as { agents: ApiAgentRecord[] }
  const livePreset = listJson.agents.find((a) => a.id === created.id)
  expect(livePreset?.version).toBe(4)
  expect(livePreset?.spec.instructions).toBe(sseUpdatedPersona)
  expect(livePreset?.spec.name).toBe('Live Persona Agent SSE')

  const upstreamRequests = liveStack.upstream.requests()
  expect(upstreamRequests).toHaveLength(1)
  expect(
    upstreamRequests[0]?.messages.some((m) => m.role === 'user' && m.text.includes(prompt))
  ).toBe(true)
  const agent = upstreamRequests[0]!
  expect(
    agent.messages.some(
      (m) => ['system', 'developer'].includes(m.role) && m.text.includes(sseUpdatedPersona)
    )
  ).toBe(true)
  expect(agent.messages.some((m) => m.text.includes(LIVE_SKILL))).toBe(true)
  expect(agent.tools).toContain('activate_skill')

  // Switching mode in the composer without sending must stay client-local and
  // leave the server's committed branch selection intact.
  await dialog.getByRole('button', { name: '取消' }).click()
  const selectionUrl = `${baseUrl}/api/branches/${encodeURIComponent(branchId)}/agent-selection`
  const switchToChat = page.getByRole('button', { name: '切换为 Chat', exact: true })
  await switchToChat.click()
  const selectionBeforeSend = await page.request.get(selectionUrl)
  expect(selectionBeforeSend.status()).toBe(200)
  expect(await selectionBeforeSend.json()).toMatchObject({
    from: 'run',
    selection: { preset_id: created.id },
  })
  expect(liveStack.upstream.requests()).toHaveLength(1)

  async function sendChat(path: string, question: string, reply: string) {
    await expect(responder).toHaveAttribute('aria-label', /^Chat：/)
    const chat = liveStack.upstream.enqueue({ chunks: [reply] })
    await composer.fill(question)
    const admitted = page.waitForResponse(
      (res) => res.request().method() === 'POST' && res.url() === baseUrl + path
    )
    await page.getByRole('button', { name: '发送消息' }).click()
    const admission = await admitted
    expect(admission.status()).toBe(202)
    expect(admission.request().postDataJSON().agent).toEqual({
      preset_id: 'builtin:chat',
      model: LIVE_MODEL_ID,
      thinking: 'high',
    })
    expect((await chat.closed).aborted).toBe(false)
    await expect(page.locator('[data-message-id]', { hasText: reply })).toHaveCount(1)
    await expect(page.getByRole('button', { name: '停止生成' })).toBeHidden()
    const request = liveStack.upstream.requests().at(-1)!
    expect(request.model).toBe(LIVE_UPSTREAM_ID)
    expect(request.messages.some((m) => m.role === 'user' && m.text.includes(question))).toBe(true)
    const context = request.messages.map((m) => m.text).join('\n')
    for (const marker of [
      initialPersona,
      updatedPersona,
      sseUpdatedPersona,
      'POISONED_TEMP_PROMPT',
    ]) {
      expect(context).not.toContain(marker)
    }
    return request
  }

  // Existing history keeps its tool declarations and receives a disable notice.
  const sameBranch = await sendChat(
    `/api/branches/${encodeURIComponent(branchId)}/messages`,
    'Live chat after switch',
    'LIVE_SWITCH_VERIFIED'
  )
  const selectionAfterSend = await page.request.get(selectionUrl)
  expect(selectionAfterSend.status()).toBe(200)
  expect(await selectionAfterSend.json()).toMatchObject({
    from: 'run',
    selection: { preset_id: 'builtin:chat', thinking: 'high' },
    inactive_agent: { preset_id: created.id },
  })
  expect(liveStack.upstream.requests()).toHaveLength(2)
  expect(sameBranch.messages.some((m) => m.role === 'user' && m.text.includes(prompt))).toBe(true)
  expect(
    sameBranch.messages.some((m) => m.role === 'assistant' && m.text.includes(expectedReply))
  ).toBe(true)
  expect(
    sameBranch.messages.some((m) => /disabled or unavailable.*activate_skill/.test(m.text))
  ).toBe(true)
  await expect(page.locator('[data-message-id]')).toHaveCount(4)

  // In a fresh draft there is no historical declaration to preserve.
  const openList = page.getByRole('button', { name: '打开对话列表', exact: true })
  if (await openList.isVisible()) await openList.click()
  await newChatButton.click()
  await expect(responder).toContainText('Live Persona Agent SSE')
  await switchToChat.click()
  const plain = await sendChat('/api/trees', 'Live plain chat prompt', 'LIVE_CHAT_VERIFIED')
  expect(liveStack.upstream.requests()).toHaveLength(3)
  expect(plain.tools).not.toContain('activate_skill')
  const context = plain.messages.map((m) => m.text).join('\n')
  for (const marker of [LIVE_SKILL, prompt, expectedReply]) expect(context).not.toContain(marker)

  expect(liveStack.apiResponses.length).toBeGreaterThan(0)
  const unexpectedErrors = liveStack
    .unexpectedApiErrors()
    .filter(
      (entry) =>
        !(
          entry.method === 'PATCH' &&
          entry.path === `/api/agents/${created.id}` &&
          entry.status === 409
        )
    )
  expect(unexpectedErrors).toEqual([])
  expect(liveStack.pageErrors).toEqual([])
})
