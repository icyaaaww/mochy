import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { useAppendedFade } from './useAppendedFade'
import { STREAM_REVEAL_DURATION } from '../messageBubble/useSmoothStreamPresentation'

// Requirements: text a tool card already shows when it mounts stays as it is; what is
// appended while it is on screen fades in on its own and then joins the rest; text that
// changes other than by growing shows as it is; reduced motion fades nothing.

beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(performance, 'now').mockImplementation(() => Date.now())
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const mount = (initial: string) => {
  const scope = effectScope()
  const text = ref(initial)
  const shown = scope.run(() => useAppendedFade(() => text.value))!
  const all = () => shown.value.base + shown.value.runs.map((run) => run.text).join('')
  return { scope, text, shown, all }
}

it('shows what it mounted with as it is', () => {
  const { scope, shown } = mount('step 1\n')
  expect(shown.value).toEqual({ base: 'step 1\n', runs: [] })
  scope.stop()
})

it('fades each append in on its own, then folds it into the rest', async () => {
  const { scope, text, shown, all } = mount('step 1\n')
  text.value += 'step 2\n'
  await nextTick()
  vi.advanceTimersByTime(60)
  text.value += 'step 3\n'
  await nextTick()
  expect(shown.value.base).toBe('step 1\n')
  expect(shown.value.runs.map((run) => run.text)).toEqual(['step 2\n', 'step 3\n'])
  // Keyed by where each run starts, so a re-render keeps each fade where it is.
  expect(shown.value.runs.map((run) => run.key)).toEqual([7, 14])
  vi.advanceTimersByTime(STREAM_REVEAL_DURATION - 60)
  expect(shown.value.runs.map((run) => run.text)).toEqual(['step 3\n'])
  vi.advanceTimersByTime(60)
  expect(shown.value).toEqual({ base: 'step 1\nstep 2\nstep 3\n', runs: [] })
  expect(all()).toBe(text.value)
  scope.stop()
})

it('shows text that changed other than by growing as it is', async () => {
  const { scope, text, shown } = mount('step 1\n')
  text.value += 'step 2\n'
  await nextTick()
  text.value = 'rewritten'
  await nextTick()
  expect(shown.value).toEqual({ base: 'rewritten', runs: [] })
  scope.stop()
})

it('fades nothing under reduced motion', async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: true }))
  const { scope, text, shown } = mount('a')
  text.value += 'b'
  await nextTick()
  expect(shown.value).toEqual({ base: 'ab', runs: [] })
  vi.unstubAllGlobals()
  scope.stop()
})
