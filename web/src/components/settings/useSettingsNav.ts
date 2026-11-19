import { computed } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import {
  sectionOfParam,
  settingsLocation,
  subOfParam,
  type SettingsSection,
} from '@/shared/composables/useDestinationNav'
import { backInApp } from '@/shared/composables/useNativeTraversal'

/**
 * A sheet opened on a page by its address, after the page's own path: a channel's model
 * (channels/<id>/binding/<ID>) and an Agent's model picker (agents/<id>/model). The rest
 * of the path is the page.
 */
export const splitSheet = (section: SettingsSection | '', sub: string[]) => {
  const [id, kind] = sub
  const at =
    (section === 'channels' && kind === 'binding' && sub.length === 3) ||
    (section === 'agents' && kind === 'model' && sub.length === 2 && id !== 'new')
      ? 1
      : sub.length
  return { page: sub.slice(0, at), sheet: sub.slice(at) }
}

/** The settings page a route shows, a sheet on it not counted; other routes: their path. */
export const pageOfRoute = (route: { name?: unknown; path: string; params: object }) => {
  if (route.name !== 'settings') return route.path
  const { section, sub } = route.params as { section?: unknown; sub?: unknown }
  const s = sectionOfParam(section)
  return [s, ...splitSheet(s, subOfParam(sub)).page].join('/')
}

/**
 * Moving between a settings section's own pages: open one below the current page, or go
 * up to its parent. Going up from a page the parent opened steps back in the history,
 * so the page left does not stay behind as a forward entry; a page reached any other way
 * (a link, a reload) is replaced by its parent. A sheet opened by address keeps it while
 * open; closing it returns to the page's own address in the same entry.
 */
export function useSettingsNav() {
  const route = useRoute()
  const router = useRouter()

  const section = computed(() => sectionOfParam(route.params.section))
  const split = computed(() => splitSheet(section.value, subOfParam(route.params.sub)))
  /** The page's path below the section, a sheet on it not counted. */
  const sub = computed(() => split.value.page)
  /** The sheet open by address, e.g. ['binding', ID] or ['model']; [] for none. */
  const sheet = computed(() => split.value.sheet)

  /** A page of the current section, by its path below the section (a sheet's included). */
  const open = (path: string[], query?: LocationQueryRaw) =>
    router.push({ ...settingsLocation(section.value, ...path), query })

  /** The sheet opened by address is closed: the page's own address, no new entry. */
  const closeSheet = () => {
    if (sheet.value.length)
      void router.replace({ ...settingsLocation(section.value, ...sub.value), query: route.query })
  }

  /** Up one page within the section; the section's own page has no parent here. */
  const up = () => {
    if (!sub.value.length) return
    const parent = router.resolve(settingsLocation(section.value, ...sub.value.slice(0, -1)))
    if (router.options.history.state?.back === parent.fullPath) backInApp(router)
    else void router.replace(parent)
  }

  return { section, sub, sheet, open, closeSheet, up }
}
