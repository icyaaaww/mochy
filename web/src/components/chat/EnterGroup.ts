import {
  createVNode,
  defineComponent,
  Fragment,
  getCurrentInstance,
  getTransitionRawChildren,
  resolveTransitionHooks,
  setTransitionHooks,
  Text,
  toRaw,
  useTransitionState,
  type PropType,
} from 'vue'

/**
 * A drop-in replacement for <TransitionGroup :css="false"> that handles only
 * enter/leave transitions — no move detection.
 *
 * Vue's TransitionGroup registers an onUpdated hook that reads offsetLeft/offsetTop
 * and calls hasCSSTransform() (getComputedStyle) on every patch, even when :css="false"
 * is set. In the virtual chat list this fires ~60×/s during streaming and on every
 * scroll virtualRows recalculation, forcing synchronous layout on every frame.
 *
 * EnterGroup omits the onUpdated hook entirely. It calls resolveTransitionHooks /
 * setTransitionHooks for enter/leave in the same way TransitionGroup does, so the
 * JS enter/leave animations work identically. Move transitions (.v-move) are dropped;
 * ChatCard has no .v-move CSS so the visible behavior is unchanged.
 */
export const EnterGroup = defineComponent({
  name: 'EnterGroup',
  props: {
    tag: { type: String, default: undefined },
    css: { type: Boolean, default: true },
    name: { type: String, default: undefined },
    onBeforeEnter: { type: Function as PropType<(el: Element) => void>, default: undefined },
    onEnter: {
      type: Function as PropType<(el: Element, done: () => void) => void>,
      default: undefined,
    },
    onAfterEnter: { type: Function as PropType<(el: Element) => void>, default: undefined },
    onEnterCancelled: { type: Function as PropType<(el: Element) => void>, default: undefined },
    onBeforeLeave: { type: Function as PropType<(el: Element) => void>, default: undefined },
    onLeave: {
      type: Function as PropType<(el: Element, done: () => void) => void>,
      default: undefined,
    },
    onAfterLeave: { type: Function as PropType<(el: Element) => void>, default: undefined },
    onLeaveCancelled: { type: Function as PropType<(el: Element) => void>, default: undefined },
  },
  setup(props, { slots }) {
    const instance = getCurrentInstance()
    if (!instance) throw new Error('[EnterGroup] must be used inside a component setup()')
    const state = useTransitionState()

    return () => {
      const rawProps = toRaw(props)
      const tag = rawProps.tag ?? Fragment

      // Build BaseTransitionProps for resolveTransitionHooks. When css:false the
      // resolver skips all class manipulation and only wires up the JS hooks.
      const transitionProps = {
        css: rawProps.css,
        onBeforeEnter: rawProps.onBeforeEnter,
        onEnter: rawProps.onEnter,
        onAfterEnter: rawProps.onAfterEnter,
        onEnterCancelled: rawProps.onEnterCancelled,
        onBeforeLeave: rawProps.onBeforeLeave,
        onLeave: rawProps.onLeave,
        onAfterLeave: rawProps.onAfterLeave,
        onLeaveCancelled: rawProps.onLeaveCancelled,
      }

      const children = slots.default ? getTransitionRawChildren(slots.default()) : []
      for (const child of children) {
        if (child.key != null) {
          setTransitionHooks(child, resolveTransitionHooks(child, transitionProps, state, instance))
        } else if (import.meta.env.DEV && child.type !== Text) {
          console.warn('[EnterGroup] children must be keyed.')
        }
      }

      return createVNode(tag, null, children)
    }
  },
})
