import { ref, computed } from 'vue'
import { defineStore } from 'pinia'
import type { CloudFile } from '../types'

export const useCloudSpaceStore = defineStore('cloudSpace', () => {
  const files = ref<CloudFile[]>([])
  const isLoading = ref(false)
  const searchQuery = ref('')
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(20)
  const currentPath = ref('')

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

  const navigateTo = (path: string) => {
    currentPath.value = path
    page.value = 1
    searchQuery.value = ''
  }

  const navigateUp = () => {
    const parts = currentPath.value.split('/').filter(Boolean)
    parts.pop()
    navigateTo(parts.join('/'))
  }

  return {
    files,
    isLoading,
    searchQuery,
    total,
    page,
    pageSize,
    totalPages,
    currentPath,
    breadcrumbs,
    setFiles,
    setTotal,
    setLoading,
    navigateTo,
    navigateUp,
  }
})
