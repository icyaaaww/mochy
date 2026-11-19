import { describe, expect, it } from 'vitest'
import type { DisplayStep, DisplayStepKind } from '@/features/chat/utils/displaySteps'
import { createDisplaySequencer, TEXT_DRAIN_MS, type SequenceFlags } from './displaySequencer'

const APPEAR = 220
const FINISH: Record<DisplayStepKind, number> = { reasoning: 300, content: 180, tools: 260 }
const LIVE: SequenceFlags = { live: true, baseline: false, snap: false, hold: null, paused: false }
const IDLE: SequenceFlags = { live: false, baseline: false, snap: false, hold: null, paused: false }

const step = (
  key: string,
  kind: DisplayStepKind,
  hasData: boolean,
  settled: boolean,
  exempt = false
): DisplayStep => ({ key, kind, hasData, settled, ...(exempt ? { exempt } : {}) })

function harness(initialFlags: SequenceFlags = LIVE) {
  const seq = createDisplaySequencer(() => ({ appearMs: APPEAR, finishMs: FINISH }))
  let flags = initialFlags
  let now = 1000
  let steps: DisplayStep[] = []
  let last = seq.advance(steps, now, flags)
  const run = () => (last = seq.advance(steps, now, flags))
  return {
    set(next: DisplayStep[]) {
      steps = next
      return run()
    },
    /** `hold: true` begins a hold over the steps listed now, as the list does. */
    flags(next: Partial<Omit<SequenceFlags, 'hold'>> & { hold?: boolean }) {
      const { hold, ...rest } = next
      flags = { ...flags, ...rest }
      if (hold !== undefined) flags.hold = hold ? new Set(steps.map((s) => s.key)) : null
      return run()
    },
    /** Advance the clock, firing every scheduled wake-up on the way like the timer would. */
    tick(ms: number) {
      const target = now + ms
      while (last.nextAt !== undefined && last.nextAt <= target) {
        now = last.nextAt
        run()
      }
      now = target
      return run()
    },
    view: (key: string) => last.views.get(key)!,
    get last() {
      return last
    },
  }
}

