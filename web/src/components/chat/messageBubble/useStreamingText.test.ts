import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { defineComponent, ref, type Ref } from 'vue'
import { mount } from '@vue/test-utils'
import {
  useStreamingText,
  type StreamChannelControl,
  type UseStreamingTextResult,
} from './useStreamingText'

// ---------------------------------------------------------------------------
// Controllable requestAnimationFrame: tests drive frames manually with a
// chosen elapsed time so char-release is deterministic (no real timers).
// ---------------------------------------------------------------------------
let rafCallbacks: Array<(ts: number) => void> = []
let clock = 0

const flushFrame = (deltaMs = 16) => {
  clock += deltaMs
  const pending = rafCallbacks
  rafCallbacks = []
  pending.forEach((cb) => cb(clock))
}

/** Run frames until both queues are drained (bounded to avoid infinite loops). */
const drain = (maxFrames = 2000) => {
  let i = 0
  while (rafCallbacks.length > 0 && i < maxFrames) {
    flushFrame(1000) // huge delta → release as much as caps allow each frame
    i++
  }
}

beforeEach(() => {
  rafCallbacks = []
  clock = 0
  globalThis.requestAnimationFrame = ((cb: (ts: number) => void) => {
    rafCallbacks.push(cb)
    return rafCallbacks.length
  }) as typeof requestAnimationFrame
  globalThis.cancelAnimationFrame = (() => {}) as typeof cancelAnimationFrame
})

afterEach(() => {
  rafCallbacks = []
})

// Mount the composable inside a real component so onUnmounted is valid.
function setup(opts: {
  content: Ref<string>
  reasoning?: Ref<string | undefined>
  isStreaming: Ref<boolean>
  contentCtrl?: StreamChannelControl
  reasoningCtrl?: StreamChannelControl
}) {
  let api!: UseStreamingTextResult
  const Comp = defineComponent({
    setup() {
      api = useStreamingText({
        rawContent: opts.content,
        rawReasoning: opts.reasoning ?? ref<string | undefined>(undefined),
        isStreaming: opts.isStreaming,
        content: opts.contentCtrl,
        reasoning: opts.reasoningCtrl,
      })
      return () => null
    },
  })
  const wrapper = mount(Comp)
  return { api, wrapper }
}

