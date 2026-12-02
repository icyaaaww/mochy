import { markRaw, shallowRef, type Component, type ShallowRef } from 'vue'

export interface LazyComponent<T extends Component> {
  /** The component once it has loaded; null before. */
  component: ShallowRef<T | null>
  /** Loads it, once; a failed load is tried again on the next call. */
  load: () => Promise<T>
}

/**
 * A component that loads on its first use instead of with the app. Its host shows it only
 * after `load()` resolves, so it mounts in a single render, inside the host's enter
 * transition, exactly as it does on every later opening.
 */
export function lazyComponent<T extends Component>(
  importer: () => Promise<{ default: T }>
): LazyComponent<T> {
  // shallowRef cannot unwrap a generic component type, so the type is given here.
  const component = shallowRef(null) as ShallowRef<T | null>
  let pending: Promise<T> | null = null
  const load = (): Promise<T> => {
    if (component.value) return Promise.resolve(component.value)
    pending ??= importer().then(
      (module) => (component.value = markRaw(module.default)),
      (error: unknown) => {
        pending = null
        throw error
      }
    )
    return pending
  }
  return { component, load }
}
