<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'

const route = useRoute()
// `undetermined`: identity could not be confirmed (network), not a refusal.
const undetermined = computed(() => route.query.reason === 'undetermined')
</script>

<template>
  <div class="flex h-screen w-full items-center justify-center text-ink relative z-[1] bg-muted/20">
    <div
      class="rounded-xl border border-edge bg-background/70 px-8 py-10 text-center shadow-1"
      role="alert"
    >
      <p class="text-sm text-ink-2">403</p>
      <h1 class="mt-2 text-2xl font-semibold">
        {{ undetermined ? '暂时无法确认身份' : '需要管理员权限' }}
      </h1>
      <p class="mt-2 text-sm text-ink-2">
        {{
          undetermined
            ? '网络恢复后刷新页面重试。'
            : '会话开发分析仅对管理员开放，请联系管理员开通权限。'
        }}
      </p>
      <router-link
        to="/chat"
        class="mt-6 inline-flex items-center rounded-md bg-primary px-4 py-2 text-sm text-primary-foreground hover:bg-primary/90"
      >
        返回聊天
      </router-link>
    </div>
  </div>
</template>