describe('useStreamingText', () => {
  describe('mount baseline (no animation)', () => {
    it('shows historical (already-sent) message text instantly via mount baseline', async () => {
      // Real path: a historical message already holds its full text when the
      // bubble mounts (it never receives post-mount deltas). The mount-time
      // baseline snap must show it at once with no animation.
      const content = ref('archived answer')
      const { api } = setup({
        content,
        isStreaming: ref(false),
      })
      await Promise.resolve()
      expect(api.displayContent.value).toBe('archived answer')
      expect(rafCallbacks.length).toBe(0)
    })

    it('shows a complete live burst that arrived before the first bubble paint whole, as it appears', async () => {
      const content = ref('complete live answer')
      const { api } = setup({
        content,
        isStreaming: ref(false),
        contentCtrl: { animateInitial: true },
      })
      await Promise.resolve()
      // Waits for its bubble (the waiting dots hand over on the first release)...
      expect(api.displayContent.value).toBe('')
      expect(api.contentPending.value).toBe(true)
      // ...then shows whole: it was complete before the reader saw it.
      flushFrame(16)
      expect(api.displayContent.value).toBe(content.value)
    })
  })

  describe('append smoothing', () => {
    it('releases the first char within one frame and never delays it', async () => {
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })
      content.value = 'streaming text here'
      await Promise.resolve()
      expect(api.displayContent.value).toBe('') // not yet — waiting for frame
      expect(rafCallbacks.length).toBeGreaterThan(0)
      flushFrame(16) // one ~16ms frame
      // The first char shows on the first frame, whatever the speed.
      expect(api.displayContent.value.length).toBeGreaterThanOrEqual(1)
      expect('streaming text here'.startsWith(api.displayContent.value)).toBe(true)
    })

    it('eventually displays the full appended text (no loss, no extra)', async () => {
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })
      content.value = 'The quick brown fox 你好世界 🚀'
      await Promise.resolve()
      drain()
      expect(api.displayContent.value).toBe('The quick brown fox 你好世界 🚀')
    })

    it('does not split multi-byte emoji across frames', async () => {
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })
      content.value = '🚀🎉🔥'
      await Promise.resolve()
      // Drain frame by frame; every intermediate value must be valid (no lone surrogate)
      let guard = 0
      while (rafCallbacks.length > 0 && guard++ < 100) {
        flushFrame(16)
        const v = api.displayContent.value
        // A split surrogate would make length odd in UTF-16 terms for these chars
        expect([...v].every((cp) => cp.length === 2 || cp.length === 1)).toBe(true)
      }
      expect(api.displayContent.value).toBe('🚀🎉🔥')
    })

    it('does not jump a line after idle gaps between small chunks (DT_CAP + clock reset)', async () => {
      // The "一跳一两行" regression: small chunks arrive with gaps; the queue
      // briefly drains between them. A stale frame timestamp must NOT let the
      // next chunk's first frame release a whole line at once.
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })

      let prevLen = 0
      let maxJump = 0
      let full = ''
      for (let chunk = 0; chunk < 6; chunk++) {
        full += 'word '.repeat(4) // 20 chars per chunk
        content.value = full
        await Promise.resolve()
        let guard = 0
        while (rafCallbacks.length > 0 && guard++ < 500) {
          flushFrame(300) // big gap between scheduled frames — DT_CAP neutralizes it
          const curLen = api.displayContent.value.length
          maxJump = Math.max(maxJump, curLen - prevLen)
          prevLen = curLen
        }
      }
      // A line is dozens of chars; a small-queue clamped frame releases only a few.
      expect(maxJump).toBeLessThanOrEqual(20)
      expect(api.displayContent.value).toBe(full)
    })

    it('bounds a single frame to MAX_CHARS_PER_FRAME on a huge backlog', async () => {
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })
      const big = 'x'.repeat(20000)
      content.value = big
      await Promise.resolve()
      let prevLen = 0
      let maxJump = 0
      let guard = 0
      while (rafCallbacks.length > 0 && guard++ < 5000) {
        flushFrame(1000) // pathological frame time
        const curLen = api.displayContent.value.length
        maxJump = Math.max(maxJump, curLen - prevLen)
        prevLen = curLen
      }
      expect(maxJump).toBeLessThanOrEqual(400) // MAX_CHARS_PER_FRAME
      expect(api.displayContent.value).toBe(big)
    })
  })

  describe('replace (snap, never animated)', () => {
    it('snaps instantly when content is replaced rather than appended', async () => {
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })
      // First append some text and partially reveal it
      content.value = 'partial answer being streamed'
      await Promise.resolve()
      flushFrame(16)
      // Now a replacement (e.g. error text) that is NOT a prefix-extension
      content.value = '抱歉，发送消息时出现错误'
      await Promise.resolve()
      expect(api.displayContent.value).toBe('抱歉，发送消息时出现错误')
    })
  })

  describe('flush on stream end', () => {
    it('drains the remaining queue smoothly after streaming → sent (no dump-snap)', async () => {
      const content = ref('')
      const isStreaming = ref(true)
      const { api } = setup({
        content,
        isStreaming,
      })
      content.value = 'a fairly long streamed answer that is only partly shown'
      await Promise.resolve()
      flushFrame(16) // reveal just the first char(s)
      const shownAtEnd = api.displayContent.value
      expect(shownAtEnd.length).toBeLessThan(content.value.length)
      // Stream ends — must NOT snap the whole tail out at once.
      isStreaming.value = false
      await Promise.resolve()
      expect(api.displayContent.value).toBe(shownAtEnd) // unchanged this tick
      expect(rafCallbacks.length).toBeGreaterThan(0) // still animating
      // Driving frames reveals the rest progressively and converges to full text.
      drain()
      expect(api.displayContent.value).toBe(content.value)
    })
  })

  describe('reasoning channel', () => {
    it('smooths reasoning independently of content', async () => {
      const content = ref('')
      const reasoning = ref<string | undefined>('')
      const { api } = setup({
        content,
        reasoning,
        isStreaming: ref(true),
      })
      reasoning.value = '让我思考一下这个问题'
      await Promise.resolve()
      drain()
      expect(api.displayReasoning.value).toBe('让我思考一下这个问题')
      expect(api.displayContent.value).toBe('') // content untouched
    })
  })

  describe('baseline at mount', () => {
    it('shows pre-existing content immediately (no replay) on a remount mid-stream', async () => {
      // Simulates placeholder→real-id remount: component is created while
      // content already holds text. That baseline must show at once.
      const content = ref('already streamed prefix')
      const { api } = setup({
        content,
        isStreaming: ref(true),
      })
      await Promise.resolve()
      expect(api.displayContent.value).toBe('already streamed prefix')
      // A subsequent delta animates from there
      content.value = 'already streamed prefix + new'
      await Promise.resolve()
      drain()
      expect(api.displayContent.value).toBe('already streamed prefix + new')
    })

    it('snaps pre-existing reasoning on a shared-container remount, then animates new text', async () => {
      // Reasoning→text shared container: when text claims a Message that already
      // holds reasoning, the id flips and the bubble remounts. The new instance
      // must show the full existing reasoning at once (baseline snap), not replay
      // it, while the body text animates forward from empty.
      const content = ref('')
      const reasoning = ref<string | undefined>('让我先分析这个问题的边界条件')
      const { api } = setup({
        content,
        reasoning,
        isStreaming: ref(true),
      })
      await Promise.resolve()
      expect(api.displayReasoning.value).toBe('让我先分析这个问题的边界条件')
      expect(api.displayContent.value).toBe('')
      // Body text now streams in; reasoning stays put.
      content.value = '答案是'
      await Promise.resolve()
      drain()
      expect(api.displayContent.value).toBe('答案是')
      expect(api.displayReasoning.value).toBe('让我先分析这个问题的边界条件')
    })
  })

  describe('orchestration: gate', () => {
    it('holds the queue (releases nothing) while the gate is closed', async () => {
      const content = ref('')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      content.value = 'gated text'
      await Promise.resolve()
      // RAF scheduled, but the gate is shut → nothing released across many frames.
      for (let i = 0; i < 10; i++) flushFrame(1000)
      expect(api.displayContent.value).toBe('')

      // Opening the gate re-arms the loop and the queue drains.
      open.value = true
      await Promise.resolve()
      drain()
      expect(api.displayContent.value).toBe('gated text')
    })

    it('a gated channel does not even release its first char', async () => {
      const content = ref('')
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => false },
      })
      content.value = 'x'
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('') // first-char guarantee yields to the gate
    })
  })

  describe('orchestration: gate opening (late reveal)', () => {
    it('shows text held behind a closed gate at once when it opens', async () => {
      const content = ref('')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      content.value = 'x'.repeat(300)
      await Promise.resolve()
      flushFrame(16)
      open.value = true
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('x'.repeat(300))
    })

    it('shows the backlog at once even when no frame ran between its arrival and the opening', async () => {
      const content = ref('')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      content.value = 'x'.repeat(300)
      open.value = true
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('x'.repeat(300))
    })

    it('types text that arrives only after the gate opened', async () => {
      const content = ref('')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      open.value = true
      await Promise.resolve()
      content.value = 'y'.repeat(200)
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value.length).toBeLessThan(200)
    })

    it('treats mount-time text under a closed gate as held, not as baseline', async () => {
      const open = ref(false)
      const { api } = setup({
        content: ref('already here'),
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      expect(api.displayContent.value).toBe('')
      expect(api.contentPending.value).toBe(true)
      open.value = true
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('already here')
    })

    it('types deltas normally after the held text was shown', async () => {
      const content = ref('held')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      open.value = true
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('held')
      content.value = 'held' + 'y'.repeat(200)
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value.length).toBeLessThan(204)
    })
  })

  describe('orchestration: finish (fast-forward)', () => {
    it('releases the whole backlog in one frame once finish() turns true', async () => {
      const content = ref('')
      const finish = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { finish: () => finish.value },
      })
      const long = 'z'.repeat(2000)
      content.value = long
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value.length).toBeLessThan(long.length)
      finish.value = true
      await Promise.resolve()
      flushFrame(16)
      // Beyond MAX_CHARS_PER_FRAME: fast-forward is one block, not a fast typewriter.
      expect(api.displayContent.value).toBe(long)
      expect(api.contentPending.value).toBe(false)
    })

    it('waits for a closed gate before fast-forwarding', async () => {
      const content = ref('')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value, finish: () => true },
      })
      content.value = 'abc'
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('')
      open.value = true
      await Promise.resolve()
      flushFrame(16)
      expect(api.displayContent.value).toBe('abc')
    })
  })

  describe('lag bound', () => {
    const framesUntil = (done: () => boolean, deltaMs = 16) => {
      let frames = 0
      while (rafCallbacks.length > 0 && frames < 1000 && !done()) {
        flushFrame(deltaMs)
        frames++
      }
      return frames
    }

    it('shows a large burst completely within MAX_LAG_MS', async () => {
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true) })
      const burst = 'b'.repeat(1500)
      content.value = burst
      await Promise.resolve()
      const frames = framesUntil(() => api.displayContent.value === burst)
      expect(api.displayContent.value).toBe(burst)
      // 800ms at 16ms frames = 50 frames (+1 for the first frame's baseline).
      expect(frames).toBeLessThanOrEqual(51)
      // Still typed, not dumped in a frame or two.
      expect(frames).toBeGreaterThan(5)
    })

    it('keeps the bound in wall-clock time when frames are slow', async () => {
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true) })
      const burst = 'b'.repeat(1200)
      content.value = burst
      await Promise.resolve()
      // A busy main thread: 80ms frames, above the per-frame speed clamp.
      const frames = framesUntil(() => api.displayContent.value === burst, 80)
      expect(api.displayContent.value).toBe(burst)
      expect((frames - 1) * 80).toBeLessThanOrEqual(800)
    })

    it('keeps every chunk of a steady fast stream within the bound', async () => {
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true) })
      // Each chunk: [arrival frame, length it brings the raw text to].
      const chunks: Array<[number, number]> = []
      let maxLagFrames = 0
      for (let frame = 0; frame < 300; frame++) {
        if (frame % 5 === 0 && frame < 200) {
          content.value += 'c'.repeat(80)
          chunks.push([frame, content.value.length])
          await Promise.resolve()
        }
        flushFrame(16)
        while (chunks.length && api.displayContent.value.length >= chunks[0]![1]) {
          maxLagFrames = Math.max(maxLagFrames, frame - chunks.shift()![0])
        }
      }
      expect(chunks).toHaveLength(0)
      // A chunk is never more than one lag window (50 frames) behind.
      expect(maxLagFrames).toBeLessThanOrEqual(50)
    })

    it('keeps the typing close behind a steady stream', async () => {
      // A step ends when its successor's data arrives; what is still queued then
      // shows at once, so a steady stream must not build up a backlog.
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true) })
      for (let frame = 0; frame < 150; frame++) {
        if (frame % 3 === 0) content.value += 'x'.repeat(8) // 160 chars/s
        await Promise.resolve()
        flushFrame(16)
      }
      // About 150ms of the stream: 24 chars.
      expect(content.value.length - api.displayContent.value.length).toBeLessThanOrEqual(30)
    })

    it('bends the typing speed when a burst lands instead of setting it', async () => {
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true) })
      const perFrame: number[] = []
      let shown = 0
      for (let frame = 0; frame < 160; frame++) {
        if (frame < 40 && frame % 4 === 0) content.value += 'a'.repeat(3)
        if (frame === 40) content.value += 'b'.repeat(260)
        await Promise.resolve()
        flushFrame(16)
        perFrame.push(api.displayContent.value.length - shown)
        shown = api.displayContent.value.length
      }
      expect(api.displayContent.value).toBe(content.value)
      const after = perFrame.slice(40)
      const peak = after.indexOf(Math.max(...after))
      // Speeds up over about a quarter second, a char or two more each frame…
      expect(peak).toBeGreaterThanOrEqual(10)
      for (let i = 1; i <= peak; i++) expect(after[i]! - after[i - 1]!).toBeLessThanOrEqual(3)
      // …and slows into the end instead of stopping dead.
      const typed = after.filter((n) => n > 0)
      expect(typed.at(-1)).toBeLessThanOrEqual(2)
      for (let i = peak + 1; i < typed.length; i++)
        expect(typed[i - 1]! - typed[i]!).toBeLessThanOrEqual(3)
      // Within the per-frame cap of a fast reader.
      expect(Math.max(...after)).toBeLessThanOrEqual(17)
    })

    it('keeps a short tail moving at a floor speed', async () => {
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true) })
      content.value = 'ab'
      await Promise.resolve()
      // Two chars must not crawl out over the whole lag window.
      const frames = framesUntil(() => api.displayContent.value === 'ab')
      expect(frames).toBeLessThanOrEqual(6)
    })

    it('does not count time spent behind a closed gate', async () => {
      const content = ref('')
      const open = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { gate: () => open.value },
      })
      content.value = 'g'.repeat(100)
      await Promise.resolve()
      for (let i = 0; i < 100; i++) flushFrame(16)
      expect(api.displayContent.value).toBe('')
    })
  })

  describe('orchestration: budget mode (tool output)', () => {
    const drain = (done: () => boolean) => {
      let frames = 0
      while (rafCallbacks.length > 0 && frames < 500 && !done()) {
        flushFrame(16)
        frames++
      }
      return frames
    }

    it('drains a large blob within the budget window, capped per frame', async () => {
      const blob = 'z'.repeat(5000)
      const reasoning = ref<string | undefined>('')
      const { api } = setup({
        content: ref(''),
        reasoning,
        isStreaming: ref(true),
        reasoningCtrl: { budgetMs: 500 },
      })
      reasoning.value = blob
      await Promise.resolve()
      const frames = drain(() => api.displayReasoning.value === blob)
      expect(api.displayReasoning.value).toBe(blob)
      // 500ms at 16ms frames = 31.25 frames (+1 for the first frame's baseline).
      expect(frames).toBeLessThanOrEqual(33)
      // And it is bounded by MAX_CHARS_PER_FRAME (never a single-frame dump).
      expect(frames).toBeGreaterThanOrEqual(5000 / 400 - 1)
    })

    it('shows a modest blob well before the default lag bound', async () => {
      const blob = 'y'.repeat(600)
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true), contentCtrl: { budgetMs: 500 } })
      content.value = blob
      await Promise.resolve()
      expect(drain(() => api.displayContent.value === blob)).toBeLessThanOrEqual(33)
    })

    it('gives each append its own window: a later blob does not inherit an earlier deadline', async () => {
      const content = ref('')
      const { api } = setup({ content, isStreaming: ref(true), contentCtrl: { budgetMs: 500 } })
      content.value = 'a'.repeat(300)
      await Promise.resolve()
      for (let i = 0; i < 25; i++) flushFrame(16) // 400ms into the first window
      content.value += 'b'.repeat(300)
      await Promise.resolve()
      // The second blob still types over its own window, not dumped within 100ms…
      for (let i = 0; i < 7; i++) flushFrame(16)
      expect(api.displayContent.value.length).toBeLessThan(600)
      // …and lands within it.
      drain(() => api.displayContent.value.length === 600)
      expect(api.displayContent.value).toBe('a'.repeat(300) + 'b'.repeat(300))
    })
  })

  describe('orchestration: lifecycle (isComplete / isActive)', () => {
    it('reports active on first char and complete when drained + settled', async () => {
      const content = ref('')
      const isStreaming = ref(true)
      const { api } = setup({ content, isStreaming })
      expect(api.contentActive.value).toBe(false)
      expect(api.contentComplete.value).toBe(false)

      content.value = 'hello'
      await Promise.resolve()
      flushFrame(16)
      expect(api.contentActive.value).toBe(true)
      // Still streaming + queue maybe non-empty → not complete yet.
      drain()
      expect(api.displayContent.value).toBe('hello')
      // Queue drained but stream still open → rawSettled() default is !isStreaming → false.
      expect(api.contentComplete.value).toBe(false)

      isStreaming.value = false
      await Promise.resolve()
      expect(api.contentComplete.value).toBe(true)
    })

    it('rawSettled lets a channel complete before isStreaming flips', async () => {
      const content = ref('')
      const settled = ref(false)
      const { api } = setup({
        content,
        isStreaming: ref(true),
        contentCtrl: { rawSettled: () => settled.value },
      })
      content.value = 'done args'
      await Promise.resolve()
      drain()
      expect(api.contentComplete.value).toBe(false) // not settled yet
      settled.value = true
      await Promise.resolve()
      expect(api.contentComplete.value).toBe(true)
    })

    it('a never-active empty channel is complete once settled (no deadlock)', async () => {
      const settled = ref(false)
      const { api } = setup({
        content: ref(''),
        isStreaming: ref(true),
        contentCtrl: { rawSettled: () => settled.value },
      })
      await Promise.resolve()
      expect(api.contentComplete.value).toBe(false)
      settled.value = true
      await Promise.resolve()
      // Empty channel that never animated must still resolve complete.
      expect(api.contentComplete.value).toBe(true)
    })
  })
})
