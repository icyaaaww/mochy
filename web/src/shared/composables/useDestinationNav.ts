import { computed, type Ref } from 'vue'
import { useRoute, useRouter, type LocationQuery, type RouteLocationRaw } from 'vue-router'
import { backInApp } from './useNativeTraversal'

/** The tabs of the old single 模型与 Agent page; old links (?tab=) still arrive with them. */
export type ModelsTab = 'models' | 'providers' | 'agents'
// Settings is a master-detail page: the bare route is the list, an optional
// :section param drills into one detail pane, and the sections that have pages of
// their own (a channel, its models) address them by the path segments after it.
export type SettingsSection =
  | 'account'
  | 'features'
  | 'display'
  | 'channels'
  | 'models'
  | 'agents'
  | 'search'
  | 'devices'
  | 'usage'
// Single source of truth for valid settings sections, read through sectionOfParam.
const SETTINGS_SECTIONS: readonly SettingsSection[] = [
  'account',
  'features',
  'display',
  'channels',
  'models',
  'agents',
  'search',
  'devices',
  'usage',
]

/** A route's settings section, or '' for none (the settings list, or any other value). */
export const sectionOfParam = (s: unknown): SettingsSection | '' =>
  SETTINGS_SECTIONS.includes(s as SettingsSection) ? (s as SettingsSection) : ''
/** A route's path below the section, as segments; [] at the section's own page. */
export const subOfParam = (sub: unknown): string[] =>
  Array.isArray(sub) ? sub : typeof sub === 'string' && sub ? [sub] : []

const TAB_SECTIONS: Record<ModelsTab, SettingsSection> = {
  models: 'models',
  providers: 'channels',
  agents: 'agents',
}
/** The section an old 模型与 Agent tab now is. */
export const sectionOfTab = (tab: unknown): SettingsSection =>
  TAB_SECTIONS[tab as ModelsTab] ?? 'models'

/** A settings page: its section and the path below it, e.g. ('channels', id, 'models'). */
export const settingsLocation = (section?: SettingsSection | '', ...sub: string[]) =>
  ({ name: 'settings', params: { section: section ?? '', sub } }) satisfies RouteLocationRaw

/**
 * An old link into the single 模型与 Agent page (`models?tab=…`): where it is now, the
 * query's other keys kept. Undefined for any other settings address.
 */
export const legacySettingsRedirect = (to: {
  params: { section?: unknown }
  query: LocationQuery
}) => {
  if (to.params.section !== 'models' || to.query.tab === undefined) return undefined
  const { tab, ...query } = to.query
  return { ...settingsLocation(sectionOfTab(tab)), query, replace: true }
}

// Routing logic for non-chat "destination" pages (settings, model management)
// that overlay the content area while ChatLayout/chat state stays alive.
// Extracted from ChatLayout so the navigation invariants are unit-testable.
export function useDestinationNav(activeConversationId: Ref<string | null>) {
  const route = useRoute()
  const router = useRouter()

  const isSettings = computed(() => route.name === 'settings')
  // The active settings detail section, or '' on the settings list itself.
  const settingsSection = computed(() => sectionOfParam(route.params.section))
  // The page within the section, as path segments; [] at the section's own page.
  const settingsSub = computed(() => subOfParam(route.params.sub))
  // A "destination" is any non-chat content page overlaying the content area.
  const isDestination = computed(() => isSettings.value)

  // Leaving an overlay returns to the conversation underneath it (if one is open),
  // not always the list — the overlay was opened on top of a live chat. With no
  // open conversation it falls back to the list.
  const leaveDestination = () =>
    router.push(
      activeConversationId.value
        ? { name: 'conversation', params: { id: activeConversationId.value } }
        : { name: 'chat' }
    )

  // Gear acts as a toggle: tapping it while already in settings leaves (otherwise
  // a push to the same route is silently ignored and the page feels stuck).
  const toggleSettings = () =>
    isSettings.value ? leaveDestination() : router.push({ name: 'settings' })

  // Open a settings page: a section, or a page below it by its path (pushes a history
  // layer so a back gesture returns to where it was opened from). Leaving a section
  // returns to the list.
  const goToSettings = (section: SettingsSection, ...sub: string[]) =>
    router.push(settingsLocation(section, ...sub))
  const leaveSettingsSection = () => {
    if (router.options.history.state?.back) backInApp(router)
    else router.push({ name: 'settings' })
  }

  // (The old "selecting a conversation leaves the destination" watch lived here;
  // it now falls out of useConversationRoute's store→route sync, which routes any
  // active-id change straight to the conversation route, overlay left behind.)

  return {
    isSettings,
    isDestination,
    settingsSection,
    settingsSub,
    leaveDestination,
    toggleSettings,
    goToSettings,
    leaveSettingsSection,
  }
}
