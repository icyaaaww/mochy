import type { DisplayStep, DisplayStepKind } from '@/features/chat/utils/displaySteps'

/**
 * Display sequencer core (docs/design/stream-display-sequencing.md). Keeps each
 * step's reveal/finish/done times; `advance` is re-run on every data change and
 * at `nextAt`, and is idempotent for unchanged input.
 *
 * A step is revealed once every earlier step is done. It ends (jumps to its
 * completed state) once its data is final AND either a later step already has
 * data (fast-forward) or the run is no longer live (natural end). It is done —
 * releasing the next step — after its appear and finish motions have played; a
 * step already final with a successor when its turn comes plays none, so the
 * steps behind it reveal with it.
 *
 * While `hold` is set (a round replay's backlog is still arriving), steps not
 * listed when it began are held off screen. Releasing the hold shows them at once in their latest
 * state; the queue resumes from there.
 *
 * Steps a release reveals together are one batch (`SequenceResult.batch`). Steps
 * that reveal together live, behind one that came up already final, are no batch:
 * each opens its own row as it would one by one.
 */
export interface StepView {
  /** Allowed on screen. */
  revealed: boolean
  /** Reached its completed state (tools collapse, reasoning folds). */
  ended: boolean
  /** Ended because a successor arrived: show the rest at once, not typed. */
  fastForward: boolean
  /** Released the next step. */
  done: boolean
}

export interface SequenceTiming {
  /** Appear motion of a newly revealed step. */
  appearMs: number
  /** Finish motion per kind when fast-forwarded. */
  finishMs: Record<DisplayStepKind, number>
}

export interface SequenceFlags {
  /** A run is streaming into this list. */
  live: boolean
  /** Steps first seen now are history: show them as they are, never queue. */
  baseline: boolean
  /** Stopped / failed: everything jumps to its latest state. */
  snap: boolean
  /**
   * A round replay's backlog is arriving: the keys listed when it began. Every
   * other step waits for its end.
   */
  hold: ReadonlySet<string> | null
  /**
   * The stall dots are on screen: every step keeps the view it has, a step not
   * on screen yet waits. On resume the queue goes on from there, in order. Never
   * set together with `snap` (useDisplaySequence lets a snap win).
   */
  paused: boolean
  /**
   * Text steps whose bubble still has text it has not shown (typed, and reached by its
   * caret). Given, the page types as one stream: a text step its successor cuts off
   * types the rest out first (up to TEXT_DRAIN_MS) instead of skipping to its
   * end, and reasoning hands over the moment it is typed out, folding on its own after.
   */
  typing?: ReadonlySet<string>
}

/**
 * How long a text step a successor cuts off may keep typing: the typewriter shows any
 * text within 800ms of its arrival. Past this (frames stalled), the rest shows at once.
 */
export const TEXT_DRAIN_MS = 1000

export interface SequenceResult {
  views: Map<string, StepView>
  /** Earliest future time a view changes on its own. */
  nextAt: number | undefined
  /** Something is still hidden or finishing. */
  pending: boolean
  /** The latest steps a release revealed as one batch; the same set until another shows. */
  batch: ReadonlySet<string>
}

interface StepState {
  revealAt?: number
  finishAt?: number
  doneAt?: number
  /** When reasoning first saw its successor while it could still be typing. */
  cutAt?: number
  fastForward: boolean
  /** Not listed when the hold began: off screen until it is released. */
  held?: boolean
}

export const REVEALED_VIEW: StepView = Object.freeze({
  revealed: true,
  ended: false,
  fastForward: false,
  done: true,
})

const HELD_VIEW: StepView = Object.freeze({
  revealed: false,
  ended: false,
  fastForward: false,
  done: false,
})

const sameView = (a: StepView, b: StepView) =>
  a.revealed === b.revealed &&
  a.ended === b.ended &&
  a.fastForward === b.fastForward &&
  a.done === b.done

/** Show a step as it is now: revealed and, if it may end, ended and done. */
function jumpToLatest(state: StepState, now: number, end: boolean, hasData: boolean) {
  state.revealAt ??= now
  if (!end) return
  state.finishAt ??= now
  if (state.doneAt === undefined || state.doneAt > now) state.doneAt = now
  if (hasData) state.fastForward = true
}