describe('display sequencer', () => {
  it('reveals a later step only after the earlier one is done', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false), step('c', 'content', true, false)])
    expect(h.view('r').revealed).toBe(true)
    expect(h.view('c').revealed).toBe(false)
    // Thinking settles; the body already has data → reasoning fast-forwards.
    h.set([step('r', 'reasoning', true, true), step('c', 'content', true, false)])
    expect(h.view('r')).toMatchObject({ ended: true, fastForward: true, done: false })
    expect(h.view('c').revealed).toBe(false)
    h.tick(FINISH.reasoning - 1)
    expect(h.view('c').revealed).toBe(false)
    h.tick(1)
    expect(h.view('r').done).toBe(true)
    expect(h.view('c').revealed).toBe(true)
  })

  describe('one stream: a text step cut off by a successor while it is still typing', () => {
    const cut = () => [step('r', 'reasoning', true, true), step('c', 'content', true, false)]
    it('types out what it has, then hands over at once, folding on its own', () => {
      const h = harness()
      h.flags({ typing: new Set() })
      h.set([step('r', 'reasoning', true, false)])
      h.flags({ typing: new Set(['r']) })
      h.set(cut())
      // Not ended while it types: the reader sees how it ends.
      h.tick(400)
      expect(h.view('r')).toMatchObject({ ended: false })
      expect(h.view('c').revealed).toBe(false)
      h.flags({ typing: new Set() })
      expect(h.view('r')).toMatchObject({ ended: true, fastForward: false, done: true })
      // The reply goes on from it, not after a fold slot.
      expect(h.view('c').revealed).toBe(true)
    })

    it('shows the rest at once if it is still typing when the wait runs out', () => {
      const h = harness()
      h.flags({ typing: new Set(['r']) })
      h.set([step('r', 'reasoning', true, false)])
      h.set(cut())
      h.tick(TEXT_DRAIN_MS - 1)
      expect(h.view('r').ended).toBe(false)
      h.tick(1)
      expect(h.view('r')).toMatchObject({ ended: true, fastForward: true })
    })

    it('decides a pass later, when its bubble has reported, and folds at once with nothing left', () => {
      const h = harness()
      h.flags({ typing: new Set() })
      h.set([step('r', 'reasoning', true, false)])
      h.set(cut())
      expect(h.view('r').ended).toBe(false)
      h.tick(1)
      expect(h.view('r')).toMatchObject({ ended: true, fastForward: false })
    })

    it('lets a reply a tool cuts off type out before the tool shows', () => {
      const h = harness()
      h.flags({ typing: new Set(['c']) })
      h.set([step('c', 'content', true, false)])
      h.set([step('c', 'content', true, true), step('t', 'tools', true, true)])
      h.tick(300)
      expect(h.view('c').ended).toBe(false)
      expect(h.view('t').revealed).toBe(false)
      h.flags({ typing: new Set() })
      expect(h.view('c')).toMatchObject({ ended: true, fastForward: false })
      h.tick(FINISH.content)
      expect(h.view('t').revealed).toBe(true)
    })

    it('leaves tools and a step final on arrival as they were', () => {
      const h = harness()
      h.flags({ typing: new Set(['t']) })
      h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
      expect(h.view('t')).toMatchObject({ ended: true, fastForward: true })
    })
  })

  it('keeps a settled step following the stream until a successor arrives', () => {
    const h = harness()
    h.set([step('t', 'tools', true, true)])
    h.tick(5000)
    // Final data alone does not end it while the run is live: no successor yet.
    expect(h.view('t')).toMatchObject({ revealed: true, ended: false, done: false })
    h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
    expect(h.view('t')).toMatchObject({ ended: true, fastForward: true })
    h.tick(FINISH.tools)
    expect(h.view('c').revealed).toBe(true)
  })

  it('does not end a step whose data is still changing, even with a successor', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false), step('c', 'content', true, false)])
    h.tick(10_000)
    expect(h.view('r').ended).toBe(false)
    expect(h.view('c').revealed).toBe(false)
  })

  it('reveals queued steps already final at once, completed, with the live tail, as no batch', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false)])
    // A burst: two instant tools and the reply all land while thinking is open.
    const burst = (rSettled: boolean) => [
      step('r', 'reasoning', true, rSettled),
      step('t1', 'tools', true, true),
      step('t2', 'tools', true, true),
      step('c', 'content', true, false),
    ]
    h.set(burst(false))
    expect(h.last.batch.size).toBe(0)
    h.set(burst(true))
    h.tick(FINISH.reasoning - 1)
    expect(h.view('t1').revealed).toBe(false)
    h.tick(1)
    // No appear slot each: the final tools show completed, the reply keeps typing.
    for (const key of ['t1', 't2']) {
      expect(h.view(key)).toMatchObject({
        revealed: true,
        ended: true,
        fastForward: true,
        done: true,
      })
    }
    expect(h.view('c')).toMatchObject({ revealed: true, ended: false })
    // Live, each of them opens its own row: only a release enters as one batch.
    expect(h.last.batch.size).toBe(0)
  })

  it('a single queued step, still streaming when its turn comes, is no batch', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false)])
    h.set([step('r', 'reasoning', true, true), step('c', 'content', true, false)])
    h.tick(FINISH.reasoning)
    expect(h.view('c')).toMatchObject({ revealed: true, ended: false })
    expect(h.last.batch.size).toBe(0)
  })

  it('a final step with nothing after it stays open while live, no batch', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false)])
    h.set([step('r', 'reasoning', true, true), step('t', 'tools', true, true)])
    h.tick(FINISH.reasoning)
    expect(h.view('t')).toMatchObject({ revealed: true, ended: false, done: false })
    expect(h.last.batch.size).toBe(0)
  })

  it('a final step with nothing after it, after the run, keeps its appear slot', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false), step('t', 'tools', true, true)])
    h.set([step('r', 'reasoning', true, true), step('t', 'tools', true, true)])
    h.flags({ live: false })
    h.tick(FINISH.reasoning)
    expect(h.view('t')).toMatchObject({ revealed: true, ended: true, done: false })
    h.tick(APPEAR)
    expect(h.view('t').done).toBe(true)
    expect(h.last.batch.size).toBe(0)
  })

  it('treats a parallel group as one step that waits for every member', () => {
    const h = harness()
    h.set([step('g', 'tools', true, false), step('c', 'content', true, false)])
    h.tick(1000)
    expect(h.view('g').ended).toBe(false)
    expect(h.view('c').revealed).toBe(false)
    h.set([step('g', 'tools', true, true), step('c', 'content', true, false)])
    h.tick(FINISH.tools)
    expect(h.view('c').revealed).toBe(true)
  })

  it('ends the last step naturally when the run finishes, without a fast-forward', () => {
    const h = harness()
    h.set([step('c', 'content', true, false)])
    h.set([step('c', 'content', true, true)])
    expect(h.view('c').ended).toBe(false)
    h.flags({ live: false })
    expect(h.view('c')).toMatchObject({ ended: true, fastForward: false })
    h.tick(APPEAR)
    expect(h.view('c').done).toBe(true)
    expect(h.last.pending).toBe(false)
  })

  it('still drains queued steps in order after the run finishes', () => {
    const h = harness()
    const steps = (rSettled: boolean) => [
      step('r', 'reasoning', true, rSettled),
      step('t', 'tools', true, true),
      step('c', 'content', true, true),
    ]
    h.set(steps(false))
    h.set(steps(true))
    h.flags({ live: false })
    expect(h.view('t').revealed).toBe(false)
    h.tick(FINISH.reasoning)
    // The final tool takes no slot; the body behind it shows with it and,
    // nothing following, types out its tail (natural end).
    expect(h.view('t')).toMatchObject({
      revealed: true,
      ended: true,
      fastForward: true,
      done: true,
    })
    expect(h.view('c')).toMatchObject({ revealed: true, ended: true, fastForward: false })
    expect(h.last.batch.size).toBe(0)
    expect(h.last.pending).toBe(true)
    h.tick(APPEAR)
    expect(h.last.pending).toBe(false)
  })

  it('cuts a natural end short when a successor arrives late', () => {
    const h = harness()
    h.set([step('c', 'content', true, true)])
    h.flags({ live: false })
    expect(h.view('c').fastForward).toBe(false)
    h.flags({ live: true })
    h.set([step('c', 'content', true, true), step('t', 'tools', true, false)])
    expect(h.view('c').fastForward).toBe(true)
  })

  it('shows hydrated history as-is: done, never queued', () => {
    const h = harness({ ...IDLE, baseline: true })
    h.set([
      step('u', 'content', true, true, true),
      step('r', 'reasoning', true, true),
      step('t', 'tools', true, true),
      step('c', 'content', true, true),
    ])
    for (const key of ['r', 't', 'c']) {
      expect(h.view(key)).toMatchObject({ revealed: true, ended: true, done: true })
    }
    expect(h.last.pending).toBe(false)
    expect(h.last.nextAt).toBeUndefined()
  })

  it('reconnects into a live tail: existing steps shown, the open one keeps following', () => {
    const h = harness({ ...LIVE, baseline: true })
    h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
    h.flags({ baseline: false })
    expect(h.view('t')).toMatchObject({ revealed: true, done: true })
    expect(h.view('c')).toMatchObject({ revealed: true, ended: false, done: false })
    // A new step after reconnect queues behind the still-open body.
    h.set([
      step('t', 'tools', true, true),
      step('c', 'content', true, false),
      step('t2', 'tools', true, false),
    ])
    expect(h.view('t2').revealed).toBe(false)
  })

  it('reconnects into a finished live tail: it stays open until a successor, then hands off', () => {
    const h = harness({ ...LIVE, baseline: true })
    h.set([step('t', 'tools', true, true)])
    h.flags({ baseline: false })
    h.tick(5000)
    expect(h.view('t')).toMatchObject({ revealed: true, ended: false, done: false })
    h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
    expect(h.view('t')).toMatchObject({ ended: true, fastForward: true })
    expect(h.view('c').revealed).toBe(false)
    h.tick(FINISH.tools)
    expect(h.view('c').revealed).toBe(true)
  })

  it('snaps everything to its latest state on stop or failure', () => {
    const h = harness()
    const steps = [
      step('r', 'reasoning', true, false),
      step('t', 'tools', true, true),
      step('c', 'content', true, false),
    ]
    h.set(steps)
    expect(h.view('t').revealed).toBe(false)
    h.flags({ live: false, snap: true })
    for (const key of ['r', 't', 'c']) {
      expect(h.view(key)).toMatchObject({
        revealed: true,
        ended: true,
        fastForward: true,
        done: true,
      })
    }
    expect(h.last.pending).toBe(false)
  })

  it('never queues exempt rows, and counts them as successors', () => {
    const h = harness()
    h.set([step('c', 'content', true, true), step('u', 'content', true, true, true)])
    expect(h.view('u').revealed).toBe(true)
    expect(h.view('c')).toMatchObject({ ended: true, fastForward: true })
  })

  it('jumps every step before an exempt row mid-run to its latest state', () => {
    const h = harness()
    h.set([
      step('c', 'content', true, false),
      step('t', 'tools', true, true),
      step('r', 'reasoning', true, true),
    ])
    expect(h.view('r').revealed).toBe(false)
    h.set([
      step('c', 'content', true, true),
      step('t', 'tools', true, true),
      step('r', 'reasoning', true, true),
      step('u', 'content', true, true, true),
      step('c2', 'content', true, false),
    ])
    for (const key of ['c', 't', 'r']) {
      expect(h.view(key)).toMatchObject({
        revealed: true,
        ended: true,
        fastForward: true,
        done: true,
      })
    }
    expect(h.view('u').revealed).toBe(true)
    expect(h.view('c2').revealed).toBe(true)
  })

  it('reveals a still-running step before an exempt row without ending it', () => {
    const h = harness()
    h.set([step('c', 'content', true, false), step('t', 'tools', true, false)])
    h.set([
      step('c', 'content', true, true),
      step('t', 'tools', true, false),
      step('u', 'content', true, true, true),
    ])
    expect(h.view('t')).toMatchObject({ revealed: true, ended: false, done: false })
    h.set([
      step('c', 'content', true, true),
      step('t', 'tools', true, true),
      step('u', 'content', true, true, true),
    ])
    expect(h.view('t')).toMatchObject({ ended: true, done: true })
  })

  it('holds the queue behind a waiting step only while the run is live', () => {
    const h = harness()
    h.set([step('p', 'content', false, false), step('t', 'tools', true, true)])
    expect(h.view('p').revealed).toBe(true)
    expect(h.view('t').revealed).toBe(false)
    h.flags({ live: false })
    expect(h.view('t').revealed).toBe(true)
  })

  it('keeps an already revealed step on screen when an earlier step is inserted', () => {
    const h = harness()
    h.set([step('c', 'content', true, false)])
    h.set([step('r', 'reasoning', true, false), step('c', 'content', true, false)])
    expect(h.view('r').revealed).toBe(true)
    expect(h.view('c').revealed).toBe(true)
  })

  it('shows new rows that land after the run immediately (reconciliation)', () => {
    const h = harness(IDLE)
    h.set([step('c2', 'content', true, true)])
    expect(h.view('c2')).toMatchObject({ revealed: true, done: true, fastForward: false })
  })

  it('schedules the next wake-up at the earliest pending done time', () => {
    const h = harness()
    h.set([step('r', 'reasoning', true, false), step('c', 'content', true, false)])
    h.set([step('r', 'reasoning', true, true), step('c', 'content', true, false)])
    expect(h.last.nextAt).toBe(1000 + FINISH.reasoning)
    expect(h.last.pending).toBe(true)
  })

  it('reuses unchanged view objects across evaluations', () => {
    const h = harness()
    h.set([step('t', 'tools', true, false)])
    const before = h.view('t')
    h.set([step('t', 'tools', true, false)])
    expect(h.view('t')).toBe(before)
  })

  it('treats a stale unsettled row outside a run as final, never pending', () => {
    // e.g. a tool left "running" in history by a crashed run.
    const h = harness(IDLE)
    h.set([step('t', 'tools', true, false)])
    expect(h.view('t')).toMatchObject({ revealed: true, ended: true, done: true })
    expect(h.last.pending).toBe(false)
    // A new run behind it is not blocked.
    h.flags({ live: true })
    h.set([step('t', 'tools', true, false), step('c', 'content', true, false)])
    expect(h.view('c').revealed).toBe(true)
  })

  it('keeps a done step done when its data reopens (late data updates in place)', () => {
    const h = harness()
    h.set([step('c1', 'content', true, true), step('t', 'tools', true, false)])
    h.tick(APPEAR)
    expect(h.view('c1').done).toBe(true)
    // The body reopens (ensureBody) while the tool is running.
    h.set([step('c1', 'content', true, false), step('t', 'tools', true, false)])
    expect(h.view('c1').done).toBe(true)
    expect(h.view('t').revealed).toBe(true)
  })

  it('forgets steps that leave the list', () => {
    const h = harness()
    h.set([step('a', 'content', true, false)])
    h.set([])
    // Seen again after leaving: a fresh live step, revealed (nothing before it).
    h.set([step('a', 'content', true, false)])
    expect(h.view('a')).toMatchObject({ revealed: true, ended: false })
  })

  describe('hold (round replay backlog)', () => {
    it('keeps steps first seen during a hold off screen, without touching earlier ones', () => {
      const h = harness()
      h.set([step('u', 'content', true, true, true), step('c0', 'content', true, false)])
      h.flags({ hold: true })
      h.set([
        step('u', 'content', true, true, true),
        step('c0', 'content', true, true),
        step('r', 'reasoning', true, true),
        step('t', 'tools', true, true),
        step('x', 'content', true, true, true),
      ])
      for (const key of ['r', 't', 'x']) {
        expect(h.view(key)).toMatchObject({ revealed: false, done: false })
      }
      // Held steps are not on screen: they neither cut c0 short nor force it.
      expect(h.view('c0')).toMatchObject({ revealed: true, ended: false })
      expect(h.view('u').revealed).toBe(true)
      expect(h.last.pending).toBe(true)
    })

    it('a step listed when the hold begins is never held, even one still waiting for data', () => {
      const h = harness()
      h.set([step('p', 'content', false, false)])
      h.flags({ hold: true })
      h.set([step('p', 'content', true, false), step('n', 'tools', true, false)])
      expect(h.view('p').revealed).toBe(true)
      expect(h.view('n').revealed).toBe(false)
      h.flags({ hold: false })
      expect(h.view('n').revealed).toBe(true)
    })

    it('shows the whole backlog at once on release; the open tail keeps streaming', () => {
      const h = harness()
      h.flags({ hold: true })
      const backlog = [
        step('u', 'content', true, true, true),
        step('r', 'reasoning', true, true),
        step('t', 'tools', true, true),
        step('c', 'content', true, false),
      ]
      h.set(backlog)
      h.flags({ hold: false })
      expect(h.view('u')).toMatchObject({ revealed: true })
      for (const key of ['r', 't']) {
        expect(h.view(key)).toMatchObject({ revealed: true, ended: true, done: true })
      }
      expect(h.view('c')).toMatchObject({ revealed: true, ended: false, done: false })
      expect(h.last.nextAt).toBeUndefined()
      const batch = h.last.batch
      expect([...batch]).toEqual(['u', 'r', 't', 'c'])
      // Live again from here: the next step queues behind the open tail.
      h.set([...backlog, step('t2', 'tools', true, false)])
      expect(h.view('c')).toMatchObject({ ended: false })
      expect(h.view('t2')).toMatchObject({ revealed: false })
      h.set([
        ...backlog.slice(0, 3),
        step('c', 'content', true, true),
        step('t2', 'tools', true, false),
      ])
      expect(h.view('c')).toMatchObject({ ended: true, fastForward: true })
      // Its appear slot (released together with the batch) outlasts the finish.
      h.tick(APPEAR - 1)
      expect(h.view('t2').revealed).toBe(false)
      h.tick(1)
      expect(h.view('t2').revealed).toBe(true)
      // It stays the latest batch, unchanged, until another one shows.
      expect(h.last.batch).toBe(batch)
    })

    it('leaves a running tool of the batch open until its successor arrives', () => {
      const h = harness()
      h.flags({ hold: true })
      h.set([step('t', 'tools', true, false)])
      h.flags({ hold: false })
      expect(h.view('t')).toMatchObject({ revealed: true, ended: false })
      h.set([step('t', 'tools', true, true)])
      expect(h.view('t').ended).toBe(false)
      h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
      expect(h.view('t')).toMatchObject({ ended: true, fastForward: true })
    })

    it('releases a waiting placeholder as an on-screen waiting step', () => {
      const h = harness()
      h.flags({ hold: true })
      h.set([step('p', 'content', false, false)])
      expect(h.view('p').revealed).toBe(false)
      h.flags({ hold: false })
      expect(h.view('p')).toMatchObject({ revealed: true, done: false })
      h.set([step('p', 'content', true, false)])
      expect(h.view('p')).toMatchObject({ revealed: true, ended: false })
    })

    it('a pre-existing open tail is cut short on release when the batch follows it', () => {
      const h = harness()
      h.set([step('c0', 'content', true, true)])
      expect(h.view('c0').ended).toBe(false)
      h.flags({ hold: true })
      h.set([step('c0', 'content', true, true), step('t', 'tools', true, true)])
      expect(h.view('c0').ended).toBe(false)
      h.flags({ hold: false })
      expect(h.view('c0')).toMatchObject({ ended: true, fastForward: true })
      expect(h.view('t')).toMatchObject({ revealed: true })
    })

    it('a snap shows held steps at once', () => {
      const h = harness()
      h.flags({ hold: true })
      h.set([step('t', 'tools', true, false)])
      h.flags({ live: false, snap: true })
      expect(h.view('t')).toMatchObject({ revealed: true, ended: true, done: true })
      expect(h.last.pending).toBe(false)
    })
  })

  describe('paused (the stall dots hold the display)', () => {
    it('keeps every view as it is and lets a new step wait', () => {
      const h = harness()
      h.set([step('t', 'tools', true, false)])
      h.flags({ paused: true })
      h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
      h.tick(2000)
      expect(h.view('t')).toMatchObject({ revealed: true, ended: false })
      expect(h.view('c').revealed).toBe(false)
      expect(h.last.pending).toBe(true)
      expect(h.last.nextAt).toBeUndefined()
    })

    it('goes on in order once resumed, not as one batch', () => {
      const h = harness()
      h.set([step('t', 'tools', true, false)])
      h.flags({ paused: true })
      h.set([step('t', 'tools', true, true), step('c', 'content', true, false)])
      h.flags({ paused: false })
      // The tool finishes first (fast-forwarded: its successor has data), then the body.
      expect(h.view('t')).toMatchObject({ ended: true, fastForward: true })
      expect(h.view('c').revealed).toBe(false)
      h.tick(FINISH.tools)
      expect(h.view('c').revealed).toBe(true)
      expect(h.last.batch.size).toBe(0)
    })

    it('does not hold a step the display shows at once', () => {
      const h = harness()
      h.set([step('t', 'tools', true, false)])
      h.flags({ paused: true })
      h.set([step('t', 'tools', true, false), step('u', 'content', true, true, true)])
      expect(h.view('u').revealed).toBe(true)
    })
  })
})
