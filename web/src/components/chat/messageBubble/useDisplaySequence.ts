import {
  computed,
  inject,
  onUnmounted,
  provide,
  ref,
  shallowRef,
  toRaw,
  watch,
  type ComputedRef,
  type InjectionKey,
  type Ref,
} from 'vue'
import type { Message } from '@/features/chat'
import { displaySources } from '@/features/chat/groupToolCallMessages'
import { buildDisplayPlan, type DisplayPlan } from '@/features/chat/utils/displaySteps'
import { ENTER_MS, REASONING_COLLAPSE_MS } from '../useFlowEnterMotion'
import { TOOL_DETAILS_DURATION } from '../toolCall/useToolDetailsMotion'
import { STREAM_REVEAL_DURATION } from './useSmoothStreamPresentation'
import {
  createDisplaySequencer,
  REVEALED_VIEW,
  type SequenceResult,
  type StepView,
} from './displaySequencer'

export interface DisplaySequence {
  /** View of a display message's reasoning or body channel. */
  channel: (message: Message, kind: 'reasoning' | 'content') => StepView
  /** View of the step a tool call belongs to. */
  tool: (toolCallId: string) => StepView
  /** A source message has something allowed on screen. */
  visible: (message: Message) => boolean
  /** A source message was first shown by the latest batch (a hold release, or steps already final). */
  batched: (message: Message) => boolean
  /** Tools whose step is on screen and not yet completed. */
  openToolIds: ComputedRef<ReadonlySet<string>>
  /** Something is still hidden or finishing. */
  pending: ComputedRef<boolean>
  /** The stall dots hold the display: bubbles show their message as it was. */
  paused: Readonly<Ref<boolean>>
  /** Stopped or failed: every step jumps to its end, though nothing comes after it. */
  snapping: Readonly<Ref<boolean>>
  /** A bubble's reasoning or reply is (or is no longer) typing out text it has. */
  reportTyping: (message: Message, typing: boolean, kind?: 'reasoning' | 'content') => void
}

const displaySequenceKey: InjectionKey<DisplaySequence> = Symbol('displaySequence')

export interface UseDisplaySequenceOptions {
  messages: Ref<Message[]>
  renderKey: (message: Message) => number | undefined
  live: Ref<boolean>
  /** History hydration or a conversation switch: steps first seen now never queue. */
  baseline: Ref<boolean>
  snap: Ref<boolean>
  /** A round replay's backlog is arriving: steps first seen now wait, then show as one batch. */
  hold: Ref<boolean>
  autoCollapseReasoning: Ref<boolean>
  autoExpandTools: Ref<boolean>
  /** The stall dots are on screen: nothing moves on until they leave. */
  paused: Ref<boolean>
}

/**
 * Orders the chat page's steps (docs/design/stream-display-sequencing.md) and
 * provides each bubble its step views. Re-evaluated on every data change and
 * on a timer at the next point a view changes by itself.
 */
