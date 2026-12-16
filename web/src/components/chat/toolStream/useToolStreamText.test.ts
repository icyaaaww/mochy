import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, effectScope, nextTick, ref } from 'vue'
import type { ToolCallState } from '@/features/chat/types'
import { STREAM_REVEAL_DURATION } from '@/components/chat/messageBubble/useSmoothStreamPresentation'
import { installRafClock, type RafClock } from '@/test/rafClock'
import ToolStreamText from './ToolStreamText.vue'
import { useRawToolStream } from './useRawToolStream'
import {
  lineNumberOpacity,
  sliceStreamRuns,
  useToolStreamText,
  type UseToolStreamTextResult,
} from './useToolStreamText'

let clock: RafClock

beforeEach(() => {
  clock = installRafClock()
})

afterEach(() => {
  clock.restore()
  vi.restoreAllMocks()
})

function setupComposable(
  initial: string,
  opts?: {
    streaming?: boolean
    finish?: boolean
    pace?: boolean
    budgetMs?: number
  }
) {
  const source = ref(initial)
  const streaming = ref(opts?.streaming ?? false)
  const finish = ref(opts?.finish ?? false)
  const scope = effectScope()
  let api!: UseToolStreamTextResult
  scope.run(() => {
    api = useToolStreamText(() => source.value, {
      streaming: opts?.streaming !== undefined ? () => streaming.value : undefined,
      finish: opts?.finish !== undefined ? () => finish.value : undefined,
      pace: opts?.pace,
      budgetMs: opts?.budgetMs,
    })
  })
  return { api, source, streaming, finish, scope }
}

