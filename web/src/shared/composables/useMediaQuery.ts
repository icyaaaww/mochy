import { onBeforeUnmount, onMounted, readonly, ref, type Ref } from 'vue'

/**
 * 响应式的 media query。
 *
 * 用法：
 *   const isMobile = useMediaQuery('(max-width: 767.98px)')
 *
 * - 组件挂载时创建 matchMedia 并监听 change
 * - 组件卸载时移除监听，避免泄漏
 */
export function useMediaQuery(query: string): Readonly<Ref<boolean>> {
  const canMatch = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
  const matches = ref(canMatch ? window.matchMedia(query).matches : false)

  let mql: MediaQueryList | null = null
  const handleChange = (event: MediaQueryListEvent) => {
    matches.value = event.matches
  }

  onMounted(() => {
    if (!canMatch) {
      return
    }

    mql = window.matchMedia(query)
    matches.value = mql.matches

    if (typeof mql.addEventListener === 'function') {
      mql.addEventListener('change', handleChange)
    } else {
      // 兼容极少数旧浏览器（Safari 老版本）
      ;(
        mql as unknown as {
          addListener: (listener: (event: MediaQueryListEvent) => void) => void
        }
      ).addListener(handleChange)
    }
  })

  onBeforeUnmount(() => {
    if (!mql) return

    if (typeof mql.removeEventListener === 'function') {
      mql.removeEventListener('change', handleChange)
    } else {
      ;(
        mql as unknown as {
          removeListener: (listener: (event: MediaQueryListEvent) => void) => void
        }
      ).removeListener(handleChange)
    }
    mql = null
  })

  return readonly(matches)
}
