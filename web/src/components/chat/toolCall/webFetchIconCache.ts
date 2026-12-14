import type { InjectionKey, Ref } from 'vue'

export const webFetchIconCacheBustKey: InjectionKey<Ref<string>> = Symbol(
  'webFetchIconCacheBustKey'
)
