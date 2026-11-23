import { chatApiClient } from '@/shared/api/base'

export type SearchMethod = 'auto' | 'model' | 'provider'
export type FetchMethod = 'auto' | 'direct' | 'provider'

/** A user's web search and fetch settings as the server holds them. Keys never come back, only whether one is saved. */
export interface SearchSettings {
  method: SearchMethod
  /** The model that searches under 模型搜索, by its id; '' is the conversation's own model. */
  model: string
  /** The hosted search provider chosen; '' while none is. */
  provider: string
  fetch_method: FetchMethod
  /** The hosted fetch provider chosen; '' while none is. */
  fetch_provider: string
  /** Per provider: whether the user has saved a key for it. One key serves a provider for search and fetch. */
  keys: Record<string, boolean>
  /** The provider the deployment searches with by default; '' when it has none. */
  deployment: string
  /** The provider the deployment fetches with by default; '' when it has none. */
  deployment_fetch: string
  /** The search providers offered, in the order shown. */
  providers: string[]
  /** The fetch providers offered, in the order shown. */
  fetch_providers: string[]
}

/** The whole choice, plus only the keys to change: a key saves it, '' clears it, the rest stay. */
export interface SearchSettingsUpdate {
  method: SearchMethod
  model: string
  provider: string
  fetch_method: FetchMethod
  fetch_provider: string
  keys?: Record<string, string>
}

// Reached under /api/ so cloud reverse proxies, CORS and the dev proxy all route it as API.
const PATH = '/api/tools/web-settings'

export const fetchSearchSettings = async (): Promise<SearchSettings> =>
  (await chatApiClient.get<SearchSettings>(PATH)).data

export const updateSearchSettings = async (body: SearchSettingsUpdate): Promise<SearchSettings> =>
  (await chatApiClient.put<SearchSettings>(PATH, body)).data
