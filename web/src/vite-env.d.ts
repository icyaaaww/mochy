/// <reference types="vite/client" />
/// <reference types="vite-plugin-pwa/client" />

declare const __COMMIT_HASH__: string

interface ImportMetaEnv {
  readonly VITE_ENABLE_CLIENT_EXECUTOR?: string
  readonly VITE_ALLOW_UNAUTHENTICATED_CLIENT_EXECUTOR?: string
}

declare module '*.vue' {
  import type { DefineComponent } from 'vue'
  const component: DefineComponent<object, object, unknown>
  export default component
}
