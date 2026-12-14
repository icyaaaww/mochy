<script setup lang="ts">
import { computed } from 'vue'
import { FileText, Folder } from '@/shared/icons'
import type { FriendlySkillView } from './toolCallFriendly'

const props = defineProps<{
  skill: FriendlySkillView
}>()

const MAX_VISIBLE = 8

const visible = computed(() => props.skill.resources.slice(0, MAX_VISIBLE))
const hiddenCount = computed(() => props.skill.resources.length - visible.value.length)
</script>

<template>
  <div class="mt-2 space-y-1 text-xs">
    <div v-if="skill.directory" class="flex min-w-0 items-center gap-1.5 font-mono text-ink-soft">
      <Folder class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
      <span class="min-w-0 truncate" :title="skill.directory">{{ skill.directory }}</span>
    </div>
    <ul v-if="visible.length" class="space-y-0.5">
      <li
        v-for="file in visible"
        :key="file"
        class="flex min-w-0 items-center gap-1.5 pl-2.5 text-ink-soft"
      >
        <FileText class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
        <span class="min-w-0 truncate font-mono leading-4" :title="file">{{ file }}</span>
      </li>
      <li v-if="hiddenCount" class="pl-2.5 text-meta text-ink-3">还有 {{ hiddenCount }} 个文件</li>
    </ul>
  </div>
</template>