export function provideDisplaySequence(opts: UseDisplaySequenceOptions): DisplaySequence {
  const sequencer = createDisplaySequencer(() => ({
    appearMs: ENTER_MS,
    finishMs: {
      reasoning: opts.autoCollapseReasoning.value ? REASONING_COLLAPSE_MS : STREAM_REVEAL_DURATION,
      content: STREAM_REVEAL_DURATION,
      tools: opts.autoExpandTools.value ? TOOL_DETAILS_DURATION : 0,
    },
  }))
  const clock = ref(0)
  // A snap shows everything, held or paused.
  const paused = computed(() => opts.paused.value && !opts.snap.value)
  const plan = computed<DisplayPlan>(() => buildDisplayPlan(opts.messages.value, opts.renderKey))
  const ownedKeys = (message: Message) => {
    const keys = plan.value.byMessage.get(toRaw(message))
    if (!keys) return []
    return [keys.exempt, keys.reasoning, keys.tools, keys.content].filter(
      (key): key is string => !!key
    )
  }
  // What is listed when a hold begins was on screen before it (or is history being
  // laid out with it); only steps arriving later are held. Taken synchronously, so
  // a step appended in the same tick as the hold is already held.
  const holdSince = shallowRef<ReadonlySet<string> | null>(null)
  watch(
    opts.hold,
    (hold) => {
      holdSince.value = hold ? new Set(plan.value.steps.map((step) => step.key)) : null
    },
    { flush: 'sync', immediate: true }
  )
  // A lazy computed, not a watcher: every reader in the same tick (render, the
  // list's own watchers) sees the view for the current data. Re-running `advance`
  // on unchanged input changes nothing.
  // Text steps whose bubble still has text to show (keys), as the bubbles report them.
  const typing = shallowRef<ReadonlySet<string>>(new Set())
  const result = computed<SequenceResult>(() => {
    void clock.value
    return sequencer.advance(plan.value.steps, Date.now(), {
      live: opts.live.value,
      baseline: opts.baseline.value,
      snap: opts.snap.value,
      hold: holdSince.value,
      paused: paused.value,
      typing: typing.value,
    })
  })
  // The sources the latest batch showed, taken when it shows: messages, not step
  // keys, so a live row joining a batched step afterwards is not part of the batch.
  const batched = computed<{ keys: ReadonlySet<string>; sources: ReadonlySet<Message> }>(
    (previous) => {
      const keys = result.value.batch
      if (previous?.keys === keys) return previous
      const sources = opts.messages.value.filter((message) =>
        ownedKeys(message).some((key) => keys.has(key))
      )
      return { keys, sources: new Set(sources.map(toRaw)) }
    }
  )

  let timer: ReturnType<typeof setTimeout> | undefined
  watch(
    result,
    ({ nextAt }) => {
      if (timer !== undefined) clearTimeout(timer)
      timer = undefined
      if (nextAt === undefined) return
      timer = setTimeout(() => clock.value++, Math.max(0, nextAt - Date.now()) + 1)
    },
    { immediate: true }
  )
  onUnmounted(() => {
    if (timer !== undefined) clearTimeout(timer)
  })

  const viewOf = (key: string | undefined) => (key && result.value.views.get(key)) || REVEALED_VIEW

  const sequence: DisplaySequence = {
    channel: (message, kind) => {
      const sources = displaySources(message)
      const source = kind === 'reasoning' ? sources.reasoning : sources.content
      return viewOf(plan.value.byMessage.get(toRaw(source))?.[kind])
    },
    tool: (toolCallId) => viewOf(plan.value.toolStep.get(toolCallId)),
    visible: (message) => {
      const owned = ownedKeys(message)
      return !owned.length || owned.some((key) => viewOf(key).revealed)
    },
    batched: (message) => batched.value.sources.has(toRaw(message)),
    openToolIds: computed<ReadonlySet<string>>((previous) => {
      const ids = new Set<string>()
      for (const [key, toolIds] of plan.value.stepTools) {
        const view = viewOf(key)
        if (view.revealed && !view.ended) toolIds.forEach((id) => ids.add(id))
      }
      // Every bubble takes this set as a prop: the same members keep the same set,
      // so a text delta does not update them all.
      return previous?.size === ids.size && [...ids].every((id) => previous.has(id))
        ? previous
        : ids
    }),
    pending: computed(() => result.value.pending),
    paused,
    snapping: computed(() => opts.snap.value),
    reportTyping: (message, on, kind = 'reasoning') => {
      const sources = displaySources(message)
      const key = plan.value.byMessage.get(
        toRaw(kind === 'reasoning' ? sources.reasoning : sources.content)
      )?.[kind]
      if (!key || typing.value.has(key) === on) return
      const next = new Set(typing.value)
      if (on) next.add(key)
      else next.delete(key)
      typing.value = next
    },
  }
  provide(displaySequenceKey, sequence)
  return sequence
}

/** Null outside a sequenced chat list: bubbles then show everything as it arrives. */
export function useDisplaySequence(): DisplaySequence | null {
  return inject(displaySequenceKey, null)
}
