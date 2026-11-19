import { getCurrentInstance, inject, provide, ref, type InjectionKey, type Ref } from 'vue'

// The message list is virtualized: a row scrolled far away unmounts and mounts again
// when it returns. State a reader set by hand (a fold they opened) lives here,
// keyed by the row's stable render key, so the remounted row shows it unchanged.
type Store = Map<string, Ref<unknown>>

const storeKey: InjectionKey<Store> = Symbol('retainedStateStore')
const scopeKey: InjectionKey<string> = Symbol('retainedStateScope')
// inject() only sees ancestors' provides, so a component's own scope is kept here too.
const ownScopes = new WeakMap<object, string>()

function currentScope(): string | null {
  const instance = getCurrentInstance()
  return (instance && ownScopes.get(instance)) ?? inject(scopeKey, null)
}

function provideScope(scope: string) {
  provide(scopeKey, scope)
  const instance = getCurrentInstance()
  if (instance) ownScopes.set(instance, scope)
}

/** One store per chat card; cleared when the card shows another conversation. */
export function provideRetainedStateStore(): Store {
  const store: Store = new Map()
  provide(storeKey, store)
  return store
}

/** A list row opens the scope its parts are kept under, by its stable render key. */
export function provideRetainedRow(key: string) {
  provideScope(`row:${key}/`)
}

/**
 * Nest the parts of a row (one tool call inside it) under a stable key. Outside a
 * row (the share export, other surfaces) there is nothing to nest under: their
 * state stays local, as before virtualization.
 */
export function provideRetainedScope(key: string) {
  const parent = currentScope()
  if (parent !== null) provideScope(`${parent}${key}/`)
}

/**
 * A ref that outlives a remount of its row. Outside a
 * store or scope (tests, other surfaces) it is an ordinary local ref.
 */
export function useRetainedRef<T>(name: string, initial: () => T): Ref<T> {
  const store = inject(storeKey, null)
  const scope = currentScope()
  if (!store || scope === null) return ref(initial()) as Ref<T>
  const key = scope + name
  const existing = store.get(key) as Ref<T> | undefined
  if (existing) return existing
  const created = ref(initial()) as Ref<T>
  store.set(key, created)
  return created
}

/** Reset the ref kept under `name` in every row but `skipRows` (by render key). */
export function resetRetained(
  store: Store,
  name: string,
  value: unknown,
  skipRows: ReadonlySet<string>
) {
  for (const [key, kept] of store) {
    const row = key.slice('row:'.length, key.indexOf('/'))
    if (key.endsWith(`/${name}`) && !skipRows.has(row)) kept.value = value
  }
}
