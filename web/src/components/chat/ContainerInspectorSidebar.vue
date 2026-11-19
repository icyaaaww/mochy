<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import {
  ArrowLeft,
  ArrowUp,
  ChevronRight,
  File,
  FileText,
  Folder,
  FolderOpen,
  Home,
  Image,
  Laptop,
  Loader2,
  RefreshCw,
  Server,
  SquareTerminal,
} from '@/shared/icons'
import { isUserMachine, useContainerInspector } from '@/features/container-inspector'
import type { ContainerDetail, ContainerFileEntry } from '@/features/container-inspector'
import { normalizePreviewKind, useFilePreviewStore } from '@/features/file-preview'
import { useContainerTerminalStore } from '@/features/container-terminal'

withDefaults(defineProps<{ collapsed?: boolean }>(), { collapsed: false })

const {
  store,
  loadContainers,
  toggleExpand,
  openContainer,
  navigateToPath,
  loadMoreFiles,
  closeFiles,
} = useContainerInspector()
const filePreview = useFilePreviewStore()
const terminalStore = useContainerTerminalStore()
let refreshTimer: ReturnType<typeof setInterval> | undefined

onMounted(() => {
  loadContainers()
  refreshTimer = setInterval(loadContainers, 15000)
})

onBeforeUnmount(() => clearInterval(refreshTimer))

const browsing = computed(() => !!store.selectedContainerId)
const breadcrumbs = computed(() => {
  const parts = store.currentPath.split('/').filter(Boolean)
  return parts.map((name, index) => ({ name, path: `/${parts.slice(0, index + 1).join('/')}` }))
})

const shortId = (id: string) => id.slice(0, 8)
// Only running Docker containers expose files/terminal; user machines never do
// (the agent reaches them only through a mounted conversation).
const canBrowse = (env: ContainerDetail) => !isUserMachine(env) && env.state === 'running'
const machineLabel = (env: ContainerDetail) => env.name || env.hostname || shortId(env.id)
const machinePlatform = (env: ContainerDetail) => [env.os, env.arch].filter(Boolean).join(' / ')
const stateLabel = (env: ContainerDetail) =>
  isUserMachine(env) ? (env.state === 'running' ? '在线' : '离线') : env.state
const stateColor = (state: string) => {
  if (state === 'running') return 'bg-blue-500'
  if (state === 'created') return 'bg-amber-400'
  if (state === 'dead' || state === 'removing') return 'bg-red-500'
  return 'bg-gray-400'
}
const formatCreated = (unix: number): string =>
  unix
    ? new Date(unix * 1000).toLocaleDateString(undefined, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
      })
    : '-'
