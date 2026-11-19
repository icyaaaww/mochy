<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import {
  Upload,
  Download,
  Trash2,
  File,
  FileText,
  Image,
  Search,
  FolderOpen,
  Cloud,
  Loader2,
  ChevronLeft,
  ChevronRight,
  Folder,
  FolderPlus,
  FolderUp,
  Home,
  X,
} from '@/shared/icons'
import {
  itemsFromDataTransfer,
  itemsFromFileList,
  useCloudSpace,
  useFolderUpload,
} from '@/features/cloud-space'
import type { CloudFile } from '@/features/cloud-space'
import { normalizePreviewKind, useFilePreviewStore } from '@/features/file-preview'

withDefaults(
  defineProps<{
    collapsed?: boolean
  }>(),
  { collapsed: false }
)

const {
  store,
  loadFiles,
  reload,
  remove,
  removeFolder,
  createFolder,
  navigateInto,
  navigateToPath,
  download,
} = useCloudSpace()
const filePreview = useFilePreviewStore()

const searchInput = ref('')
const isDragging = ref(false)
const { isUploading, progress, uploadItems } = useFolderUpload(reload)
const uploadSummary = computed(() => {
  const done = progress.uploaded + progress.skipped + progress.failed
  const parts = [`Uploading ${done}/${progress.total}`]
  if (progress.skipped) parts.push(`${progress.skipped} unchanged`)
  if (progress.failed) parts.push(`${progress.failed} failed`)
  return parts.join(' · ')
})
const isDeleting = ref(false)
const deleteConfirmItem = ref<CloudFile | null>(null)
const showNewFolder = ref(false)
const newFolderName = ref('')
const isCreatingFolder = ref(false)
const newFolderInput = ref<HTMLInputElement | null>(null)

let searchTimer: ReturnType<typeof setTimeout> | undefined

watch(searchInput, (val) => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    store.searchQuery = val
    store.page = 1
    loadFiles(val || undefined)
  }, 300)
})

onBeforeUnmount(() => {
  clearTimeout(searchTimer)
})

const hasPrev = computed(() => store.page > 1)
const hasNext = computed(() => store.page < store.totalPages)

const goPage = (p: number) => {
  store.page = p
  loadFiles(store.searchQuery || undefined)
}

onMounted(() => {
  loadFiles()
})

const fileIcon = (contentType: string) => {
  if (contentType.startsWith('image/')) return Image
  if (
    contentType.includes('text') ||
    contentType.includes('pdf') ||
    contentType.includes('document')
  )
    return FileText
  return File
}

