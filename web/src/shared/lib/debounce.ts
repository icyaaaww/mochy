export interface DebouncedFn<Args extends unknown[]> {
  (...args: Args): void
  // Drop any pending invocation. Call on scope dispose so a queued write can't fire
  // after teardown (e.g. after logout cleared the storage the write targets).
  cancel(): void
}

export function debounce<Args extends unknown[]>(
  fn: (...args: Args) => void,
  ms: number
): DebouncedFn<Args> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const debounced = (...args: Args) => {
    if (timer !== undefined) clearTimeout(timer)
    timer = setTimeout(() => {
      timer = undefined
      fn(...args)
    }, ms)
  }
  debounced.cancel = () => {
    if (timer !== undefined) {
      clearTimeout(timer)
      timer = undefined
    }
  }
  return debounced
}
