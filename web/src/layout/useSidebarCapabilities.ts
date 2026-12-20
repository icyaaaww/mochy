import { computed, onMounted, watch, type Ref } from 'vue'
import { useCapabilitiesStore } from '@/shared/stores/capabilitiesStore'
import { useEventListener } from '@/shared/composables/useEventListener'

export type SidebarView = 'conversations' | 'cloud-space' | 'containers'

/**
 * Gates optional sidebar destinations (Cloud Space and Containers) on deployment
 * capabilities, falling back to conversations whenever the active view becomes
 * unavailable.
 */
export function useSidebarCapabilities(
  sidebarView: Ref<SidebarView>,
  setSidebarView: (view: SidebarView) => void
) {
  const capabilitiesStore = useCapabilitiesStore()

  // Both start from what this origin answered last; hidden on a first visit so
  // desktop never flashes unavailable nav items.
  const showCloudSpace = computed(() => capabilitiesStore.cloudSpace)
  const showContainers = computed(
    () => capabilitiesStore.sandboxes.length > 0 || capabilitiesStore.machinesEnabled
  )

  const resolveView = (view: SidebarView): SidebarView => {
    if (view === 'cloud-space' && !showCloudSpace.value) return 'conversations'
    if (view === 'containers' && !showContainers.value) return 'conversations'
    return view
  }

  watch(
    [sidebarView, showCloudSpace, showContainers],
    ([view]) => {
      if (resolveView(view) !== view) setSidebarView('conversations')
    },
    { immediate: true }
  )

  // A load that failed (an offline boot, a server restart) runs again once the
  // window is back in front, becomes visible, or comes online; once loaded,
  // load() returns at once.
  const load = () => void capabilitiesStore.load()
  onMounted(load)
  useEventListener(window, 'focus', load)
  useEventListener(window, 'online', load)
  useEventListener(
    () => document,
    'visibilitychange',
    () => {
      if (document.visibilityState === 'visible') load()
    }
  )

  return {
    showCloudSpace,
    showContainers,
    showEnvironments: showContainers,
    resolveView,
  }
}