const formatSize = (bytes: number): string => {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`
}

const formatDate = (dateStr: string): string => {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
}

const runUpload = async (items: ReturnType<typeof itemsFromFileList>) => {
  const result = await uploadItems(items)
  if (result.failed) console.error(`Cloud upload: ${result.failed} of ${result.total} files failed`)
}

const onFileInput = (e: Event) => {
  const input = e.target as HTMLInputElement
  const items = input.files ? itemsFromFileList(input.files) : []
  input.value = ''
  void runUpload(items)
}

const onDrop = async (e: DragEvent) => {
  isDragging.value = false
  if (!e.dataTransfer) return
  void runUpload(await itemsFromDataTransfer(e.dataTransfer))
}

const confirmDelete = (file: CloudFile) => {
  deleteConfirmItem.value = file
}

const executeDelete = async () => {
  if (!deleteConfirmItem.value) return
  const item = deleteConfirmItem.value
  isDeleting.value = true
  try {
    if (item.is_dir) {
      await removeFolder(item.id)
    } else {
      await remove(item.id)
    }
    deleteConfirmItem.value = null
  } catch (e) {
    console.error('Failed to delete:', e)
  } finally {
    isDeleting.value = false
  }
}

const openNewFolder = () => {
  showNewFolder.value = true
  newFolderName.value = ''
  nextTick(() => newFolderInput.value?.focus())
}

const submitNewFolder = async () => {
  const name = newFolderName.value.trim()
  if (!name) return
  isCreatingFolder.value = true
  try {
    await createFolder(name)
    showNewFolder.value = false
    newFolderName.value = ''
  } catch (e) {
    console.error('Failed to create folder:', e)
  } finally {
    isCreatingFolder.value = false
  }
}

const resetSearch = () => {
  searchInput.value = ''
}

const handleFolderClick = (file: CloudFile) => {
  navigateInto(file.path)
  resetSearch()
}

const handleItemClick = (file: CloudFile) => {
  if (file.is_dir) {
    handleFolderClick(file)
    return
  }
  const previewKind = normalizePreviewKind(file.preview_kind, file.name, file.content_type)
  void filePreview.open({
    source: 'cloud-space',
    id: file.id,
    name: file.name,
    path: file.path,
    size: file.size,
    contentType: file.content_type,
    previewKind,
    previewable: file.previewable ?? previewKind !== 'unsupported',
  })
}

const handleBreadcrumbNav = (path: string) => {
  navigateToPath(path)
  resetSearch()
}
</script>

<template>
  <div
    class="flex flex-col h-full workspace-material workspace-material-mobile-flat workspace-material-desktop-bare relative"
    @dragover.prevent="isDragging = true"
    @dragleave.self="isDragging = false"
    @drop.prevent="onDrop"
  >
    <!-- Header -->
    <div
      class="p-4 pt-[max(1rem,env(safe-area-inset-top))] flex-shrink-0 transition-[padding] ease-layout duration-(--motion-layout-duration) motion-reduce:transition-none"
      :class="{ 'md:p-0 md:pb-2': !collapsed }"
    >
      <!-- One header box for both states: its size follows the list's width change,
           its content cross-fades. -->
      <div
        class="relative h-9 mb-4 overflow-hidden transition-[height,margin] ease-layout duration-(--motion-layout-duration) motion-reduce:transition-none"
        :class="{ 'md:h-12 md:mb-2': !collapsed }"
      >
        <Transition name="header-swap">
          <div v-if="!collapsed" key="expanded" class="absolute inset-0">
            <div class="absolute left-0 top-1/2 -translate-y-1/2 flex items-center gap-2 md:left-2">
              <Cloud class="w-4 h-4 text-primary" />
              <h2 class="text-base font-medium tracking-tight md:leading-6 md:tracking-normal">
                云空间
              </h2>
            </div>
            <div
              class="absolute right-0 top-1/2 -translate-y-1/2 flex items-center gap-1 md:right-1 md:gap-0"
            >
              <button
                class="p-2 rounded-md hover:bg-fill-1 transition-colors text-accent-ink md:grid md:size-8 md:place-items-center md:p-0"
                title="新建文件夹"
                aria-label="新建文件夹"
                @click="openNewFolder"
              >
                <FolderPlus class="w-5 h-5 md:size-4" />
              </button>
              <label
                class="p-2 rounded-md hover:bg-fill-1 transition-colors text-accent-ink cursor-pointer inline-flex md:size-8 md:items-center md:justify-center md:p-0"
                title="上传文件"
              >
                <Upload class="w-5 h-5 md:size-4" />
                <input type="file" class="hidden" multiple @change="onFileInput" />
              </label>
              <label
                class="p-2 rounded-md hover:bg-fill-1 transition-colors text-accent-ink cursor-pointer inline-flex md:size-8 md:items-center md:justify-center md:p-0"
                title="上传文件夹"
              >
                <FolderUp class="w-5 h-5 md:size-4" />
                <input type="file" class="hidden" webkitdirectory @change="onFileInput" />
              </label>
            </div>
          </div>
          <div v-else key="collapsed" class="absolute inset-0 flex items-center justify-center">
            <label
              class="p-2 rounded-md hover:bg-fill-1 transition-colors text-accent-ink cursor-pointer"
              title="上传文件"
            >
              <Upload class="w-4.5 h-4.5" />
              <input type="file" class="hidden" multiple @change="onFileInput" />
            </label>
          </div>
        </Transition>
      </div>

      <!-- Breadcrumb -->
      <nav
        v-if="!collapsed && store.breadcrumbs.length > 0"
        class="mb-2 flex items-center gap-1 text-xs text-ink-2 overflow-x-auto"
        aria-label="云空间路径"
      >
        <button
          class="hover:text-ink transition-colors flex-shrink-0 p-0.5 rounded hover:bg-fill-1"
          title="根目录"
          aria-label="回到根目录"
          @click="handleBreadcrumbNav('')"
        >
          <Home class="w-3.5 h-3.5" />
        </button>
        <template v-for="crumb in store.breadcrumbs" :key="crumb.path">
          <ChevronRight class="w-3 h-3 flex-shrink-0 text-ink-3" aria-hidden="true" />
          <button
            class="hover:text-ink transition-colors truncate max-w-[80px] px-1 py-0.5 rounded hover:bg-fill-1"
            :title="crumb.name"
            @click="handleBreadcrumbNav(crumb.path)"
          >
            {{ crumb.name }}
          </button>
        </template>
      </nav>

      <!-- Search -->
      <div
        class="relative h-10 transition-[height] ease-layout duration-(--motion-layout-duration) motion-reduce:transition-none"
        :class="{ 'md:h-8': !collapsed }"
      >
        <Transition name="fade-slide">
          <div v-if="!collapsed" key="search-input" class="absolute inset-0">
            <Search class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-ink-3" />
            <input
              v-model="searchInput"
              type="text"
              placeholder="搜索文件"
              aria-label="搜索文件"
              class="surface-input w-full h-full pl-9 pr-4 py-2 rounded-md text-sm placeholder:text-ink-3"
            />
          </div>
          <button
            v-else
            key="search-icon"
            class="absolute inset-0 rounded-lg hover:bg-fill-1 transition-colors flex items-center justify-center"
            title="搜索"
          >
            <Search class="w-5 h-5 text-ink-3" />
          </button>
        </Transition>
      </div>
    </div>

    <!-- Upload progress -->
    <div
      v-if="isUploading && !collapsed"
      class="flex-shrink-0 px-4 py-2 mx-2 mb-1 bg-accent-fill-1 rounded-lg flex items-center gap-2 text-xs text-primary"
      role="status"
      aria-live="polite"
    >
      <Loader2 class="w-3.5 h-3.5 animate-spin flex-shrink-0" />
      <span class="truncate">{{ uploadSummary }}</span>
    </div>

    <!-- New Folder input -->
    <div v-if="showNewFolder && !collapsed" class="flex-shrink-0 px-2 pb-1">
      <div class="flex items-center gap-2 p-2 bg-fill-1 rounded-lg">
        <Folder class="w-4 h-4 text-primary/70 flex-shrink-0" />
        <input
          ref="newFolderInput"
          v-model="newFolderName"
          type="text"
          placeholder="文件夹名称"
          class="flex-1 min-w-0 bg-transparent text-sm border-none outline-none placeholder:text-ink-3"
          :disabled="isCreatingFolder"
          @keydown.enter="submitNewFolder"
          @keydown.escape.prevent="showNewFolder = false"
        />
        <button
          class="p-0.5 rounded hover:bg-fill-1 text-ink-2 hover:text-ink transition-colors"
          @click="showNewFolder = false"
        >
          <X class="w-3.5 h-3.5" />
        </button>
      </div>
    </div>

    <!-- File list -->
    <div
      :class="[
        'sidebar-list-bare flex-1 overflow-y-auto pb-[calc(env(safe-area-inset-bottom)+var(--mobile-nav-clearance))] md:pb-2 space-y-1',
        collapsed ? 'px-0.5' : 'px-2 md:px-0',
      ]"
    >
      <!-- Loading -->
      <div
        v-if="store.isLoading && !store.files.length"
        class="flex items-center justify-center py-12"
      >
        <Loader2 class="w-6 h-6 animate-spin text-ink-3" />
      </div>

      <!-- Empty -->
      <div
        v-else-if="!store.files.length"
        class="flex flex-col items-center justify-center py-12 text-ink-3"
      >
        <FolderOpen class="w-10 h-10 mb-3 text-ink-3" />
        <p v-if="!collapsed" class="text-sm font-medium mb-0.5">No files yet</p>
        <p v-if="!collapsed" class="text-xs">Upload files to get started</p>
      </div>

      <!-- File cards -->
      <ul v-else class="space-y-1" role="list">
        <li
          v-for="file in store.files"
          :key="file.id"
          :class="[
            'group flex items-center rounded-xl transition-[background-color] duration-200 hover:bg-fill-1',
            collapsed ? 'p-1 justify-center' : 'gap-3 p-3',
            'cursor-pointer',
          ]"
          :title="collapsed ? file.name : undefined"
          role="button"
          tabindex="0"
          @click="handleItemClick(file)"
          @keydown.enter.prevent="handleItemClick(file)"
          @keydown.space.prevent="handleItemClick(file)"
        >
          <!-- Icon -->
          <div class="flex-shrink-0">
            <Folder v-if="file.is_dir" class="w-5 h-5 text-primary/70" />
            <component :is="fileIcon(file.content_type)" v-else class="w-5 h-5 text-ink-3" />
          </div>

          <!-- Text (expanded only) -->
          <div v-if="!collapsed" class="flex-1 min-w-0">
            <div class="text-sm font-medium truncate">{{ file.name }}</div>
            <div v-if="!file.is_dir" class="text-xs text-ink-2">
              {{ formatSize(file.size) }} · {{ formatDate(file.created_at) }}
            </div>
          </div>

          <!-- Actions (expanded only) -->
          <div
            v-if="!collapsed"
            class="flex-shrink-0 flex items-center gap-0.5 opacity-0 group-hover:opacity-100 transition-opacity"
            @click.stop
          >
            <button
              v-if="!file.is_dir"
              class="p-1 rounded-md hover:bg-fill-1 transition-colors text-ink-2 hover:text-ink"
              title="Download"
              @click="download(file.id).catch((e: unknown) => console.error('Download failed:', e))"
            >
              <Download class="w-3.5 h-3.5" />
            </button>
            <button
              class="p-1 rounded-md hover:bg-danger-soft transition-colors text-ink-2 hover:text-danger-ink"
              title="Delete"
              @click="confirmDelete(file)"
            >
              <Trash2 class="w-3.5 h-3.5" />
            </button>
          </div>
        </li>
      </ul>
    </div>

    <!-- Pagination -->
    <div
      v-if="store.total > store.pageSize && !collapsed"
      class="flex-shrink-0 flex items-center justify-between px-4 py-2 mb-[calc(env(safe-area-inset-bottom)+var(--mobile-nav-footer-clearance))] md:mb-0 border-t border-edge text-xs text-ink-2"
    >
      <span>{{ store.total }} items</span>
      <div class="flex items-center gap-1.5">
        <button
          class="p-1 rounded-md hover:bg-fill-1 transition-colors disabled:opacity-30 disabled:cursor-not-allowed"
          :disabled="!hasPrev"
          @click="goPage(store.page - 1)"
        >
          <ChevronLeft class="w-3.5 h-3.5" />
        </button>
        <span>{{ store.page }}/{{ store.totalPages }}</span>
        <button
          class="p-1 rounded-md hover:bg-fill-1 transition-colors disabled:opacity-30 disabled:cursor-not-allowed"
          :disabled="!hasNext"
          @click="goPage(store.page + 1)"
        >
          <ChevronRight class="w-3.5 h-3.5" />
        </button>
      </div>
    </div>

    <!-- Drag overlay -->
    <Transition name="fade">
      <div
        v-if="isDragging"
        class="absolute inset-0 z-50 bg-accent-fill-1 backdrop-blur-sm border-2 border-dashed border-primary/40 rounded-xl flex items-center justify-center"
        @dragleave.prevent="isDragging = false"
        @drop.prevent="onDrop"
        @dragover.prevent
      >
        <div class="text-center">
          <Upload class="w-8 h-8 text-primary mx-auto mb-2" />
          <p v-if="!collapsed" class="text-sm font-medium text-primary">Drop to upload</p>
        </div>
      </div>
    </Transition>

    <!-- Delete confirmation -->
    <Teleport to="body">
      <Transition name="fade">
        <div
          v-if="deleteConfirmItem"
          role="alertdialog"
          aria-labelledby="delete-dialog-title"
          aria-describedby="delete-dialog-desc"
          class="fixed inset-0 z-[100] flex items-center justify-center bg-black/50 backdrop-blur-sm"
          @click.self="!isDeleting && (deleteConfirmItem = null)"
          @keydown.escape.prevent="!isDeleting && (deleteConfirmItem = null)"
        >
          <div
            class="bg-background rounded-xl border border-edge shadow-2 p-6 max-w-sm w-full mx-4"
          >
            <h3 id="delete-dialog-title" class="text-base font-medium mb-2">
              {{ deleteConfirmItem.is_dir ? 'Delete Folder' : 'Delete File' }}
            </h3>
            <p id="delete-dialog-desc" class="text-sm text-ink-2 mb-6">
              <template v-if="deleteConfirmItem.is_dir">
                Are you sure you want to delete this folder and all its contents? This action cannot
                be undone.
              </template>
              <template v-else>
                Are you sure you want to delete this file? This action cannot be undone.
              </template>
            </p>
            <div class="flex justify-end gap-3">
              <button
                class="px-4 py-2 text-sm rounded-lg hover:bg-fill-1 transition-colors disabled:opacity-50"
                :disabled="isDeleting"
                @click="deleteConfirmItem = null"
              >
                Cancel
              </button>
              <button
                class="px-4 py-2 text-sm rounded-lg bg-danger text-on-danger hover:bg-danger-hover transition-colors disabled:opacity-50 inline-flex items-center gap-2"
                :disabled="isDeleting"
                @click="executeDelete"
              >
                <Loader2 v-if="isDeleting" class="w-3.5 h-3.5 animate-spin" />
                Delete
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.fade-slide-enter-active,
.fade-slide-leave-active,
.header-swap-enter-active,
.header-swap-leave-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-layout-duration) var(--motion-layout);
}
.header-swap-enter-from,
.header-swap-leave-to {
  opacity: 0;
}
@media (prefers-reduced-motion: reduce) {
  .fade-slide-enter-active,
  .fade-slide-leave-active,
  .header-swap-enter-active,
  .header-swap-leave-active {
    transition: none;
  }
}
.fade-slide-enter-from {
  opacity: 0;
  transform: translateX(-10px);
}
.fade-slide-leave-to {
  opacity: 0;
  transform: translateX(-10px);
}
.fade-slide-enter-to,
.fade-slide-leave-from {
  opacity: 1;
  transform: translateX(0);
}

.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.2s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
