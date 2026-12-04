// Lightweight account-reset signal in shared/ so auth can notify other
// feature stores (such as agentStore) without introducing cross-feature imports.
const listeners = new Set<() => void>()

export const onAccountReset = (listener: () => void): (() => void) => {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export const notifyAccountReset = (): void => {
  for (const listener of listeners) {
    listener()
  }
}
