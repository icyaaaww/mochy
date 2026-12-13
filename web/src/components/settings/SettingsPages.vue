<template>
  <!-- A settings section with pages of its own: each page has the shared header and
       comes in as the app's settings navigation does: on a phone pushed over the page it
       came from, on a desktop pane cross-faded with a short drift. -->
  <div
    class="relative h-full min-h-0 overflow-hidden"
    :class="mobile ? 'settings-pages-mobile' : 'settings-pages-desktop'"
  >
    <Transition :name="transitionName" :css="!native">
      <div :key="page.key" class="settings-page">
        <PageHeader
          :title="page.title"
          :show-back="mobile || page.depth > 1"
          :back-label="page.depth > 1 ? page.backLabel : undefined"
          :safe-top="safeTop"
          @back="back"
        >
          <template v-if="page.add" #action>
            <button type="button" class="ms-btn ms-btn-quiet" @click="nav.open(page.add.to)">
              <Plus :size="14" />{{ page.add.label }}
            </button>
          </template>
        </PageHeader>
        <div class="relative min-h-0 flex-1 overflow-y-auto">
          <component :is="page.component" v-bind="page.props" />
        </div>
      </div>
    </Transition>
    <ConfirmDialog />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Plus } from '@/shared/icons'
import { useNativeTraversal } from '@/shared/composables/useNativeTraversal'
import PageHeader from './ui/PageHeader.vue'
import ConfirmDialog from './ui/ConfirmDialog.vue'
import { useSettingsNav } from './useSettingsNav'
import { useFeaturePages } from './features/pages'
import { useChannelPages } from './channels/pages'
import { useModelPages } from './models/pages'
import { useAgentPages } from './agents/pages'
import type { PageResolver } from './pages'
import './ui/settings.css'

const props = defineProps<{
  section: 'features' | 'channels' | 'models' | 'agents'
  sub: string[]
  mobile: boolean
  /** The page reaches the top of the screen: its header clears the status bar. */
  safeTop?: boolean
}>()
// The section's own page on a phone leaves the section: SettingsPanel's back.
const emit = defineEmits<{ (e: 'back'): void }>()

const nav = useSettingsNav()
// The parent keys this component by section, so the resolver is the section's for good.
const resolvers: Record<typeof props.section, () => PageResolver> = {
  features: useFeaturePages,
  channels: useChannelPages,
  models: useModelPages,
  agents: useAgentPages,
}
const resolve = resolvers[props.section]()
const page = computed(() => resolve(props.sub))

const back = () => (page.value.depth > 1 ? nav.up() : emit('back'))

// Up to an ancestor = back out; anything else = push in.
const direction = ref<'in' | 'out'>('in')
watch(
  () => props.sub,
  (next, prev) => {
    const up = next.length < prev.length && next.every((p, i) => p === prev[i])
    direction.value = up ? 'out' : 'in'
  }
)
const transitionName = computed(
  () => `${props.mobile ? 'settings-push' : 'settings-pane'}-${direction.value}`
)
// An OS back gesture already animated the page: land on it at once.
const native = useNativeTraversal()
</script>
