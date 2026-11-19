<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import ChatSidebar from '@/components/chat/ChatSidebar.vue'
import ActionToast from '@/components/ActionToast.vue'
import type { Conversation } from '@/features/chat'

const originalDark = document.documentElement.classList.contains('dark')
const dark = ref(originalDark)
watch(dark, (value) => document.documentElement.classList.toggle('dark', value))
const targetId = 'tree_demo_retry'
const makeConversations = (): Conversation[] =>
  ['项目讨论', '最近的会话', '旅行计划', '阅读笔记'].map((title, index) => ({
    id: index === 2 ? targetId : `tree_demo_retry_${index}`,
    title,
    pinned: index === 0,
    updatedAt: Date.now() - index * 3600000,
    unreadCount: 0,
    lastMessage: {
      id: `message_${index}`,
      conversationId: index === 2 ? targetId : `tree_demo_retry_${index}`,
      role: 'user',
      content: [
        '下周的安排已经整理好了',
        '这是一条会话预览',
        '周末想去哪里走走？',
        '记录今天读到的内容',
      ][index]!,
      timestamp: Date.now(),
    },
  }))
const conversations = ref(makeConversations())
const activeId = ref<string | null>(null)
const pendingId = ref<string | null>(null)
const error = ref('操作失败，请重试')
const status = ref('当前展示：操作失败后的提示样式')
const failNext = ref(true)
let timer: ReturnType<typeof setTimeout> | undefined

function simulatePin(id: string, pinned: boolean, fail = failNext.value) {
  if (pendingId.value) return
  const conversation = conversations.value.find((item) => item.id === id)
  if (!conversation) return
  const previous = conversation.pinned
  pendingId.value = id
  error.value = ''
  conversation.pinned = pinned
  status.value = '列表立即移动，正在等待保存结果…'
  timer = setTimeout(() => {
    if (fail) {
      conversation.pinned = previous
      error.value = '操作失败，请重试'
      status.value = '保存失败：恢复原来的位置，并显示顶部悬浮提示'
    } else {
      status.value = '保存成功：保留新位置，提示已清除'
    }
    pendingId.value = null
  }, 1300)
}
function play(fail: boolean) {
  const conversation = conversations.value.find((item) => item.id === targetId)
  if (conversation) simulatePin(targetId, !conversation.pinned, fail)
}
function simulateDelete(id: string, fail = failNext.value) {
  if (pendingId.value) return
  pendingId.value = id
  error.value = ''
  status.value = '正在等待删除结果…'
  timer = setTimeout(() => {
    if (fail) {
      error.value = '操作失败，请重试'
      status.value = '删除失败：保留会话，并显示顶部悬浮提示'
    } else {
      conversations.value = conversations.value.filter((item) => item.id !== id)
      if (activeId.value === id) activeId.value = null
      status.value = '删除成功'
    }
    pendingId.value = null
  }, 1300)
}
async function reset() {
  clearTimeout(timer)
  pendingId.value = null
  conversations.value = makeConversations()
  activeId.value = null
  error.value = ''
  await nextTick()
  error.value = '操作失败，请重试'
  status.value = '当前展示：操作失败后的提示样式'
}
onBeforeUnmount(() => {
  clearTimeout(timer)
  document.documentElement.classList.toggle('dark', originalDark)
})
</script>

<template>
  <ActionToast v-model:message="error" />
  <main class="min-h-screen overflow-y-auto bg-background text-foreground">
    <div class="mx-auto max-w-4xl px-5 py-8">
      <header class="mb-7">
        <h1 class="text-xl font-semibold">会话操作失败 · 演示</h1>
        <p class="mt-2 text-sm text-muted-foreground">
          使用当前会话列表组件，展示真实提示样式。这里只操作示例会话。
        </p>
      </header>
      <div class="flex flex-col gap-7 md:flex-row md:items-start">
        <section class="h-[560px] w-full shrink-0 md:w-[360px]" aria-label="会话列表预览">
          <ChatSidebar
            :conversations="conversations"
            :activities="{}"
            :active-id="activeId"
            :action-pending-id="pendingId"
            skip-enter-animation
            @select="activeId = $event"
            @pin="simulatePin"
            @delete="simulateDelete"
            @create="reset"
          />
        </section>
        <section class="flex flex-1 flex-col gap-5 pt-2" aria-label="演示控制">
          <div>
            <h2 class="font-medium">看提示出现的过程</h2>
            <p class="mt-2 text-sm leading-6 text-muted-foreground">
              点击下方按钮，观察“旅行计划”先移动，等待 1.3 秒后回退。失败卡片从页面顶部滑入，4
              秒后自动收起，不会挤动列表。
            </p>
          </div>
          <div class="flex flex-wrap gap-2">
            <button
              class="demo-button bg-primary text-primary-foreground"
              :disabled="!!pendingId"
              @click="play(true)"
            >
              播放失败过程
            </button>
            <button
              class="demo-button border border-border hover:bg-muted/50"
              :disabled="!!pendingId"
              @click="play(false)"
            >
              模拟重试成功
            </button>
            <button
              class="demo-button border border-border hover:bg-muted/50"
              :disabled="!!pendingId || !conversations.some((item) => item.id === targetId)"
              @click="simulateDelete(targetId, false)"
            >
              演示删除
            </button>
            <button class="demo-button border border-border hover:bg-muted/50" @click="reset">
              重置并显示提示
            </button>
          </div>
          <p class="min-h-12 text-sm leading-6" role="status">{{ status }}</p>
          <div class="flex flex-col gap-3 border-t border-border pt-4 text-sm">
            <label class="flex items-center gap-2"
              ><input v-model="dark" type="checkbox" class="accent-primary" />深色模式</label
            >
            <label class="flex items-center gap-2"
              ><input
                v-model="failNext"
                type="checkbox"
                class="accent-primary"
              />手动操作时模拟失败</label
            >
            <p class="text-muted-foreground">
              也可以左滑会话操作。右侧按钮仅用于演示，正式列表内没有重试按钮。
            </p>
          </div>
        </section>
      </div>
    </div>
  </main>
</template>

<style scoped>
.demo-button {
  border-radius: var(--radius-lg);
  padding: 0.5rem 0.75rem;
  font-size: 0.875rem;
  transition: background-color 150ms ease;
}
.demo-button:disabled {
  cursor: wait;
  opacity: 0.5;
}
</style>
