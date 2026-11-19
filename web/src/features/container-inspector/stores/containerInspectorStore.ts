import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { ContainerDetail, ContainerFileEntry } from '../types'

export const useContainerInspectorStore = defineStore('containerInspector', () => {
  const containers = ref<ContainerDetail[]>([])
  const isLoading = ref(false)
  const expandedId = ref<string | null>(null)
  const selectedContainerId = ref<string | null>(null)
  const currentPath = ref('/')
  const parentPath = ref('/')
  const entries = ref<ContainerFileEntry[]>([])
  const nextCursor = ref('')
  const directoryTruncated = ref(false)
  const isFilesLoading = ref(false)
  const filesError = ref('')

  return {
    containers,
    isLoading,
    expandedId,
    selectedContainerId,
    currentPath,
    parentPath,
    entries,
    nextCursor,
    directoryTruncated,
    isFilesLoading,
    filesError,
  }
})
