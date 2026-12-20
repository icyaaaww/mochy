import { useContainerInspectorStore } from '../stores/containerInspectorStore'
import { fetchContainerFiles } from '../api/containerApi'
import { environmentTargetId, isUserMachine, type ContainerDetail } from '../types'

export function useContainerInspector() {
  const store = useContainerInspectorStore()

  const loadContainers = () => store.loadContainers()

  const toggleExpand = (id: string) => {
    store.expandedId = store.expandedId === id ? null : id
  }

  const loadFiles = async (containerId: string, path = '/', append = false) => {
    if (append && store.isFilesLoading && store.selectedContainerId === containerId) return
    const gen = store.nextFilesRequestGeneration()
    const cursor = append ? store.nextCursor || undefined : undefined
    if (!append) {
      store.selectedContainerId = containerId
      store.currentPath = path
      store.parentPath = '/'
      store.entries = []
      store.nextCursor = ''
      store.directoryTruncated = false
    }
    store.isFilesLoading = true
    store.filesError = ''
    try {
      const response = await fetchContainerFiles(containerId, path, 100, cursor)
      if (!store.isFilesRequestCurrent(gen) || store.selectedContainerId !== containerId) return
      store.currentPath = response.current_path
      store.parentPath = response.parent_path
      store.entries = append ? [...store.entries, ...response.entries] : response.entries
      store.nextCursor = response.next_cursor
      store.directoryTruncated = response.truncated
    } catch (error) {
      if (!store.isFilesRequestCurrent(gen)) return
      store.filesError = error instanceof Error ? error.message : 'Failed to load files.'
    } finally {
      if (store.isFilesRequestCurrent(gen)) {
        store.isFilesLoading = false
      }
    }
  }

  /**
   * Opens the file browser for a sandbox environment. If the environment is stopped,
   * wakes it transparently first so users see a lightweight waking state instead of an error.
   */
  const openContainer = async (containerOrId: ContainerDetail | string) => {
    const env =
      typeof containerOrId === 'string'
        ? store.containers.find((c) => c.id === containerOrId || c.world_id === containerOrId)
        : containerOrId
    if (env && !isUserMachine(env) && env.state !== 'running') {
      const woken = await store.wake(env)
      if (!woken) return
      await loadFiles(environmentTargetId(woken), '/')
      return
    }
    const targetId =
      typeof containerOrId === 'string' ? containerOrId : environmentTargetId(containerOrId)
    await loadFiles(targetId, '/')
  }

  const navigateToPath = (path: string) => {
    if (!store.selectedContainerId) return Promise.resolve()
    return loadFiles(store.selectedContainerId, path)
  }

  const loadMoreFiles = () => {
    if (!store.selectedContainerId || !store.nextCursor) return Promise.resolve()
    return loadFiles(store.selectedContainerId, store.currentPath, true)
  }

  const closeFiles = () => {
    store.nextFilesRequestGeneration()
    store.isFilesLoading = false
    store.selectedContainerId = null
    store.currentPath = '/'
    store.parentPath = '/'
    store.entries = []
    store.nextCursor = ''
    store.directoryTruncated = false
    store.filesError = ''
  }

  return {
    store,
    loadContainers,
    toggleExpand,
    loadFiles,
    openContainer,
    navigateToPath,
    loadMoreFiles,
    closeFiles,
  }
}
