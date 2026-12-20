import { ref, computed } from 'vue'
import { defineStore } from 'pinia'
import type { CloudFile, FileReference } from '../types'

export const useCloudSpaceStore = defineStore('cloudSpace', () => {
  const files = ref<CloudFile[]>([])
  const isLoading = ref(false)
  const loadError = ref('')
  const searchQuery = ref('')
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(20)
  const currentPath = ref('')
  const activeReferences = ref<FileReference[]>([])
  const activeReferenceFileId = ref<string | null>(null)
  const referencesLoading = ref(false)
  let filesGeneration = 0
  let referencesGeneration = 0

  const nextFilesGeneration = () => ++filesGeneration
  const isFilesGenerationCurrent = (gen: number) => gen === filesGeneration
  const nextReferencesGeneration = () => ++referencesGeneration
  const isReferencesGenerationCurrent = (gen: number) => gen === referencesGeneration

  const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))

  const breadcrumbs = computed(() => {
    if (!currentPath.value) return []
    const parts = currentPath.value.split('/').filter(Boolean)
    return parts.map((name, index) => ({
      name,
      path: parts.slice(0, index + 1).join('/'),
    }))
  })

  const setFiles = (newFiles: CloudFile[]) => {
    files.value = newFiles
  }

  const setTotal = (n: number) => {
    total.value = n
  }

  const setLoading = (loading: boolean) => {
    isLoading.value = loading
  }

  const setLoadError = (message: string) => {
    loadError.value = message
  }

  const setReferences = (refs: FileReference[]) => {
    activeReferences.value = refs
  }

  const setReferencesLoading = (loading: boolean) => {
    referencesLoading.value = loading
  }

  const clearReferences = () => {
    nextReferencesGeneration()
    activeReferenceFileId.value = null
    activeReferences.value = []
    referencesLoading.value = false
  }

  const navigateTo = (path: string) => {
    nextFilesGeneration()
    currentPath.value = path
    page.value = 1
    searchQuery.value = ''
    files.value = []
    total.value = 0
    loadError.value = ''
  }

  const navigateUp = () => {
    const parts = currentPath.value.split('/').filter(Boolean)
    parts.pop()
    navigateTo(parts.join('/'))
  }

  return {
    files,
    isLoading,
    loadError,
    searchQuery,
    total,
    page,
    pageSize,
    totalPages,
    currentPath,
    breadcrumbs,
    activeReferences,
    activeReferenceFileId,
    referencesLoading,
    nextFilesGeneration,
    isFilesGenerationCurrent,
    nextReferencesGeneration,
    isReferencesGenerationCurrent,
    setFiles,
    setTotal,
    setLoading,
    setLoadError,
    setReferences,
    setReferencesLoading,
    clearReferences,
    navigateTo,
    navigateUp,
  }
})
