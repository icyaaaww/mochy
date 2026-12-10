import { computed, ref, watch, type ComputedRef, type Ref } from 'vue'
import type { Message } from '@/features/chat/types'
import { useShareImageExport } from './useShareImageExport'

export type ShareExportTheme = 'light' | 'dark'

export interface UseSharePreviewOptions {
  showSharePreview: Ref<boolean>
  area: Ref<HTMLElement | null>
  displayMessages: ComputedRef<Message[]>
  conversationId: () => string | null | undefined
  isStreaming: () => boolean | undefined
  isDark: Ref<boolean>
}

export function useSharePreview(options: UseSharePreviewOptions) {
  const { showSharePreview, area, displayMessages, isDark } = options
  const shareSelectedIds = ref<Set<string>>(new Set())
  const shareExportTheme = ref<ShareExportTheme>('light')
  const shareExportThemeClass = computed(() => `chat-share-theme-${shareExportTheme.value}`)
  // The retries on the way (retrying, recovered, a switch) are left out unless asked
  // for; how a reply stopped is its outcome and always shows.
  const shareShowRetries = ref(false)
  const hasShareRetries = computed(() =>
    displayMessages.value.some((m) => m.trouble && m.trouble.state !== 'stopped')
  )
  const selectedShareMessages = computed(() =>
    displayMessages.value.filter((message) => shareSelectedIds.value.has(message.id))
  )
  const shareCropDummyMessage = computed<Message>(() => ({
    id: `share-crop-dummy-${options.conversationId() ?? 'chat'}`,
    conversationId: options.conversationId() ?? 'share-export',
    role: 'user',
    content: 'Share calibration message',
    timestamp: selectedShareMessages.value[0]?.timestamp ?? Date.now(),
    status: 'sent',
  }))
  const hasShareMessages = computed(() => displayMessages.value.length > 0)
  const selectedShareCount = computed(() => selectedShareMessages.value.length)
  const allShareSelected = computed(
    () => hasShareMessages.value && selectedShareCount.value === displayMessages.value.length
  )
  const {
    state: shareExportState,
    errorMessage: shareErrorMessage,
    exporting: isShareExporting,
    canExport: canExportShareImage,
    reset: resetShareStatus,
    download: handleShareDownload,
    copy: handleShareCopy,
  } = useShareImageExport({
    area,
    selectedCount: () => selectedShareCount.value,
  })
  const shareStatusText = computed(() => {
    if (shareExportState.value === 'rendering') return '正在生成 JPG...'
    if (shareExportState.value === 'copied') return 'JPG 已复制到剪贴板'
    if (shareExportState.value === 'downloaded') return 'JPG 已开始下载'
    if (shareExportState.value === 'shared') return '已打开系统保存面板'
    if (shareExportState.value === 'error') return shareErrorMessage.value
    if (!hasShareMessages.value) return '没有可分享的消息'

    const summary = `已选择 ${selectedShareCount.value} / ${displayMessages.value.length} 条`
    return options.isStreaming() ? `${summary} · 当前会使用已经显示的内容` : summary
  })

  const setShareExportTheme = (theme: ShareExportTheme) => {
    shareExportTheme.value = theme
    resetShareStatus()
  }

  const setAllShareMessagesSelected = (selected: boolean) => {
    shareSelectedIds.value = selected
      ? new Set(displayMessages.value.map((message) => message.id))
      : new Set()
    resetShareStatus()
  }

  const toggleShareRetries = () => {
    shareShowRetries.value = !shareShowRetries.value
    resetShareStatus()
  }

  const toggleShareMessage = (messageId: string) => {
    const next = new Set(shareSelectedIds.value)
    if (!next.delete(messageId)) next.add(messageId)
    shareSelectedIds.value = next
    resetShareStatus()
  }

  // From a message's menu: the preview opens with that message alone chosen.
  const openSharePreview = (messageIds: string[]) => {
    shareExportTheme.value = isDark.value ? 'dark' : 'light'
    shareShowRetries.value = false
    shareSelectedIds.value = new Set(messageIds)
    resetShareStatus()
    showSharePreview.value = true
  }

  const toggleSharePreview = () => {
    if (showSharePreview.value) {
      showSharePreview.value = false
      resetShareStatus()
      return
    }
    if (!hasShareMessages.value) return
    openSharePreview(displayMessages.value.map((message) => message.id))
  }

  watch(
    () => displayMessages.value.map((message) => message.id),
    (messageIds, previousMessageIds) => {
      if (!showSharePreview.value) return

      const availableIds = new Set(messageIds)
      const previousIds = new Set(previousMessageIds)
      const nextSelectedIds = new Set<string>()
      for (const id of shareSelectedIds.value) {
        if (availableIds.has(id)) nextSelectedIds.add(id)
      }
      for (const id of messageIds) {
        // Only newly arrived messages are selected automatically. A refresh or
        // streaming update must preserve messages the user explicitly excluded.
        if (!previousIds.has(id)) nextSelectedIds.add(id)
      }
      shareSelectedIds.value = nextSelectedIds
      resetShareStatus()
    },
    { deep: false }
  )

  return {
    shareSelectedIds,
    shareExportState,
    isShareExporting,
    canExportShareImage,
    handleShareDownload,
    handleShareCopy,
    shareExportTheme,
    shareExportThemeClass,
    shareShowRetries,
    hasShareRetries,
    selectedShareMessages,
    shareCropDummyMessage,
    hasShareMessages,
    selectedShareCount,
    allShareSelected,
    shareStatusText,
    setShareExportTheme,
    setAllShareMessagesSelected,
    toggleShareRetries,
    toggleShareMessage,
    toggleSharePreview,
    openSharePreview,
  }
}
