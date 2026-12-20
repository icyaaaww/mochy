import type { RouteLocationNormalized, RouteRecordRaw } from 'vue-router'
import { legacySettingsRedirect, sectionOfTab } from '@/shared/composables/useDestinationNav'

// The chat app's routes: /chat and every destination ChatLayout renders under
// it. The main router and the experience replay frame both use this list, so a
// replayed navigation resolves exactly as it did for the user.
export const chatRoutes: RouteRecordRaw[] = [
  {
    path: '/chat',
    name: 'chat',
    component: () => import('@/layout/ChatLayout.vue'),
    meta: { requiresAuth: true }, // 需要认证
  },
  {
    // Each conversation is its own route so the browser history stack carries a
    // conversation layer — that's what lets a PWA's native back gesture / back
    // button (edge-swipe maps to history.back on both Android and iOS standalone)
    // step conversation→list instead of no-op'ing or exiting the app.
    //
    // ChatLayout is REUSED (not remounted) across /chat ↔ /chat/c/:id ↔ /chat/draft/:key
    // ↔ the /chat/* destinations because they all resolve to the same component and the
    // root <router-view> has no :key — so chat state and its watchers survive the
    // navigation. Nested under /chat/* for the same address-bar reason as below.
    path: '/chat/c/:id',
    name: 'conversation',
    component: () => import('@/layout/ChatLayout.vue'),
    meta: { requiresAuth: true },
  },
  {
    // A new conversation before its first message is admitted. The key is the
    // client's own (several drafts can be open at once); the server's 202 names the
    // branch, and this route is replaced by that conversation's.
    path: '/chat/draft/:key',
    name: 'draft',
    component: () => import('@/layout/ChatLayout.vue'),
    meta: { requiresAuth: true },
  },
  {
    // Full-canvas Environments destination (user machines, virtual workspaces, ephemeral sandboxes).
    path: '/chat/environments/:id?',
    name: 'environments',
    component: () => import('@/layout/ChatLayout.vue'),
    meta: { requiresAuth: true },
  },
  {
    // Full-canvas File Space destination (space:/ directory tree + inspector).
    path: '/chat/files/:path*',
    name: 'files',
    component: () => import('@/layout/ChatLayout.vue'),
    meta: { requiresAuth: true },
  },
  {
    // Legacy pairing & devices URL moved into the top-level Environments destination;
    // preserve ?pair= and any other query parameters across the redirect.
    path: '/chat/settings/devices',
    redirect: (to) => ({ name: 'environments', query: to.query }),
  },
  {
    // Settings reuses ChatLayout so the chat state/instance is preserved;
    // the layout swaps the content area to SettingsView based on route name.
    //
    // master-detail: the bare path is the list; the optional :section drills
    // into a detail pane (account | features | display | channels | …), and :sub
    // into that section's own pages (a channel, its models). Desktop renders
    // list+detail side by side; mobile renders the list in the sidebar and slides
    // the detail into the content area as its own history layer.
    //
    // Path is intentionally NESTED under /chat (not a sibling /settings): a
    // home-screen web-app shortcut keeps its address bar hidden only while the
    // URL path stays within the saved launch path's prefix. Sibling paths trip
    // iOS Safari into pinning the address bar permanently; /chat/* does not.
    //
    // ChatLayout loads the settings panes lazily, but a start on this route shows
    // them first: it resolves once they are loaded too, so they render with it.
    path: '/chat/settings/:section?/:sub*',
    name: 'settings',
    // The old single 模型与 Agent page's tabs are sections of their own now.
    beforeEnter: (to) => legacySettingsRedirect(to) ?? true,
    component: () =>
      Promise.all([
        import('@/layout/ChatLayout.vue'),
        import('@/components/chat/SettingsView.vue'),
        import('@/components/chat/SettingsList.vue'),
      ]).then(([layout]) => layout),
    meta: { requiresAuth: true },
  },
  {
    // The old standalone model-management page. Kept as a redirect so deep links
    // and the PWA navigateFallback stay valid: its ?tab names the section now.
    path: '/chat/models',
    redirect: (to) => {
      const { tab, ...query } = to.query
      return { name: 'settings', params: { section: sectionOfTab(tab), sub: [] }, query }
    },
  },
]

const chatRouteNames = new Set(chatRoutes.flatMap((route) => (route.name ? [route.name] : [])))

/** Whether `to` landed on one of the chat routes (redirects resolve first). */
export const isChatRoute = (to: { name?: RouteLocationNormalized['name'] | null }) =>
  to.name != null && chatRouteNames.has(to.name)
