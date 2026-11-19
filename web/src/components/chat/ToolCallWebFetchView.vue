<script setup lang="ts">
import { computed } from 'vue'
import ToolCallFavicon from './ToolCallFavicon.vue'
import type { FriendlyWebFetchView } from './toolCallFriendly'

const props = defineProps<{
  webFetch: FriendlyWebFetchView
  isRunning?: boolean
}>()

const pageName = computed(
  () => props.webFetch.title || props.webFetch.host || props.webFetch.url || '正在读取网页...'
)
</script>

<template>
  <div class="mt-2 space-y-1 text-xs">
    <div class="flex min-w-0 items-center gap-1.5">
      <ToolCallFavicon :favicon="webFetch.favicon" :host="webFetch.host" />
      <a
        v-if="webFetch.url"
        :href="webFetch.url"
        target="_blank"
        rel="noreferrer"
        class="min-w-0 truncate text-ink-soft underline-offset-2 hover:underline"
      >
        {{ pageName }}
      </a>
      <span v-else class="text-ink-3">{{ pageName }}</span>
    </div>

    <div
      v-if="webFetch.prompt"
      class="rounded-sm bg-fill-1 px-2 py-1 text-xs leading-relaxed text-ink-3 [overflow-wrap:anywhere]"
    >
      {{ webFetch.prompt }}
    </div>

    <div v-if="webFetch.noContent" class="py-1 text-meta text-ink-3">
      这个网页没有可显示的返回内容。
    </div>

    <div v-else-if="webFetch.excerpt" class="rounded-sm bg-fill-1 px-2 py-1.5">
      <p class="line-clamp-4 whitespace-pre-wrap text-xs leading-relaxed text-ink-soft">
        {{ webFetch.excerpt }}
      </p>
    </div>
  </div>
</template>
