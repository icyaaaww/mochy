import { computed, onUnmounted, ref, type Ref } from 'vue'
import type { ChatHeaderNoticeItem, HeaderNotice } from './ChatHeaderNotice.vue'

/**
 * Single top capsule under the chat title bar, prioritized:
 * transient feedback > outage/stop-hold > persistent notice.
 */
export function useChatHeaderBanner(options: {
  isOffline: Ref<boolean>
  stopHeldUp: Ref<boolean>
  showSharePreview: Ref<boolean>
  headerNotice: Ref<HeaderNotice | null | undefined>
}) {
  const transientNotice = ref<ChatHeaderNoticeItem | null>(null)
  let transientNoticeTimer: ReturnType<typeof setTimeout> | undefined

  function clearNotice() {
    clearTimeout(transientNoticeTimer)
    transientNoticeTimer = undefined
    transientNotice.value = null
  }

  function showNotice(notice: ChatHeaderNoticeItem, durationMs = 2000) {
    clearTimeout(transientNoticeTimer)
    transientNotice.value = notice
    transientNoticeTimer = setTimeout(() => {
      transientNotice.value = null
    }, durationMs)
  }

  const showCopyResult = (result: 'copied' | 'failed') =>
    showNotice(
      {
        key: result,
        kind: result === 'copied' ? 'success' : 'error',
        message: result === 'copied' ? '已复制' : '复制失败',
        testId: 'message-copy-result',
      },
      1500
    )

  onUnmounted(() => clearTimeout(transientNoticeTimer))

  const headerBannerNotice = computed<ChatHeaderNoticeItem | null>(() => {
    if (transientNotice.value) return transientNotice.value
    if (options.isOffline.value || options.stopHeldUp.value) {
      return {
        key: 'connection',
        kind: 'connection',
        message: options.stopHeldUp.value
          ? '正在等待服务恢复并确认停止…'
          : '网络已断开，请检查网络连接',
      }
    }
    if (options.headerNotice.value && !options.showSharePreview.value) {
      return options.headerNotice.value
    }
    return null
  })

  return { headerBannerNotice, showNotice, clearNotice, showCopyResult }
}
