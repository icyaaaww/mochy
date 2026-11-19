import { createRouter, createWebHistory } from 'vue-router'
import type { RouteLocationNormalized, NavigationGuardNext } from 'vue-router'
import { useAuth } from '@/features/auth'
import { getNavigation } from '@/shared/composables/useNavigation'
import { getRuntimeApiUrl } from '@/shared/api/base'
import { chatRoutes } from './chatRoutes'

const includeDevRoutes = import.meta.env.DEV || import.meta.env.VITE_ENABLE_DEV_ROUTES === 'true'

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/chat/experience',
      name: 'experience',
      component: () => import('@/layout/ExperienceLab.vue'),
      // With a backend: opens on the recording list.
      props: { remote: true },
      meta: { requiresAuth: true },
      // Recordings hold every user's raw traffic: admins only. Runs after the
      // global guard, so the identity is already known (cached or verified);
      // the backend enforces the same rule on every experience API.
      beforeEnter: () => {
        const { isAdmin, isUndetermined } = useAuth()
        if (isAdmin.value) return true
        return {
          name: 'forbidden',
          query: isUndetermined.value ? { reason: 'undetermined' } : {},
          replace: true,
        }
      },
    },
    {
      path: '/chat/forbidden',
      name: 'forbidden',
      component: () => import('@/layout/ForbiddenLayout.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/',
      name: 'home',
      redirect: '/chat',
    },
    ...chatRoutes,
    ...(includeDevRoutes
      ? [
          {
            path: '/dev/conversation-map',
            name: 'dev-conversation-map',
            component: () => import('@/pages/ConversationMapDemo.vue'),
          },
          {
            path: '/dev/ask-user',
            name: 'dev-ask-user',
            component: () => import('@/pages/AskUserQuestionDemo.vue'),
          },
          {
            path: '/dev/stream',
            name: 'dev-stream',
            component: () => import('@/pages/DevStreamDebug.vue'),
          },
          {
            path: '/dev/screenshot-lab',
            name: 'dev-screenshot-lab',
            component: () => import('@/pages/ScreenshotLab.vue'),
          },
          {
            path: '/dev/session-actions-demo',
            name: 'dev-session-actions-demo',
            component: () => import('@/pages/SessionActionsDemo.vue'),
          },
          {
            path: '/dev/provider-fallback-demo',
            name: 'dev-provider-fallback-demo',
            component: () => import('@/pages/ProviderFallbackDemo.vue'),
          },
          {
            path: '/dev/session-inbox-demo',
            name: 'dev-session-inbox-demo',
            component: () => import('@/pages/SessionInboxDemo.vue'),
          },
          {
            path: '/dev/machine-mount-demo',
            name: 'dev-machine-mount-demo',
            component: () => import('@/pages/MachineMountDemo.vue'),
          },
          {
            path: '/dev/tool-views-demo',
            name: 'dev-tool-views-demo',
            component: () => import('@/pages/ToolViewsDemo.vue'),
          },
          {
            path: '/dev/run-stop-demo',
            name: 'dev-run-stop-demo',
            component: () => import('@/pages/RunStopDemo.vue'),
          },
          {
            path: '/dev/async-tools-demo',
            name: 'dev-async-tools-demo',
            component: () => import('@/pages/AsyncToolsDemo.vue'),
          },
        ]
      : []),
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('@/layout/NotFoundLayout.vue'),
    },
  ],
})

// 全局导航守卫
router.beforeEach(
  async (
    to: RouteLocationNormalized,
    _from: RouteLocationNormalized,
    next: NavigationGuardNext
  ) => {
    const { isAuthenticated, isLoading, isUndetermined, initAuth, isAuthEnabled } = useAuth()

    // 如果认证被禁用，允许所有导航
    if (!isAuthEnabled.value) {
      next()
      return
    }

    // 首次导航：有缓存身份时 initAuth 同步进入乐观态（isLoading 立即为 false），
    // 首帧不等网络；只有本机从未确认过登录时才阻塞等待 /userinfo。
    if (isLoading.value) {
      const pending = initAuth()
      if (isLoading.value) await pending
    }

    // 检查路由是否需要认证
    const requiresAuth = to.matched.some((record) => record.meta.requiresAuth)

    // 认证态无法确认（网络/超时，非 401）：乐观放行，不跳登录。冷启动的瞬时网络
    // 抖动不应触发整页重登；若用户确实未登录，后续受保护 API 会返回真 401，
    // 由 onUnauthorized 兜底跳登录。
    if (requiresAuth && !isAuthenticated.value && isUndetermined.value) {
      next()
      return
    }

    if (requiresAuth && !isAuthenticated.value) {
      // 使用完整 URL 确保浏览器执行完整页面导航
      const navigation = getNavigation()
      const loginUrl = getRuntimeApiUrl('/api/auth/login')

      // 使用 replace 而不是 href 赋值，确保不会在历史记录中留下记录
      navigation.replace(loginUrl)

      // 不调用 next()，中止当前导航
      return
    }

    next()
  }
)

export default router
