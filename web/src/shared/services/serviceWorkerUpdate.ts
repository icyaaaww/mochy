import { watch } from 'vue'

// Keep a requested update pending until both chat and executor work are idle.
export function reloadWhenIdle(isBusy: () => boolean, reload: () => void) {
  if (!isBusy()) {
    reload()
    return
  }
  const stop = watch(isBusy, (busy) => {
    if (!busy) {
      stop()
      reload()
    }
  })
}
