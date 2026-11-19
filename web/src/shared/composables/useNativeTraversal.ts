import { readonly, ref, type Ref } from 'vue'
import { useRouter, type Router } from 'vue-router'

// A history traversal the app did not start — iOS/Android edge-swipe, browser
// back/forward — arrives after the OS has already animated a page snapshot. The
// real DOM must then land on its end state instead of replaying our transitions.
// Every in-app back goes through backInApp, so any other pop is native.
interface TraversalState {
  native: Ref<boolean>
  appBackPending: boolean
  nativePop: boolean
}

const states = new WeakMap<Router, TraversalState>()

const afterPaint = (fn: () => void) => requestAnimationFrame(() => requestAnimationFrame(fn))

// Registered once per router: whether a pop was ours is a property of the history.
const stateOf = (router: Router) => {
  const existing = states.get(router)
  if (existing) return existing
  const state: TraversalState = { native: ref(false), appBackPending: false, nativePop: false }
  router.options.history.listen(() => {
    state.nativePop = !state.appBackPending
    state.appBackPending = false
  })
  router.beforeEach(() => {
    state.native.value = state.nativePop
    state.nativePop = false
  })
  // Only that navigation's first paint skips motion; later interactions animate.
  router.afterEach(() => {
    if (state.native.value) afterPaint(() => (state.native.value = false))
  })
  states.set(router, state)
  return state
}

export const backInApp = (router: Router) => {
  stateOf(router).appBackPending = true
  router.back()
}

export const useNativeTraversal = () => readonly(stateOf(useRouter()).native)
