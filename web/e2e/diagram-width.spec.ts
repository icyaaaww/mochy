import { expect, test, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import { branchMessages, nativeAssistantRow, nativeUserRow, treeMessages } from './fixtures/entries'

const fence = '```'
const diagram = (body: string) => `${fence}mermaid\n${body}\n${fence}`
// Mermaid lays these out at about 450px, wider than any reply, and under 300px.
const SEQUENCE =
  'sequenceDiagram\n  participant U as User\n  participant S as Server\n  U->>S: Send a message\n  S-->>U: Stream the reply'
const WIDE =
  'flowchart LR\n  A[Collect the requirements] --> B[Write the plan] --> C[Build it] --> D[Verify it] --> E[Review it] --> F[Merge it]'
const NARROW = 'flowchart TD\n  A[Start] --> B[End]'
const LONG =
  'A paragraph long enough to stretch its reply to the widest a reply may be, so that a diagram below it has all the room a reply can give.'

const replies: Record<string, string> = {
  sequence: diagram(SEQUENCE),
  'sequence-under-text': `${LONG}\n\n${diagram(SEQUENCE)}`,
  wide: diagram(WIDE),
  'wide-under-text': `${LONG}\n\n${diagram(WIDE)}`,
  narrow: diagram(NARROW),
}

const at = (second: number) => `2026-10-19T00:00:${String(second).padStart(2, '0')}Z`
const history = Object.entries(replies).flatMap(([id, text], i) => [
  nativeUserRow('diagrams', i * 2 + 1, `Draw ${id}`, { parentNo: i * 2, createdAt: at(i * 2) }),
  nativeAssistantRow('diagrams', i * 2 + 2, text, {
    parentNo: i * 2 + 1,
    createdAt: at(i * 2 + 1),
    id,
    model: 'model-a',
    mode: 'agent',
  }),
])

async function openDiagrams(page: Page) {
  await installAgentApi(page)
  await page.route('**/api/branches/diagrams/messages', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: branchMessages('diagrams', 'tree_diagrams', history) })
      : route.fallback()
  )
  await page.route(/\/api\/trees\/(?:tree_)?diagrams\/messages$/, (route) =>
    route.fulfill({ json: treeMessages('tree_diagrams', 'diagrams', history) })
  )
  await page.goto('/chat/c/diagrams')
}

// Each reply's diagram: the width it is drawn at and the width mermaid laid it out at.
const diagrams = (page: Page) =>
  page.evaluate((ids) => {
    const out: Record<string, { drawn: number; natural: number }> = {}
    for (const id of ids) {
      const svg = document.querySelector<SVGSVGElement>(
        `[data-message-id="${id}"] svg[role~="graphics-document"]`
      )
      if (svg)
        out[id] = { drawn: svg.getBoundingClientRect().width, natural: svg.viewBox.baseVal.width }
    }
    return out
  }, Object.keys(replies))

test('a diagram takes its natural width, up to the reply, with or without text beside it', async ({
  page,
}) => {
  await openDiagrams(page)
  await expect.poll(async () => Object.keys(await diagrams(page)).length).toBe(5)
  const d = await diagrams(page)

  // Wider than the 300px a percentage-wide svg falls back to, narrower than a reply.
  expect(d.sequence.natural).toBeGreaterThan(300)
  expect(d.sequence.drawn).toBeCloseTo(d.sequence.natural, 0)
  expect(d.sequence.drawn).toBeCloseTo(d['sequence-under-text'].drawn, 0)

  // Wider than a reply: as wide as the reply allows, the same as under text.
  expect(d.wide.drawn).toBeLessThan(d.wide.natural)
  expect(d.wide.drawn).toBeGreaterThan(300)
  expect(d.wide.drawn).toBeCloseTo(d['wide-under-text'].drawn, 0)

  // Narrower than 300px: its own width, as before.
  expect(d.narrow.natural).toBeLessThan(300)
  expect(d.narrow.drawn).toBeCloseTo(d.narrow.natural, 0)
})
