<script setup lang="ts">
/* eslint-disable vue/no-v-html -- the isolated renderer disables HTML, links, and images */
import { computed, ref } from 'vue'
import { storeToRefs } from 'pinia'
import {
  AlertCircle,
  Download,
  FileQuestion,
  Loader2,
  RefreshCw,
  TextWrap,
  X,
} from '@/shared/icons'
import { renderSafeMarkdown, useFilePreviewStore } from '@/features/file-preview'

withDefaults(
  defineProps<{
    closing?: boolean
  }>(),
  {
    closing: false,
  }
)

const emit = defineEmits<{
  close: []
}>()

const store = useFilePreviewStore()
const {
  currentFile,
  isLoading,
  errorMessage,
  text,
  encoding,
  loadedBytes,
  totalBytes,
  blobUrl,
  contentUrl,
  wrapText,
  hasMore,
  isTruncated,
} = storeToRefs(store)
const downloadError = ref('')

const lines = computed(() => text.value.split('\n'))
const renderedMarkdown = computed(() => renderSafeMarkdown(text.value))

const formatSize = (bytes: number): string => {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

const handleDownload = async () => {
  downloadError.value = ''
  try {
    await store.download()
  } catch (error) {
    downloadError.value = error instanceof Error ? error.message : 'Download failed.'
  }
}
</script>

<template>
  <aside
    v-if="currentFile"
    class="file-preview-pane flex h-full min-h-0 flex-col overflow-hidden border border-transparent workspace-material workspace-material-mobile-flat text-ink"
    :class="{ 'is-closing': closing }"
    :aria-hidden="closing || undefined"
    :inert="closing"
    aria-label="File preview"
  >
    <header class="flex h-12 flex-shrink-0 items-center gap-2 border-b border-line px-3">
      <div class="min-w-0 flex-1">
        <h2 class="truncate text-base font-medium" :title="currentFile.name">
          {{ currentFile.name }}
        </h2>
        <p class="truncate text-xs text-ink-2" :title="currentFile.path">
          {{ currentFile.source === 'cloud-space' ? '云空间' : '容器' }} ·
          {{ formatSize(currentFile.size) }}
        </p>
      </div>
      <button
        class="header-chip grid h-8 w-8 shrink-0 place-items-center rounded-full text-ink-2 transition-colors hover:bg-fill-1 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/50"
        type="button"
        title="Download"
        aria-label="Download file"
        @click="handleDownload"
      >
        <Download class="h-4 w-4" />
      </button>
      <button
        class="header-chip grid h-8 w-8 shrink-0 place-items-center rounded-full text-ink-2 transition-colors hover:bg-fill-1 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/50"
        type="button"
        title="Close preview"
        aria-label="Close file preview"
        @click="emit('close')"
      >
        <X class="h-4 w-4" />
      </button>
    </header>

    <p
      v-if="downloadError"
      class="bg-destructive/10 px-4 py-2 text-xs text-destructive"
      role="alert"
    >
      {{ downloadError }}
    </p>

    <div
      v-if="isLoading && !text && !blobUrl"
      class="flex flex-1 items-center justify-center"
      role="status"
    >
      <Loader2 class="h-6 w-6 animate-spin text-ink-3" aria-hidden="true" />
      <span class="sr-only">Loading preview</span>
    </div>

    <div
      v-else-if="errorMessage"
      class="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center"
      role="alert"
    >
      <AlertCircle class="h-8 w-8 text-destructive/70" aria-hidden="true" />
      <div>
        <p class="text-sm font-medium">Preview unavailable</p>
        <p class="mt-1 max-w-sm text-xs text-ink-2">{{ errorMessage }}</p>
      </div>
      <button
        class="inline-flex items-center gap-2 rounded-md bg-fill-1 px-3 py-2 text-xs font-medium hover:bg-fill-2"
        type="button"
        @click="store.reload"
      >
        <RefreshCw class="h-3.5 w-3.5" />
        Retry
      </button>
    </div>

    <div
      v-else-if="currentFile.previewKind === 'unsupported' || !currentFile.previewable"
      class="flex flex-1 flex-col items-center justify-center gap-4 p-8 text-center"
    >
      <FileQuestion class="h-10 w-10 text-ink-3" aria-hidden="true" />
      <div>
        <p class="text-sm font-medium">Preview is not supported for this file type.</p>
        <p class="mt-1 text-xs text-ink-2">
          The original file is unchanged and can still be downloaded.
        </p>
      </div>
      <button
        class="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-2 text-xs font-medium text-primary-foreground hover:bg-primary/90"
        type="button"
        @click="handleDownload"
      >
        <Download class="h-3.5 w-3.5" />
        Download
      </button>
    </div>

    <template v-else-if="currentFile.previewKind === 'text'">
      <div
        class="flex h-9 flex-shrink-0 items-center justify-between border-b border-line px-3 text-xs text-ink-2"
      >
        <span>{{ encoding.toUpperCase() || 'TEXT' }}</span>
        <button
          class="inline-flex items-center gap-1.5 rounded px-2 py-1 hover:bg-fill-2 hover:text-ink"
          type="button"
          :aria-pressed="wrapText"
          @click="wrapText = !wrapText"
        >
          <TextWrap class="h-3.5 w-3.5" />
          Wrap
        </button>
      </div>
      <div class="flex-1 overflow-auto bg-fill-1 font-mono text-xs leading-5">
        <ol class="min-w-full py-3" :class="wrapText ? 'w-full' : 'w-max'">
          <li
            v-for="(line, index) in lines"
            :key="index"
            class="grid grid-cols-[3.25rem_minmax(0,1fr)]"
          >
            <span class="select-none border-r border-line pr-2.5 text-right text-ink-3">{{
              index + 1
            }}</span>
            <span
              class="px-3"
              :class="wrapText ? 'whitespace-pre-wrap break-words' : 'whitespace-pre'"
              >{{ line || ' ' }}</span
            >
          </li>
        </ol>
      </div>
    </template>

    <div
      v-else-if="currentFile.previewKind === 'markdown'"
      class="file-preview-markdown prose prose-sm dark:prose-invert max-w-none flex-1 overflow-auto p-6"
      v-html="renderedMarkdown"
    />

    <div
      v-else-if="currentFile.previewKind === 'image'"
      class="flex flex-1 items-center justify-center overflow-auto bg-fill-1 p-4"
    >
      <img
        v-if="blobUrl"
        :src="blobUrl"
        :alt="currentFile.name"
        class="max-h-full max-w-full object-contain"
      />
    </div>

    <iframe
      v-else-if="currentFile.previewKind === 'pdf' && contentUrl"
      class="min-h-0 flex-1 border-0 bg-fill-1"
      :src="contentUrl"
      :title="`PDF preview: ${currentFile.name}`"
    />

    <footer
      v-if="hasMore || isTruncated || (isLoading && !!text)"
      class="flex flex-shrink-0 items-center justify-between gap-3 border-t border-line px-3 py-2 text-xs text-ink-2"
    >
      <span>{{ formatSize(loadedBytes) }} / {{ formatSize(totalBytes) }}</span>
      <span v-if="isTruncated">Preview limit reached</span>
      <button
        v-else-if="hasMore"
        class="rounded-md bg-fill-1 px-3 py-1.5 font-medium text-ink hover:bg-fill-2 disabled:opacity-50"
        type="button"
        :disabled="isLoading"
        @click="store.loadMore"
      >
        {{ isLoading ? 'Loading…' : 'Load more' }}
      </button>
    </footer>
  </aside>
</template>

<style scoped>
.file-preview-pane {
  position: fixed;
  inset: 0;
  z-index: 90;
  /* Full screen on mobile: keep the header (and its close button) below the status bar. */
  padding-top: env(safe-area-inset-top);
}

@media (min-width: 768px) {
  .file-preview-pane {
    padding-top: 0;
    position: absolute;
    inset: var(--shell-edge) var(--shell-edge) var(--shell-edge) auto;
    z-index: 40;
    height: auto;
    width: var(--file-preview-width);
    border-radius: var(--radius-2xl);
    /* Slides in from past the window edge and back out, as far as the workspace is
       revealed (--workspace-reveal on the layout root, one layout spring for the pane
       and the chat yielding to it). */
    opacity: var(--workspace-reveal, 1);
    transform: translateX(calc((1 - var(--workspace-reveal, 1)) * (100% + var(--shell-edge))));
  }

  .file-preview-pane.is-closing {
    pointer-events: none;
  }
}

.file-preview-markdown :deep(.file-preview-disabled-resource),
.file-preview-markdown :deep(.file-preview-disabled-link) {
  color: var(--ink-3);
  text-decoration: none;
}
</style>
