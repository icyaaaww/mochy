import { useContainerInspectorStore } from '../stores/containerInspectorStore'
import { fetchContainerFiles, fetchContainers } from '../api/containerApi'

export function useContainerInspector() {
  const store = useContainerInspectorStore()

  const loadContainers = async () => {
    store.isLoading = true
    try {
      store.containers = await fetchContainers()
    } catch (e) {
      console.error('Failed to load containers:', e)
    } finally {
      store.isLoading = false
    }
  }

  const toggleExpand = (id: string) => {
    store.expandedId = store.expandedId === id ? null : id
  }

  const loadFiles = async (containerId: string, path = '/', append = false) => {
    if (store.isFilesLoading) return
    store.isFilesLoading = true
    store.filesError = ''
    try {
      const response = await fetchContainerFiles(
        containerId,
        path,
        100,
        append ? store.nextCursor || undefined : undefined
      )
      store.selectedContainerId = containerId
      store.currentPath = response.current_path
      store.parentPath = response.parent_path
      store.entries = append ? [...store.entries, ...response.entries] : response.entries
      store.nextCursor = response.next_cursor
      store.directoryTruncated = response.truncated
    } catch (error) {
      store.filesError = error instanceof Error ? error.message : 'Failed to load files.'
    } finally {
      store.isFilesLoading = false
    }
  }

  const openContainer = (containerId: string) => loadFiles(containerId, '/')
  const navigateToPath = (path: string) => {
    if (!store.selectedContainerId) return Promise.resolve()
    return loadFiles(store.selectedContainerId, path)
  }
  const loadMoreFiles = () => {
    if (!store.selectedContainerId || !store.nextCursor) return Promise.resolve()
    return loadFiles(store.selectedContainerId, store.currentPath, true)
  }
  const closeFiles = () => {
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
