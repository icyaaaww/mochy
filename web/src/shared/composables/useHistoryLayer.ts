import { onUnmounted, watch, type Ref } from 'vue'
import { useRouter } from 'vue-router'
import { backInApp } from './useNativeTraversal'

// An overlay that covers the whole screen without a route of its own: while it is
// open it takes one history entry on top of the current URL, so the OS back gesture /
// back button closes it instead of moving the page beneath. Leaving that entry by any
// navigation calls `close`; the entry is on top for as long as the overlay stays open,
// and closing it in-app gives the entry back.
export const useHistoryLayer = (key: string, open: Readonly<Ref<boolean>>, close: () => void) => {
  const router = useRouter()
  const onLayer = () => router.options.history.state?.[key] === true

  // The entry is on top exactly while the overlay is open.
  const sync = () => {
    if (open.value && !onLayer()) {
      const { path, query, hash } = router.currentRoute.value
      void router.push({ path, query, hash, force: true, state: { [key]: true } })
    } else if (!open.value && onLayer()) {
      backInApp(router)
    }
  }
  watch(open, sync, { immediate: true })

  onUnmounted(
    router.afterEach(() => {
      if (open.value && !onLayer()) close()
      // Closing may leave the overlay open with something else in it.
      sync()
    })
  )
}