const formatSize = (bytes: number): string => {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
const fileIcon = (entry: ContainerFileEntry) => {
  if (entry.content_type.startsWith('image/')) return Image
  if (entry.preview_kind === 'text' || entry.preview_kind === 'markdown') return FileText
  return File
}

const handleContainerClick = (container: ContainerDetail) => {
  if (!canBrowse(container)) {
    toggleExpand(container.id)
    return
  }
  void openContainer(container.id)
}

const handleEntryClick = (entry: ContainerFileEntry) => {
  if (entry.is_dir) {
    void navigateToPath(entry.path)
    return
  }
  if (!store.selectedContainerId) return
  const previewKind = normalizePreviewKind(entry.preview_kind, entry.name, entry.content_type)
  void filePreview.open({
    source: 'container',
    id: entry.path,
    containerId: store.selectedContainerId,
    name: entry.name,
    path: entry.path,
    size: entry.size,
    contentType: entry.content_type,
    previewKind,
    previewable: entry.previewable,
  })
}

const handleTerminalClick = async (container: ContainerDetail) => {
  try {
    await terminalStore.open(container)
  } catch {
    // The store exposes a user-facing error directly in this sidebar.
  }
}

const refresh = () => {
  if (store.selectedContainerId) {
    void navigateToPath(store.currentPath)
  } else {
    void loadContainers()
  }
}
</script>

<template>
  <div
    class="flex h-full flex-col workspace-material relative workspace-material-mobile-flat workspace-material-desktop-bare"
  >
    <div
      class="flex-shrink-0 p-4 pt-[max(1rem,env(safe-area-inset-top))] transition-[padding] ease-layout duration-(--motion-layout-duration) motion-reduce:transition-none"
      :class="{ 'md:p-0 md:pb-2': !collapsed }"
    >
      <!-- One header box for both states: its size follows the list's width change,
           its content cross-fades. Desktop: the conversation list's header geometry
           (48px row, 8px title inset, 32px ghost buttons 4px in from the right). -->
      <div
        class="relative h-9 mb-2 overflow-hidden transition-[height] ease-layout duration-(--motion-layout-duration) motion-reduce:transition-none"
        :class="{ 'md:h-12': !collapsed }"
      >
        <Transition name="header-swap">
          <div
            v-if="!collapsed"
            key="expanded"
            class="absolute inset-0 flex items-center gap-2 md:gap-0 md:pr-1"
            :class="{ 'md:pl-2': !browsing }"
          >
            <button
              v-if="browsing"
              type="button"
              class="rounded-md p-2 text-ink-2 hover:bg-fill-1 hover:text-ink md:grid md:size-8 md:place-items-center md:p-0"
              title="返回容器列表"
              aria-label="返回容器列表"
              @click="closeFiles"
            >
              <ArrowLeft class="h-4 w-4" />
            </button>
            <Server v-else class="h-4 w-4 text-primary md:mr-2" />
            <h2
              class="min-w-0 flex-1 truncate text-base font-medium tracking-tight md:leading-6 md:tracking-normal"
            >
              {{ browsing ? shortId(store.selectedContainerId || '') : '容器' }}
            </h2>
            <button
              type="button"
              class="rounded-md p-2 text-accent-ink hover:bg-fill-1 md:grid md:size-8 md:place-items-center md:p-0"
              title="刷新"
              aria-label="刷新"
              @click="refresh"
            >
              <RefreshCw
                class="h-5 w-5 md:size-4"
                :class="{ 'animate-spin': store.isLoading || store.isFilesLoading }"
              />
            </button>
          </div>
          <div v-else key="collapsed" class="absolute inset-0 flex items-center justify-center">
            <button
              class="rounded-md p-2 text-accent-ink hover:bg-fill-1"
              title="刷新"
              @click="refresh"
            >
              <RefreshCw
                class="h-4.5 w-4.5"
                :class="{ 'animate-spin': store.isLoading || store.isFilesLoading }"
              />
            </button>
          </div>
        </Transition>
      </div>

      <nav
        v-if="browsing && !collapsed"
        class="flex items-center gap-1 overflow-x-auto text-xs text-ink-2"
        aria-label="容器文件路径"
      >
        <button
          v-if="store.currentPath !== '/'"
          class="flex-shrink-0 rounded p-1 hover:bg-fill-1 hover:text-ink"
          title="上一级"
          aria-label="回到上一级目录"
          @click="navigateToPath(store.parentPath)"
        >
          <ArrowUp class="h-3.5 w-3.5" />
        </button>
        <button
          class="flex-shrink-0 rounded p-1 hover:bg-fill-1 hover:text-ink"
          title="根目录"
          @click="navigateToPath('/')"
        >
          <Home class="h-3.5 w-3.5" />
        </button>
        <template v-for="crumb in breadcrumbs" :key="crumb.path">
          <ChevronRight class="h-3 w-3 flex-shrink-0 text-ink-3" />
          <button
            class="max-w-24 truncate rounded px-1 py-0.5 hover:bg-fill-1 hover:text-ink"
            :title="crumb.name"
            @click="navigateToPath(crumb.path)"
          >
            {{ crumb.name }}
          </button>
        </template>
      </nav>
    </div>

    <div
      :class="[
        'sidebar-list-bare flex-1 overflow-y-auto pb-[calc(env(safe-area-inset-bottom)+var(--mobile-nav-clearance))] md:pb-2',
        collapsed ? 'px-0.5' : 'px-2 md:px-0',
      ]"
    >
      <div
        v-if="
          (store.isLoading && !store.containers.length) ||
          (store.isFilesLoading && !store.entries.length)
        "
        class="flex justify-center py-12"
        role="status"
      >
        <Loader2 class="h-6 w-6 animate-spin text-ink-3" />
      </div>

      <template v-else-if="browsing">
        <div
          v-if="store.filesError"
          class="mx-2 rounded-lg bg-destructive/10 p-3 text-xs text-destructive"
          role="alert"
        >
          {{ store.filesError }}
        </div>
        <div v-else-if="!store.entries.length" class="flex flex-col items-center py-12 text-ink-3">
          <FolderOpen class="mb-3 h-10 w-10 text-ink-3" />
          <p v-if="!collapsed" class="text-sm font-medium">Empty directory</p>
        </div>
        <ul v-else class="space-y-1" role="list">
          <li v-for="entry in store.entries" :key="entry.path">
            <button
              type="button"
              :class="[
                'group flex w-full items-center rounded-xl text-left transition-colors hover:bg-fill-1',
                collapsed ? 'justify-center p-2' : 'gap-3 p-3',
              ]"
              :title="collapsed ? entry.name : entry.path"
              @click="handleEntryClick(entry)"
            >
              <Folder v-if="entry.is_dir" class="h-5 w-5 flex-shrink-0 text-primary/70" />
              <component :is="fileIcon(entry)" v-else class="h-5 w-5 flex-shrink-0 text-ink-3" />
              <span v-if="!collapsed" class="min-w-0 flex-1">
                <span class="block truncate text-sm font-medium">{{ entry.name }}</span>
                <span v-if="!entry.is_dir" class="block text-xs text-ink-2">{{
                  formatSize(entry.size)
                }}</span>
              </span>
              <ChevronRight v-if="entry.is_dir && !collapsed" class="h-4 w-4 text-ink-3" />
            </button>
          </li>
        </ul>

        <div v-if="store.nextCursor || store.directoryTruncated" class="p-3 text-center">
          <button
            v-if="store.nextCursor"
            class="rounded-md bg-fill-1 px-3 py-2 text-xs font-medium hover:bg-fill-2 disabled:opacity-50"
            type="button"
            :disabled="store.isFilesLoading"
            @click="loadMoreFiles"
          >
            {{ store.isFilesLoading ? 'Loading…' : 'Load more' }}
          </button>
          <p v-else class="text-xs text-ink-3">Directory listing was truncated.</p>
        </div>
      </template>

      <div v-else-if="!store.containers.length" class="flex flex-col items-center py-12 text-ink-3">
        <Server class="mb-3 h-10 w-10 text-ink-2" />
        <p v-if="!collapsed" class="text-sm font-medium">暂无容器</p>
      </div>

      <template v-else>
        <p
          v-if="terminalStore.openError"
          class="mx-2 mb-2 rounded-lg bg-destructive/10 p-3 text-xs text-destructive"
          role="alert"
        >
          {{ terminalStore.openError }}
        </p>
        <ul class="space-y-1" role="list">
          <li
            v-for="container in store.containers as ContainerDetail[]"
            :key="container.id"
            class="relative"
          >
            <button
              type="button"
              :class="[
                'group w-full rounded-xl text-left transition-colors hover:bg-fill-1',
                collapsed ? 'flex justify-center p-2' : 'p-3 pr-12',
                canBrowse(container) ? '' : 'cursor-not-allowed',
              ]"
              :title="
                collapsed
                  ? `${isUserMachine(container) ? machineLabel(container) : shortId(container.id)} · ${stateLabel(container)}`
                  : isUserMachine(container)
                    ? '我的电脑仅供已挂载的会话使用'
                    : container.state !== 'running'
                      ? '容器运行后才能浏览文件'
                      : '浏览文件'
              "
              :aria-disabled="!canBrowse(container)"
              @click="handleContainerClick(container)"
            >
              <span
                v-if="collapsed"
                class="h-2.5 w-2.5 rounded-full"
                :class="[
                  stateColor(container.state),
                  container.state === 'running' ? 'motion-safe:animate-pulse' : '',
                ]"
              />
              <template v-else>
                <span class="flex items-center gap-2.5">
                  <span
                    class="h-2 w-2 flex-shrink-0 rounded-full"
                    :class="[
                      stateColor(container.state),
                      container.state === 'running' ? 'motion-safe:animate-pulse' : '',
                    ]"
                  />
                  <span v-if="isUserMachine(container)" class="min-w-0 flex-1">
                    <span class="flex items-center gap-2">
                      <span
                        data-testid="machine-badge"
                        class="inline-flex shrink-0 items-center gap-1 rounded-sm bg-accent-fill-1 px-1.5 py-0.5 text-xs font-medium text-primary"
                        ><Laptop class="h-3 w-3" aria-hidden="true" />我的电脑</span
                      >
                      <span class="min-w-0 truncate text-sm font-medium">{{
                        machineLabel(container)
                      }}</span>
                      <span class="shrink-0 text-xs text-ink-2">{{ stateLabel(container) }}</span>
                    </span>
                    <span class="block truncate text-xs text-ink-2">{{
                      machinePlatform(container)
                    }}</span>
                  </span>
                  <span v-else class="min-w-0 flex-1">
                    <span class="flex items-center gap-2">
                      <span class="font-mono text-sm font-medium">{{ shortId(container.id) }}</span>
                      <span class="text-xs capitalize text-ink-2">{{ container.state }}</span>
                    </span>
                    <span class="block truncate text-xs text-ink-2">{{ container.image }}</span>
                  </span>
                  <ChevronRight v-if="canBrowse(container)" class="h-4 w-4 text-ink-3" />
                </span>
                <span
                  v-if="!isUserMachine(container) && container.state !== 'running'"
                  class="mt-2 block text-xs text-ink-3"
                  >启动容器后可浏览文件</span
                >
                <span
                  v-if="!isUserMachine(container) && store.expandedId === container.id"
                  class="mt-2 block space-y-1.5 border-t border-edge pt-2 text-xs text-ink-2"
                >
                  <span class="flex justify-between"
                    ><span>Status</span><span class="text-ink">{{ container.status }}</span></span
                  >
                  <span class="flex justify-between"
                    ><span>Work Dir</span
                    ><span class="font-mono text-ink">{{ container.work_dir }}</span></span
                  >
                  <span class="flex justify-between"
                    ><span>Created</span
                    ><span class="text-ink">{{ formatCreated(container.created) }}</span></span
                  >
                </span>
              </template>
            </button>
            <button
              v-if="canBrowse(container)"
              type="button"
              class="grid h-8 w-8 place-items-center rounded-md text-ink-2 hover:bg-fill-1 hover:text-primary"
              :class="collapsed ? 'mx-auto mt-1' : 'absolute right-2 top-2'"
              :title="`Open terminal for ${shortId(container.id)}`"
              :aria-label="`Open terminal for ${shortId(container.id)}`"
              :disabled="terminalStore.openingContainerId === container.id"
              @click="handleTerminalClick(container)"
            >
              <Loader2
                v-if="terminalStore.openingContainerId === container.id"
                class="h-4 w-4 animate-spin"
              />
              <SquareTerminal v-else class="h-4 w-4" />
            </button>
          </li>
        </ul>
      </template>
    </div>
  </div>
</template>

<style scoped>
.header-swap-enter-active,
.header-swap-leave-active {
  transition: opacity var(--motion-fade-duration) var(--motion-fade);
}
.header-swap-enter-from,
.header-swap-leave-to {
  opacity: 0;
}
@media (prefers-reduced-motion: reduce) {
  .header-swap-enter-active,
  .header-swap-leave-active {
    transition: none;
  }
}
</style>
