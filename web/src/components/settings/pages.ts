import type { Component } from 'vue'

/** One page of a settings section that has pages of its own: 渠道, 模型, Agent. */
export interface SettingsPage {
  /** Tells pages apart: a new key is a new page, pushed or popped. */
  key: string
  title: string
  /** 1 for the section's own page, one more per level below it. */
  depth: number
  /** The parent page's name, for the back button's label. */
  backLabel?: string
  component: Component
  props?: Record<string, unknown>
  /** The header's action: a page below this one. */
  add?: { label: string; to: string[] }
}

/** A section's page for the path below the section. Called in setup: it may read stores. */
export type PageResolver = (sub: string[]) => SettingsPage
