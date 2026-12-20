import { createRouter, createWebHistory } from 'vue-router'
import type { RouteLocationNormalized, NavigationGuardNext } from 'vue-router'
import { redirectToLogin, useAuth } from '@/features/auth'
import { hasLoginPair, restoreLoginReturn } from '@/shared/lib/loginReturn'
import { chatRoutes } from './chatRoutes'

const includeDevRoutes = import.meta.env.DEV || import.meta.env.VITE_ENABLE_DEV_ROUTES === 'true'

if (import.meta.env.VITE_ENABLE_AUTH === 'true') restoreLoginReturn()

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

    // 配对页挂载即消费链接，须等身份检查结束。登录返回时配对参数已从 URL 移入内存。
    const isPairingDestination =
      to.name === 'environments' || (to.name === 'settings' && to.params.section === 'devices')
    const pairing = isPairingDestination && (to.query.pair || hasLoginPair())
    if (isLoading.value || pairing) {
      const pending = initAuth(router.resolve(to.fullPath).href)
      if (isLoading.value || pairing) await pending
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
      redirectToLogin(router.resolve(to.fullPath).href)
      return
    }

    next()
  }
)

export default router