export function createDisplaySequencer(timing: () => SequenceTiming) {
  const states = new Map<string, StepState>()
  let views = new Map<string, StepView>()
  let batch: ReadonlySet<string> = new Set()

  const advance = (steps: readonly DisplayStep[], now: number, flags: SequenceFlags) => {
    const { appearMs, finishMs } = timing()
    const nextViews = new Map<string, StepView>()
    const present = new Set<string>()
    let nextAt: number | undefined
    let pending = false
    let prevDone = true
    // Steps this pass reveals, and whether a release revealed one of them.
    const entering: string[] = []
    let releasing = false
    // A snap shows everything, held or not.
    const holding = !!flags.hold && !flags.snap
    const isHeld = (step: DisplayStep) => {
      const state = states.get(step.key)
      return state ? !!state.held : holding && !flags.hold?.has(step.key)
    }
    // Index of the last step with data, for "a later step already has data".
    // Held steps are not on screen yet, so they neither cut nor force anything.
    let lastData = -1
    let lastExempt = -1
    steps.forEach((step, index) => {
      if (holding && isHeld(step)) return
      if (step.hasData) lastData = index
      if (step.exempt) lastExempt = index
    })

    steps.forEach((step, index) => {
      present.add(step.key)
      let state = states.get(step.key)
      if (flags.paused && !step.exempt) {
        const previous = views.get(step.key) ?? HELD_VIEW
        if (!previous.done) pending = true
        prevDone = prevDone && previous.done
        nextViews.set(step.key, previous)
        return
      }
      if (holding && isHeld(step)) {
        if (!state) states.set(step.key, { fastForward: false, held: true })
        pending = true
        prevDone = false
        const previous = views.get(step.key)
        nextViews.set(step.key, previous === HELD_VIEW ? previous : HELD_VIEW)
        return
      }
      // A released step is new to the screen: it shows as it is now.
      const released = state?.held === true
      if (released) {
        states.delete(step.key)
        state = undefined
      }
      // A step revealed this pass enters with the batch; a released one makes one.
      // A released step still queued behind an open one is not of the release.
      const admit = () => {
        if (!flags.baseline && !views.get(step.key)?.revealed) entering.push(step.key)
        if (released) releasing = true
      }

      if (step.exempt) {
        admit()
        if (!state) states.set(step.key, { fastForward: false })
        nextViews.set(step.key, REVEALED_VIEW)
        return
      }
      // Outside a run nothing more arrives: a stale "running" row is as final as it gets.
      const settled = step.settled || !flags.live
      const successor = lastData > index
      // Baseline skips the queue, not the end rule: a finished live tail stays
      // open until its successor arrives, exactly as if it had streamed in.
      if (!state && (released || step.hasData) && (released || flags.baseline || !flags.live)) {
        state = { fastForward: false }
        if (step.hasData) {
          state.revealAt = now
          state.doneAt = now
          if (settled && (successor || !flags.live)) state.finishAt = now
        }
        states.set(step.key, state)
      }
      if (!state && (step.hasData || flags.live)) {
        state = { fastForward: false }
        states.set(step.key, state)
      }

      if (state) {
        // An exempt row shows at once; what precedes it jumps to its latest
        // state so it never lands above rows still queued.
        if (flags.snap || (index < lastExempt && step.hasData)) {
          jumpToLatest(state, now, flags.snap || settled, step.hasData)
        }
        const revealing = state.revealAt === undefined && prevDone && step.hasData
        if (revealing) state.revealAt = now
        // A text step a successor cuts off types out what it has: the reader sees how it
        // ends, and the next step goes on from there. Its bubble reports it a pass later
        // than the data changes, so the cut is decided on the next pass. A reply final
        // on arrival (behind the reasoning it follows) types on too.
        let drain = false
        if (
          flags.typing &&
          step.kind !== 'tools' &&
          successor &&
          (!revealing || step.kind === 'content') &&
          state.revealAt !== undefined &&
          settled &&
          state.finishAt === undefined
        ) {
          state.cutAt ??= now
          const waited = now - state.cutAt
          drain = waited === 0 || (flags.typing.has(step.key) && waited < TEXT_DRAIN_MS)
          if (drain) {
            const wake = waited === 0 ? now + 1 : state.cutAt + TEXT_DRAIN_MS
            nextAt = nextAt === undefined ? wake : Math.min(nextAt, wake)
          }
        }
        if (state.revealAt !== undefined && settled && state.finishAt === undefined && !drain) {
          if (successor || !flags.live) {
            state.finishAt = now
            // Cut off, but typed out to its end: it ends as it would at a natural end.
            const typedOut = state.cutAt !== undefined && !flags.typing?.has(step.key)
            state.fastForward = successor && !typedOut
            if (revealing && successor) {
              // Final on arrival: shown completed, it holds no slot of its own.
              state.doneAt = now
            } else if (flags.typing && step.kind === 'reasoning' && successor) {
              // One stream: the next step goes on the moment reasoning is typed out; it
              // folds on its own a beat later (MessageBubble).
              state.doneAt = Math.max(state.revealAt + appearMs, now)
            } else {
              state.doneAt = successor
                ? Math.max(state.revealAt + appearMs, now + finishMs[step.kind])
                : Math.max(state.revealAt + appearMs, now)
            }
          }
        } else if (
          state.finishAt !== undefined &&
          successor &&
          !state.fastForward &&
          state.cutAt === undefined
        ) {
          // A late successor still cuts a natural end's tail short.
          state.fastForward = true
        }
      }

      const revealed = state?.revealAt !== undefined || (!step.hasData && prevDone)
      if (revealed) admit()
      // Done is sticky: data arriving after it updates in place. A step still
      // waiting for its first data only holds the queue during a run.
      const done =
        flags.snap ||
        (step.hasData
          ? state?.finishAt !== undefined && state.doneAt !== undefined && state.doneAt <= now
          : !flags.live)
      const view: StepView = {
        revealed,
        ended: state?.finishAt !== undefined,
        fastForward: !!state?.fastForward,
        done,
      }
      if (state?.doneAt !== undefined && state.doneAt > now) {
        nextAt = nextAt === undefined ? state.doneAt : Math.min(nextAt, state.doneAt)
      }
      if (!done) pending = true
      prevDone = prevDone && done
      const previous = views.get(step.key)
      nextViews.set(step.key, previous && sameView(previous, view) ? previous : view)
    })

    for (const key of states.keys()) if (!present.has(key)) states.delete(key)
    views = nextViews
    if (releasing && !flags.snap) batch = new Set(entering)
    return { views, nextAt, pending, batch } satisfies SequenceResult
  }

  return { advance }
}
