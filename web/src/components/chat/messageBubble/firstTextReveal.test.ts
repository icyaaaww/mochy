import { afterEach, expect, it, vi } from 'vitest'
import { createFirstTextReveal } from './firstTextReveal'

const dispose: (() => void)[] = []
afterEach(() => {
  dispose.splice(0).forEach((stop) => stop())
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
const mockHighlights = () => {
  vi.stubGlobal('CSS', { highlights: new Map<string, Set<Range>>() })
  vi.stubGlobal('Highlight', class extends Set<Range> {})
}
const hidden = () => [...(CSS.highlights.get('first-text-pending') ?? [])]
const hiddenText = () =>
  hidden()
    .map((range) => range.toString())
    .join('')

const shape = (width: number, height: number) => ({
  width,
  height,
  paddingTop: 10,
  paddingBottom: 10,
  paddingRight: 10,
})
const rect = (left: number, top: number, right: number, bottom: number) =>
  new DOMRect(left, top, right - left, bottom - top)
function fixture(scale = 1) {
  const bubble = document.createElement('div')
  const content = document.createElement('div')
  bubble.append(content)
  content.innerHTML = '<p>first <strong>bold</strong></p><p>second</p>'
  bubble.getBoundingClientRect = () => rect(0, 0, 200 * scale, 100 * scale)
  content.getBoundingClientRect = () => rect(10 * scale, 10 * scale, 190 * scale, 90 * scale)
  const boxes = new Map<Node | null, number[]>([
    [content.firstElementChild!.firstChild, [10, 10, 50, 30]],
    [content.querySelector('strong')!.firstChild, [50, 10, 130, 30]],
    [content.lastElementChild!.firstChild, [10, 35, 90, 55]],
  ])
  const layout = vi.fn(function (this: Range) {
    const box = boxes.get(this.startContainer)
    return box ? [rect(...(box.map((n) => n * scale) as [number, number, number, number]))] : []
  })
  Object.defineProperty(Range.prototype, 'getClientRects', { configurable: true, value: layout })
  const guard = createFirstTextReveal(bubble, content)
  guard.measure(shape(200, 100))
  return { guard, bubble, content, boxes, layout }
}
const line = (clip?: string) => clip?.match(/calc\(100% - ([\d.]+)px\)/)?.[1]

it('keeps inline fragments together until both width and padded height fit', () => {
  const { guard } = fixture()
  expect(line(guard.clip(shape(139, 100)))).toBe('0')
  expect(line(guard.clip(shape(200, 39)))).toBe('0')
  expect(line(guard.clip(shape(200, 40)))).toBe('25')
  expect(line(guard.clip(shape(200, 64)))).toBe('25')
  expect(guard.clip(shape(200, 65))).toBeUndefined()
})

it('normalizes pop scaling and performs no geometry reads on animation frames', () => {
  const { guard, bubble, content, layout } = fixture(0.4)
  const shellRead = vi.spyOn(bubble, 'getBoundingClientRect')
  const contentRead = vi.spyOn(content, 'getBoundingClientRect')
  layout.mockClear()
  for (let height = 28; height < 65; height++) guard.clip(shape(200, height))
  expect(line(guard.clip(shape(200, 64)))).toBe('25')
  expect(shellRead).not.toHaveBeenCalled()
  expect(contentRead).not.toHaveBeenCalled()
  expect(layout).not.toHaveBeenCalled()
})

it('seals the handoff prefix so later stream text cannot prolong its hold', () => {
  const { guard, content, boxes } = fixture()
  guard.seal()
  const tail = document.createElement('p')
  tail.textContent = 'later streaming content'
  content.append(tail)
  boxes.set(tail.firstChild, [10, 60, 180, 80])
  guard.measure(shape(200, 100))
  expect(guard.clip(shape(200, 65))).toBeUndefined()
})

it('does not hide text already revealed when Markdown reparses its first line', () => {
  const { guard, boxes } = fixture()
  expect(line(guard.clip(shape(200, 40)))).toBe('25')
  for (const [node, box] of boxes) if (box[1] === 10) boxes.set(node, [10, 10, 130, 50])
  guard.measure(shape(200, 100))
  expect(line(guard.clip(shape(200, 40)))).toBe('25')
})

it('keeps its previous hold across a temporarily empty parser commit', () => {
  const { guard, content } = fixture()
  const held = guard.clip(shape(80, 30))
  content.replaceChildren()
  guard.measure(shape(200, 100))
  expect(guard.clip(shape(80, 30))).toBe(held)
})

it('releases horizontally overflowing code at the content viewport width', () => {
  const { guard, boxes } = fixture()
  for (const [node, box] of boxes) boxes.set(node, [box[0]!, box[1]!, 500, box[3]!])
  guard.measure(shape(200, 100))
  expect(guard.clip(shape(200, 100))).toBeUndefined()
})

it('never restarts the hold when more text arrives after the first batch fits', () => {
  const { guard, bubble, content, boxes, layout } = fixture()
  expect(guard.clip(shape(200, 65))).toBeUndefined()
  const tail = document.createElement('p')
  tail.textContent = 'new text while the handoff is still running'
  content.append(tail)
  boxes.set(tail.firstChild, [10, 70, 180, 90])
  const shellRead = vi.spyOn(bubble, 'getBoundingClientRect')
  layout.mockClear()
  guard.measure(shape(200, 100))
  // The new line does not fit this shell yet; it follows ordinary streaming
  // policy rather than restarting first-batch protection during the handoff.
  expect(guard.clip(shape(200, 65))).toBeUndefined()
  expect(shellRead).not.toHaveBeenCalled()
  expect(layout).not.toHaveBeenCalled()
})

it('does not complete before the first measurable text arrives', () => {
  const { bubble, content } = fixture()
  const guard = createFirstTextReveal(bubble, content)
  expect(guard.clip(shape(200, 100))).toBeUndefined()
  guard.measure(shape(200, 100))
  expect(line(guard.clip(shape(80, 30)))).toBe('0')
})

// Actual Range offsets matter here: the original block-level mocks cannot catch
// a clip accidentally landing in an emoji or revealing the rest of the line.
function prefixFixture(
  html: string,
  firstLineLength: number,
  rtl = false,
  glyphWidth: (text: string) => number = () => 20,
  overlap = 0
) {
  if (typeof Highlight === 'undefined') mockHighlights()
  const bubble = document.createElement('div')
  const content = document.createElement('div')
  content.innerHTML = html
  bubble.append(content)
  document.body.append(bubble)
  bubble.getBoundingClientRect = () => rect(0, 0, 220, 100)
  content.getBoundingClientRect = () => rect(10, 10, 210, 90)
  let nodes: Text[] = []
  let graphemes: { index: number; segment: string }[] = []
  const reindex = () => {
    nodes = []
    const walker = document.createTreeWalker(content, NodeFilter.SHOW_TEXT)
    while (walker.nextNode()) nodes.push(walker.currentNode as Text)
    const text = nodes.map((node) => node.data).join('')
    graphemes = [...new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(text)]
  }
  reindex()
  const offset = (node: Node, position: number) => {
    let prefix = 0
    for (const part of nodes) {
      if (part === node) return prefix + position
      prefix += part.length
    }
    return prefix
  }
  const layout = vi.fn(function (this: Range) {
    const start = offset(this.startContainer, this.startOffset)
    const end = offset(this.endContainer, this.endOffset)
    return graphemes.flatMap((glyph, i) => {
      const glyphEnd = glyph.index + glyph.segment.length
      if (start >= glyphEnd || end <= glyph.index) return []
      const line = i < firstLineLength ? 0 : 1
      const column = graphemes
        .slice(line ? firstLineLength : 0, i)
        .reduce((sum, item) => sum + glyphWidth(item.segment), 0)
      const width = glyphWidth(glyph.segment)
      const left = rtl ? 210 - column - width : 10 + column
      return [rect(left - overlap / 2, 10 + line * 25, left + width + overlap / 2, 30 + line * 25)]
    })
  })
  Object.defineProperty(Range.prototype, 'getClientRects', { configurable: true, value: layout })
  const guard = createFirstTextReveal(bubble, content)
  guard.measure(shape(220, 100))
  dispose.push(() => {
    guard.dispose()
    bubble.remove()
  })
  return {
    guard,
    bubble,
    content,
    layout,
    update(html: string) {
      content.innerHTML = html
      reindex()
      guard.measure(shape(220, 100))
    },
    append(html: string) {
      content.insertAdjacentHTML('beforeend', html)
      reindex()
      guard.measure(shape(220, 100))
    },
  }
}

it('reveals the first whole glyph and hides the suffix without a horizontal pixel cut', () => {
  const { guard } = prefixFixture('<p>甲乙丙丁戊己</p>', 4)
  expect(hiddenText()).toBe('甲乙丙丁戊己')
  expect(line(guard.clip(shape(60, 39)))).toBe('0')
  expect(line(guard.clip(shape(40, 40)))).toBe('25')
  expect(hiddenText()).toBe('乙丙丁戊己')
  expect(line(guard.clip(shape(60, 100)))).toBe('25')
  expect(hiddenText()).toBe('丙丁戊己')
  // The clip only limits height; the text mask selects complete glyphs.
  expect(guard.clip(shape(60, 100))).toContain('inset(-9999px -9999px')
  // Completing the first line must keep the same gap clip, not cut its ink.
  expect(line(guard.clip(shape(100, 40)))).toBe('25')
  expect(hidden()).toHaveLength(0)
  expect(guard.clip(shape(220, 100))).toBeUndefined()
})

it('segments across inline nodes without exposing half an emoji or combining sequence', () => {
  const { guard } = prefixFixture('<p>甲<strong>👩</strong>‍💻e<strong>́</strong>乙</p>', 4)
  guard.clip(shape(50, 40))
  expect(hiddenText()).toBe('👩‍💻é乙')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('é乙')
  guard.clip(shape(80, 40))
  expect(hiddenText()).toBe('乙')
})

it('keeps Latin ligature words whole across strong nodes', () => {
  const { guard } = prefixFixture('<p>甲of<strong>fi</strong>ce乙</p>', 8)
  guard.clip(shape(100, 40))
  expect(hiddenText()).toBe('office乙')
  guard.clip(shape(160, 40))
  expect(hiddenText()).toBe('乙')
})

it('falls back to whole-line release for right-to-left visual order', () => {
  const { guard } = prefixFixture('<p>שלום</p>', 4, true)
  expect(line(guard.clip(shape(100, 100)))).toBe('0')
  expect(hidden()).toHaveLength(0)
})

it('measures only first-line graphemes in a long node and reads nothing per frame', () => {
  const { guard, bubble, layout } = prefixFixture('<p>' + '甲'.repeat(10000) + '</p>', 8)
  expect(layout.mock.calls.length).toBeLessThanOrEqual(24)
  layout.mockClear()
  const shellRead = vi.spyOn(bubble, 'getBoundingClientRect')
  for (let width = 40; width < 180; width += 5) guard.clip(shape(width, 40))
  expect(layout).not.toHaveBeenCalled()
  expect(shellRead).not.toHaveBeenCalled()
})

it('keeps the same revealed text when Markdown adds inline strong wrappers', () => {
  const { guard, update } = prefixFixture('<p>甲乙丙丁</p>', 4)
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('丙丁')
  update('<p>甲<strong>乙丙</strong>丁</p>')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('丙丁')
  expect(hidden()).toHaveLength(1)
})

it('remeasures a growing emoji cluster instead of slicing its old painted position', () => {
  const { guard, update } = prefixFixture('<p>甲👩乙丙</p>', 4, false, (text) =>
    text.includes('‍') ? 40 : 20
  )
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('乙丙')
  update('<p>甲<strong>👩</strong>‍💻乙丙</p>')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('👩‍💻乙丙')
  guard.clip(shape(80, 40))
  expect(hiddenText()).toBe('乙丙')
})

it('uses current complete word boundaries when a revealed Latin word grows', () => {
  const { guard, update } = prefixFixture('<p>甲a 乙丙</p>', 5)
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe(' 乙丙')
  update('<p>甲a<strong>b</strong> 乙丙</p>')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('ab 乙丙')
  guard.clip(shape(80, 40))
  expect(hiddenText()).toBe(' 乙丙')
})

it('extends a sealed word only to its current end across inline nodes', () => {
  const { guard, update } = prefixFixture('<p>甲of</p>', 20)
  guard.seal()
  update('<p>甲of<strong>fi</strong>ce 后续独立文字</p>')
  guard.clip(shape(100, 40))
  expect(hiddenText()).toBe('office 后续独立文字')
  expect(guard.clip(shape(160, 40))).toBeUndefined()
  expect(hidden()).toHaveLength(0)
})

it('extends a sealed emoji through its current ZWJ cluster but no later text', () => {
  const { guard, update } = prefixFixture('<p>甲👩</p>', 20, false, (text) =>
    text.includes('‍') ? 40 : 20
  )
  guard.seal()
  update('<p>甲<strong>👩</strong>‍💻 后续独立文字</p>')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('👩‍💻 后续独立文字')
  expect(guard.clip(shape(80, 40))).toBeUndefined()
  expect(hidden()).toHaveLength(0)
})

it('retains whitespace-only inline nodes as word boundaries', () => {
  const { guard } = prefixFixture(
    '<p><strong>Hello</strong> <em>world</em>甲乙</p>',
    20,
    false,
    () => 10
  )
  guard.clip(shape(80, 40))
  expect(hiddenText()).toBe('world甲乙')
})

it('accepts one-pixel neighboring glyph-box rounding without revealing residual strokes', () => {
  const { guard } = prefixFixture('<p>甲乙丙丁</p>', 4, false, () => 20, 1)
  guard.clip(shape(41, 40))
  expect(hiddenText()).toBe('乙丙丁')
  expect(hidden()[0]!.startOffset).toBe(1)
})

it.each([
  '<p><code>甲乙丙丁</code></p>',
  '<p><span style="background: red">甲乙丙丁</span></p>',
  '<p><a style="border-bottom: 1px solid red">甲乙丙丁</a></p>',
  '<ul><li>甲乙丙丁</li></ul>',
])('keeps decorated first lines on whole-line release: %s', (html) => {
  const { guard } = prefixFixture(html, 4)
  expect(line(guard.clip(shape(60, 40)))).toBe('0')
  expect(hidden()).toHaveLength(0)
})

it('falls back without Custom Highlight support', () => {
  const { guard, update } = prefixFixture('<p>甲乙丙丁</p>', 4)
  vi.stubGlobal('Highlight', undefined)
  update('<p>甲乙丙丁</p>')
  expect(line(guard.clip(shape(60, 40)))).toBe('0')
  expect(hidden()).toHaveLength(0)
})

it('disposes only its own range and removes the shared registry after the last owner', () => {
  const a = prefixFixture('<p>甲乙丙丁</p>', 4)
  const b = prefixFixture('<p>一二三四</p>', 4)
  expect(hidden()).toHaveLength(2)
  a.guard.dispose()
  expect(hidden()).toHaveLength(1)
  expect(hiddenText()).toBe('一二三四')
  b.guard.dispose()
  expect(CSS.highlights.has('first-text-pending')).toBe(false)
  expect(b.guard.clip(shape(60, 40))).toBeUndefined()
})

it('refreshes the hidden end across appended and replaced Markdown child nodes', () => {
  const { guard, content, append, update } = prefixFixture('<p>甲乙丙丁</p>', 4)
  guard.clip(shape(60, 40))
  const old = hidden()[0]!
  append('<p>新加<strong>后缀</strong></p>')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('丙丁新加后缀')
  expect(hidden()).not.toContain(old)
  expect(hidden()[0]!.endContainer).toBe(content)
  expect(hidden()[0]!.endOffset).toBe(content.childNodes.length)
  update('<p>甲<strong>乙丙</strong>丁</p><p>替换后的后缀</p>')
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('丙丁替换后的后缀')
  expect(hidden()[0]!.endContainer).toBe(content)
  expect(hidden()[0]!.endOffset).toBe(content.childNodes.length)
})

it('does not extend a sealed word across an explicit hard line break', () => {
  const { guard, update } = prefixFixture('<p>Hello</p>', 5, false, () => 10)
  guard.seal()
  update('<p>Hello<br>world</p>')
  expect(guard.clip(shape(70, 40))).toBeUndefined()
  expect(hidden()).toHaveLength(0)
})

it.each([
  '<span style="display:inline-block;width:70px;height:18px;background:red"></span>',
  '<code></code>',
  '<span style="display:inline-block;background:red"> </span>',
])('waits for the whole first line containing an empty decorated box: %s', (html) => {
  const { guard, content } = prefixFixture('<p>甲' + html + '乙丙丁</p>', 4)
  const decor = content.querySelector('span, code')!
  decor.getBoundingClientRect = () => rect(30, 10, 100, 30)
  guard.measure(shape(220, 100))
  expect(line(guard.clip(shape(60, 40)))).toBe('0')
  expect(hidden()).toHaveLength(0)
  expect(guard.clip(shape(220, 100))).toBeUndefined()
})

it('hides the cursor only while a first-line suffix is masked and clears on dispose', () => {
  const { guard, content } = prefixFixture(
    '<p>甲乙丙丁</p><span class="stream-cursor"><span></span></span>',
    4
  )
  const cursor = content.querySelector('.stream-cursor')!
  cursor.getBoundingClientRect = () => rect(90, 10, 93, 30)
  guard.measure(shape(220, 100))
  guard.clip(shape(60, 40))
  expect(hiddenText()).toBe('丙丁')
  expect(content.hasAttribute('data-first-text-pending')).toBe(true)
  guard.clip(shape(100, 40))
  expect(content.hasAttribute('data-first-text-pending')).toBe(false)
  const next = createFirstTextReveal(content.parentElement!, content)
  next.measure(shape(220, 100))
  next.clip(shape(60, 40))
  expect(content.hasAttribute('data-first-text-pending')).toBe(true)
  next.dispose()
  expect(content.hasAttribute('data-first-text-pending')).toBe(false)
})