describe('useToolStreamText', () => {
  it('shows mount-time baseline immediately with zero fade runs or scheduled frames', async () => {
    const { api, scope } = setupComposable('archived baseline', { streaming: false })
    await nextTick()
    expect(api.text.value).toBe('archived baseline')
    expect(api.runs.value).toEqual([])
    expect(api.pending.value).toBe(false)
    expect(api.complete.value).toBe(true)
    expect(clock.rafQueue.size).toBe(0)
    scope.stop()
  })

  it('paces prefix appends on a spring and fades revealed runs over 180ms before clearing', async () => {
    const { api, source, streaming, scope } = setupComposable('', { streaming: true })
    source.value = 'hello streaming world!'
    await nextTick()

    expect(api.text.value).toBe('')
    expect(api.pending.value).toBe(true)
    expect(api.complete.value).toBe(false)
    expect(clock.rafQueue.size).toBe(1)

    clock.flushFrame(16)
    expect(api.text.value.length).toBeGreaterThanOrEqual(1)
    expect('hello streaming world!'.startsWith(api.text.value)).toBe(true)
    expect(api.runs.value.length).toBeGreaterThanOrEqual(1)
    expect(api.runs.value[0]?.opacity).toBe(0)

    clock.flushFrame(16)
    expect(api.runs.value[0]?.opacity).toBeGreaterThan(0)
    expect(api.runs.value[0]?.opacity).toBeLessThan(1)

    streaming.value = false
    await nextTick()
    clock.drain()

    expect(api.text.value).toBe('hello streaming world!')
    expect(api.pending.value).toBe(false)
    expect(api.complete.value).toBe(true)
    expect(api.runs.value).toEqual([])
    expect(clock.rafQueue.size).toBe(0)
    scope.stop()
  })

  it('never splits surrogate pairs, combining marks, or ZWJ emoji sequences mid-grapheme', async () => {
    const { api, source, scope } = setupComposable('', { streaming: true })
    const expected = '👨‍👩‍👧‍👦e\u0301🚀🇨🇳'
    source.value = expected
    await nextTick()

    let prev = ''
    let guard = 0
    while (clock.rafQueue.size > 0 && guard++ < 200) {
      clock.flushFrame(16)
      const cur = api.text.value
      expect(cur.startsWith(prev)).toBe(true)
      // Every revealed step must contain valid complete UTF-16 pairs and never end with a lone ZWJ or combining mark.
      expect(cur).not.toMatch(/[\uD800-\uDBFF]$/)
      expect(cur).not.toMatch(/\u200D$/)
      expect(cur).not.toMatch(/e$/)
      prev = cur
    }
    expect(api.text.value).toBe(expected)
    scope.stop()
  })

  it('re-segments split ZWJ sequence arriving across consecutive chunks while queued', async () => {
    const { api, source, scope } = setupComposable('', { streaming: true })
    source.value = 'x👨'
    await nextTick()
    // Release only 'x' on frame 1 so '👨' stays in queue.
    clock.flushFrame(16)
    expect(api.text.value).toBe('x')

    source.value = 'x👨‍👩‍👧'
    await nextTick()
    let guard = 0
    while (api.text.value === 'x' && clock.rafQueue.size > 0 && guard++ < 20) {
      clock.flushFrame(16)
    }
    // Next grapheme released after 'x' must be the full joined family emoji, never '👨' alone.
    expect(api.text.value).toBe('x👨‍👩‍👧')
    clock.drain()
    expect(api.runs.value).toEqual([])
    scope.stop()
  })

  it('paces across frames in ToolStreamText when streaming is true and pace is omitted', async () => {
    const wrapper = mount(ToolStreamText, {
      props: { text: '', streaming: true },
    })
    await wrapper.setProps({ text: 'hello streaming text' })
    // With omitted `pace`, `pace` must default to `true` when `streaming` is true (not Vue's `false` boolean default).
    expect(wrapper.text()).toBe('')
    expect(clock.rafQueue.size).toBe(1)

    clock.flushFrame(16)
    await nextTick()
    expect(wrapper.text().length).toBeGreaterThanOrEqual(1)
    expect(wrapper.text().length).toBeLessThan('hello streaming text'.length)
    expect(wrapper.findAll('[data-stream-fade]').length).toBeGreaterThanOrEqual(1)

    clock.drain()
    await nextTick()
    expect(wrapper.text()).toBe('hello streaming text')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
    wrapper.unmount()
  })

  it('drains queued tail smoothly on ToolStreamText when streaming flips from true to false', async () => {
    const wrapper = mount(ToolStreamText, {
      props: { text: '', streaming: true },
    })
    await wrapper.setProps({ text: 'tail queued across stream end' })
    clock.flushFrame(16)
    await nextTick()
    const mid = wrapper.text()
    expect(mid.length).toBeGreaterThanOrEqual(1)
    expect(mid.length).toBeLessThan('tail queued across stream end'.length)

    // Ending streaming must NOT snap the remaining queued tail in one tick.
    await wrapper.setProps({ streaming: false })
    expect(wrapper.text()).toBe(mid)

    clock.flushFrame(16)
    await nextTick()
    expect(wrapper.text().length).toBeGreaterThan(mid.length)
    expect(wrapper.text().length).toBeLessThan('tail queued across stream end'.length)

    clock.drain()
    await nextTick()
    expect(wrapper.text()).toBe('tail queued across stream end')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
    wrapper.unmount()
  })

  it('updates text synchronously with pace: false while animating inline fade runs on rAF', async () => {
    const wrapper = mount(ToolStreamText, {
      props: { text: 'head:', pace: false },
    })
    expect(wrapper.text()).toBe('head:')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)

    await wrapper.setProps({ text: 'head:tail' })
    // DOM text is immediately updated before any rAF tick.
    expect(wrapper.text()).toBe('head:tail')
    const spansBefore = wrapper.findAll('[data-stream-fade]')
    expect(spansBefore).toHaveLength(1)
    expect(spansBefore[0]?.text()).toBe('tail')
    expect((spansBefore[0]?.element as HTMLElement).style.opacity).toBe('0')

    clock.flushFrame(60)
    await nextTick()
    const midOpacity = Number(
      (wrapper.find('[data-stream-fade]').element as HTMLElement).style.opacity
    )
    expect(midOpacity).toBeCloseTo(1 - (1 - 60 / STREAM_REVEAL_DURATION) ** 3, 4)

    clock.flushFrame(STREAM_REVEAL_DURATION)
    await nextTick()
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
    expect(wrapper.text()).toBe('head:tail')
    wrapper.unmount()
  })

  it('fast-forwards immediately when finish flips to true', async () => {
    const { api, source, finish, scope } = setupComposable('', {
      streaming: true,
      finish: false,
    })
    source.value = 'long queued payload here'
    await nextTick()
    clock.flushFrame(16)
    expect(api.pending.value).toBe(true)
    expect(api.text.value.length).toBeLessThan('long queued payload here'.length)

    finish.value = true
    await nextTick()
    expect(api.text.value).toBe('long queued payload here')
    expect(api.pending.value).toBe(false)

    clock.drain()
    expect(api.runs.value).toEqual([])
    scope.stop()
  })

  it('snaps immediately with empty runs on non-prefix replacement', async () => {
    const { api, source, scope } = setupComposable('prefix one', { streaming: true })
    source.value = 'prefix one two'
    await nextTick()
    clock.flushFrame(16)
    clock.flushFrame(32)
    expect(api.runs.value.length).toBeGreaterThan(0)

    source.value = 'completely different text'
    await nextTick()
    expect(api.text.value).toBe('completely different text')
    expect(api.runs.value).toEqual([])
    expect(api.pending.value).toBe(false)
    expect(clock.rafQueue.size).toBe(0)
    scope.stop()
  })

  it('snaps immediately with zero fade runs when prefers-reduced-motion is reduce', async () => {
    clock.setReducedMotion(true)
    const wrapper = mount(ToolStreamText, {
      props: { text: 'init ', streaming: true },
    })
    await wrapper.setProps({ text: 'init streamed' })
    expect(wrapper.text()).toBe('init streamed')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
    expect(clock.rafQueue.size).toBe(0)
    wrapper.unmount()
  })

  it('cancels pending animation frames on scope dispose', async () => {
    const cancelSpy = vi.spyOn(globalThis, 'cancelAnimationFrame')
    const { source, scope } = setupComposable('', { streaming: true })
    source.value = 'pending text'
    await nextTick()
    expect(clock.rafQueue.size).toBe(1)

    scope.stop()
    expect(cancelSpy).toHaveBeenCalledTimes(1)
    expect(clock.rafQueue.size).toBe(0)
  })
})

