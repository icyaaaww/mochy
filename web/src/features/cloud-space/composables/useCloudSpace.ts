import { useCloudSpaceStore } from '../stores/cloudSpaceStore'
import {
  fetchCloudFiles,
  deleteCloudFile,
  createCloudFolder,
  deleteCloudFolder,
  moveCloudEntry,
  moveCloudFolder,
  getCloudDeleteImpact,
  deleteCloudWithImpact,
  extractDeleteConflictImpact,
  fetchCloudEntryReferences,
  type DeleteWithImpactOptions,
} from '../api/cloudSpaceApi'
import { downloadCloudFile } from '../lib/download'
import { normalizeApiError } from '@/shared/api/errors'
import { uploadFileToS3 } from '@/shared/composables/useFileUpload'
import type { CloudFile, DeleteImpact, FileReference } from '../types'

export const cloudEntryKey = (file: Pick<CloudFile, 'id' | 'file_id' | 'is_dir'>): string =>
  !file.is_dir && file.file_id ? file.file_id : file.id

export type DeleteWithImpactResult =
  | { ok: true }
  | { ok: false; impact: DeleteImpact; drifted: boolean }

export function useCloudSpace() {
  const store = useCloudSpaceStore()

  const loadFiles = async (query?: string) => {
    const gen = store.nextFilesGeneration()
    const offset = (store.page - 1) * store.pageSize
    const path = store.currentPath || undefined
    store.setLoading(true)
    store.setLoadError('')
    try {
      const res = await fetchCloudFiles(query, store.pageSize, offset, path)
      if (!store.isFilesGenerationCurrent(gen)) return
      store.setFiles(res.files)
      store.setTotal(res.total)
    } catch (error) {
      if (!store.isFilesGenerationCurrent(gen)) return
      store.setFiles([])
      store.setTotal(0)
      store.setLoadError(normalizeApiError(error, '目录加载失败').message)
    } finally {
      if (store.isFilesGenerationCurrent(gen)) {
        store.setLoading(false)
      }
    }
  }

  const reload = () => loadFiles(store.searchQuery || undefined)

  const upload = async (file: File) => {
    const path = store.currentPath || undefined
    await uploadFileToS3(file, path)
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

  const moveEntry = async (id: string, destPath: string): Promise<CloudFile> => {
    const moved = await moveCloudEntry(id, destPath)
    await reload()
    return moved
  }

  const moveFolder = async (id: string, destPath: string) => {
    const moved = await moveCloudFolder(id, destPath)
    await reload()
    return moved
  }

  const getDeleteImpact = async (id: string, isDir: boolean): Promise<DeleteImpact> =>
    getCloudDeleteImpact(id, isDir)

  const deleteWithImpact = async (
    id: string,
    isDir: boolean,
    options: DeleteWithImpactOptions = {}
  ): Promise<DeleteWithImpactResult> => {
    try {
      await deleteCloudWithImpact(id, isDir, options)
      if (store.files.length === 1 && store.page > 1) {
        store.page--
      }
      await reload()
      return { ok: true }
    } catch (error) {
      const conflict = extractDeleteConflictImpact(error)
      if (conflict) {
        return { ok: false, impact: conflict.impact, drifted: conflict.drifted }
      }
      throw error
    }
  }

  const clearReferences = () => {
    store.clearReferences()
  }

  const getReferences = async (id: string): Promise<FileReference[]> => {
    const gen = store.nextReferencesGeneration()
    store.activeReferenceFileId = id
    store.setReferences([])
    store.setReferencesLoading(true)
    try {
      const refs = await fetchCloudEntryReferences(id)
      if (!store.isReferencesGenerationCurrent(gen) || store.activeReferenceFileId !== id) {
        return []
      }
      store.setReferences(refs)
      return refs
    } catch {
      if (store.isReferencesGenerationCurrent(gen) && store.activeReferenceFileId === id) {
        store.setReferences([])
      }
      return []
    } finally {
      if (store.isReferencesGenerationCurrent(gen)) {
        store.setReferencesLoading(false)
      }
    }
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
    const file = store.files.find((f) => f.id === id || f.file_id === id)
    await downloadCloudFile(id, file?.name ?? '')
  }

  return {
    store,
    loadFiles,
    reload,
    upload,
    remove,
    removeFolder,
    moveEntry,
    moveFolder,
    getDeleteImpact,
    deleteWithImpact,
    getReferences,
    clearReferences,
    createFolder,
    navigateInto,
    navigateToPath,
    download,
  }
}
