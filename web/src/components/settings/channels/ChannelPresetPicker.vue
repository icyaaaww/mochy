<template>
  <!-- 添加渠道, first: where the key came from. A known channel's page has its address
       and formats filled in; any other service is typed in full. -->
  <div class="ms-body">
    <p class="ms-lead">选你拿到 Key 的地方，地址和格式会自动填好。</p>

    <!-- While read, each group's cards are skeletons under its title, so nothing moves
         when they arrive. -->
    <template v-if="loading || store.presetsState === 'ready'">
      <section
        v-for="g in groups"
        :key="g.id"
        class="ms-group"
        :aria-labelledby="`pick-${g.id}`"
        :aria-busy="loading || undefined"
      >
        <div class="ms-group-head">
          <h3 :id="`pick-${g.id}`" class="ms-group-title">{{ g.title }}</h3>
        </div>
        <div v-if="loading" class="ms-pick-grid" aria-hidden="true">
          <div v-for="n in g.skeletons" :key="n" class="ms-pick">
            <span class="ms-skeleton h-8 w-8 rounded-lg" />
            <span class="min-w-0 flex-1 space-y-1.5">
              <span class="ms-skeleton h-3 w-3/5 rounded" />
              <span class="ms-skeleton h-2.5 w-4/5 rounded" />
            </span>
          </div>
        </div>
        <div v-else class="ms-pick-grid">
          <button
            v-for="p in g.presets"
            :key="p.id"
            type="button"
            class="ms-pick"
            @click="nav.open(['new', p.id])"
          >
            <ChannelAvatar :name="p.name" :preset-id="p.id" />
            <span class="min-w-0 flex-1">
              <span class="block truncate text-sm font-medium text-ink">{{ p.name }}</span>
              <span class="flex items-baseline gap-1.5 text-xs text-ink-2">
                <span class="min-w-0 truncate">{{ domain(p) }}</span>
                <span v-if="added.has(p.id)" class="ms-pick-added">已添加</span>
              </span>
            </span>
          </button>
        </div>
      </section>
    </template>

    <p v-else role="alert" class="ms-hint mx-2 mb-2 flex items-center gap-2">
      <span>常用渠道读取失败</span>
      <button type="button" class="ms-link" @click="store.loadPresets(true)">重试</button>
    </p>

    <section class="ms-group">
      <div class="ms-rows">
        <button type="button" class="ms-row" @click="nav.open(['new', 'custom'])">
          <span class="ms-avatar" aria-hidden="true"><Plus :size="16" /></span>
          <span class="ms-row-main">
            <span class="ms-row-title"><span>其他服务</span></span>
            <span class="ms-row-sub"><span>自己填写地址和接口格式</span></span>
          </span>
          <ChevronRight :size="16" class="ms-chevron" aria-hidden="true" />
        </button>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ChevronRight, Plus } from '@/shared/icons'
import { useProviderStore, type ChannelPreset, type ChannelPresetGroup } from '@/features/provider'
import { hostName } from '@/features/settings/channels/channelRules'
import ChannelAvatar from '../ui/ChannelAvatar.vue'
import { useSettingsNav } from '../useSettingsNav'

const nav = useSettingsNav()
const store = useProviderStore()
void store.loadPresets()

const loading = computed(() => ['idle', 'loading'].includes(store.presetsState))

// Each group, and how many cards stand for it while the list is read.
const shape: Record<ChannelPresetGroup, { title: string; skeletons: number }> = {
  relay: { title: '中转与聚合', skeletons: 3 },
  cn: { title: '国内厂商', skeletons: 5 },
  intl: { title: '海外厂商', skeletons: 4 },
}
const groups = computed(() =>
  (Object.keys(shape) as ChannelPresetGroup[])
    .map((id) => ({ id, ...shape[id], presets: store.presets.filter((p) => p.group === id) }))
    .filter((g) => loading.value || g.presets.length)
)
// Where its keys are made, for checking where the key came from: aistudio.google.com,
// platform.deepseek.com; the API's own host only when no such page is known.
const domain = (p: ChannelPreset) => hostName(p.links.apiKey ?? p.links.console ?? p.baseUrl)
// One already added can be added again (another key), named with a number.
const added = computed(
  () => new Set(store.providers.map((p) => p.presetId).filter((id): id is string => !!id))
)
</script>

<style scoped>
.ms-pick-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
@container (min-width: 560px) {
  .ms-pick-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
.ms-pick {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 60px;
  padding: 10px;
  border-radius: 12px;
  text-align: left;
  background: var(--fill-1);
  transition: background-color 150ms;
}
button.ms-pick:hover {
  background: var(--fill-2);
}
.ms-pick:focus-visible {
  outline: 2px solid var(--mark);
  outline-offset: 2px;
}
.ms-pick-added {
  flex-shrink: 0;
  margin-left: auto;
  font-size: var(--text-label-sm);
  line-height: var(--text-label-sm--line-height);
}
</style>