describe('sliceStreamRuns and lineNumberOpacity', () => {
  it('slices settled and active fading spans cleanly inside a sub-range', () => {
    const text = 'line1\nline2\nline3'
    const runs = [{ start: 8, end: 14, opacity: 0.4 }]
    expect(sliceStreamRuns(text, runs, 6, 11)).toEqual([
      { start: 6, text: 'li', opacity: 1 },
      { start: 8, text: 'ne2', opacity: 0.4 },
    ])
    expect(sliceStreamRuns(text, runs, 0, 5)).toEqual([{ start: 0, text: 'line1', opacity: 1 }])
  })

  it('returns gutter opacity only for newly revealed lines past offset 0', () => {
    const runs = [{ start: 5, end: 12, opacity: 0.35 }]
    expect(lineNumberOpacity(0, [{ start: 0, end: 5, opacity: 0.2 }])).toBeUndefined()
    expect(lineNumberOpacity(6, runs)).toBe(0.35)
    expect(lineNumberOpacity(12, runs)).toBeUndefined()
    expect(lineNumberOpacity(6, [{ start: 5, end: 12, opacity: 1 }])).toBeUndefined()
  })
})

describe('useRawToolStream', () => {
  it('parses args/result and streams inline scalar args while gating output on argsComplete', async () => {
    const call = ref<ToolCallState>({
      id: 'tc-1',
      name: 'custom_tool',
      status: 'running',
      args: '{"query":"alpha',
    })
    let raw!: ReturnType<typeof useRawToolStream>
    const Host = defineComponent({
      setup() {
        raw = useRawToolStream(() => call.value)
        return () => null
      },
    })
    const wrapper = mount(Host)

    expect(raw.argsStreaming.value).toBe(true)
    expect(raw.inlineArgsText.value).toBe('query alpha')
    expect(raw.displayInlineArgs.value).toBe('query alpha')
    expect(raw.argsComplete.value).toBe(false)

    call.value = {
      ...call.value,
      args: '{"query":"alpha beta","body":"line1\\nline2"}',
    }
    await nextTick()
    expect(raw.blockArgs.value).toEqual([['body', 'line1\nline2']])
    expect(raw.displayInlineArgs.value.length).toBeLessThan('query alpha beta'.length)

    call.value = {
      ...call.value,
      status: 'done',
      result: 'ok output',
    }
    await nextTick()
    expect(raw.argsStreaming.value).toBe(false)
    clock.drain()
    expect(raw.displayInlineArgs.value).toBe('query alpha beta')
    expect(raw.argsComplete.value).toBe(true)
    expect(raw.displayOutput.value).toBe('ok output')
    wrapper.unmount()
  })
})
