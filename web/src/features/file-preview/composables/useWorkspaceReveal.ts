import { onScopeDispose } from 'vue'
import { springDriver } from '@/shared/motion/springAnimate'

/**
 * How far the desktop workspace pane (file preview, terminal) is in: 0 out, 1 in, as
 * `--workspace-reveal` on the layout root. The pane's slide and fade, the chat's
 * yielding padding and the resize handle all read it, so they start on one frame and
 * move on one layout spring; a new target mid-way carries on from where it is, at its
 * speed. The pane's width is not part of it: a resize moves pane and chat together.
 * `onHidden` runs once the pane is all the way out.
 */
export function useWorkspaceReveal(onHidden: () => void) {
  let root: HTMLElement | null = null
  let shown = 0
  let target = 0
  const write = (value: number) => {
    shown = value
    root?.style.setProperty('--workspace-reveal', String(value))
  }
  // The spring drives 0→1. springDriver computes tolerance as min(0.001, 0.25/span);
  // for span=1 that gives 0.001, tight enough to land exactly and call onRest.
  const driver = springDriver(({ reveal }) => write(reveal ?? 0), {
    motion: 'layout',
    from: { reveal: 0 },
    onRest: () => {
      if (target === 0) onHidden()
    },
  })
  onScopeDispose(() => driver.stop())

  return {
    setRoot(element: HTMLElement | null) {
      root = element
      write(shown)
    },
    /** Head in or out; `instant` lands there now (mobile, reduced motion). */
    reveal(open: boolean, instant: boolean) {
      target = open ? 1 : 0
      if (instant) driver.stop()
      driver.to({ reveal: target }, instant ? { reveal: target } : undefined)
    },
  }
}
