import { computed, onMounted, watch, type Ref } from 'vue'
import { useCapabilitiesStore } from '@/shared/stores/capabilitiesStore'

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

  // Both start hidden before load so desktop never flashes unavailable nav items.
  const showCloudSpace = computed(() => capabilitiesStore.cloudSpace)
  const showContainers = computed(() => capabilitiesStore.sandboxes.length > 0)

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

  onMounted(() => {
    void capabilitiesStore.load()
  })

  return {
    showCloudSpace,
    showContainers,
    resolveView,
  }
}
