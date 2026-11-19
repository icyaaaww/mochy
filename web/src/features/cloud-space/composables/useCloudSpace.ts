import { useCloudSpaceStore } from '../stores/cloudSpaceStore'
import {
  fetchCloudFiles,
  uploadCloudFile,
  deleteCloudFile,
  getCloudFileDownloadUrl,
  createCloudFolder,
  deleteCloudFolder,
} from '../api/cloudSpaceApi'
import { uploadFileToS3 } from '@/shared/composables/useFileUpload'

export function useCloudSpace() {
  const store = useCloudSpaceStore()

  const loadFiles = async (query?: string) => {
    store.setLoading(true)
    try {
      const offset = (store.page - 1) * store.pageSize
      const res = await fetchCloudFiles(
        query,
        store.pageSize,
        offset,
        store.currentPath || undefined
      )
      store.setFiles(res.files)
      store.setTotal(res.total)
    } finally {
      store.setLoading(false)
    }
  }

  const reload = () => loadFiles(store.searchQuery || undefined)

  const upload = async (file: File) => {
    const path = store.currentPath || undefined
    try {
      await uploadFileToS3(file, path)
    } catch {
      await uploadCloudFile(file, path)
    }
    store.page = 1
    await reload()
  }

  const remove = async (id: string) => {
    await deleteCloudFile(id)
    if (store.files.length === 1 && store.page > 1) {
      store.page--
    }
    await reload()
  }

  const removeFolder = async (id: string) => {
    await deleteCloudFolder(id)
    if (store.files.length === 1 && store.page > 1) {
      store.page--
    }
    await reload()
  }

  const createFolder = async (name: string) => {
    const fullPath = store.currentPath ? `${store.currentPath}/${name}` : name
    await createCloudFolder(fullPath)
    await reload()
  }

  const navigateInto = (dirPath: string) => {
    store.navigateTo(dirPath.replace(/\/$/, ''))
    reload()
  }

  const navigateToPath = (path: string) => {
    store.navigateTo(path)
    reload()
  }

  const download = async (id: string) => {
    const file = store.files.find((f) => f.id === id)
    const res = await getCloudFileDownloadUrl(id)
    const a = document.createElement('a')
    a.href = res.url
    a.setAttribute('download', file?.name ?? '')
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  }

  return {
    store,
    loadFiles,
    reload,
    upload,
    remove,
    removeFolder,
    createFolder,
    navigateInto,
    navigateToPath,
    download,
  }
}
