<template>
  <!-- The channels a request for the model tries, in that order; changes apply at once.
       Dragging gives the model an order of its own; its IDs on disabled channels follow,
       dimmed, each with the switch that brings its channel back. -->
  <section class="ms-group" aria-labelledby="model-routes">
    <div class="ms-group-head">
      <h3 id="model-routes" class="ms-group-title">渠道 · 按顺序尝试</h3>
      <button
        v-if="addable.length && routes.length"
        type="button"
        class="ms-link"
        @click="picking = true"
      >
        添加到渠道
      </button>
    </div>
    <p v-if="error" role="alert" class="ms-error mx-2 mb-2">{{ error }}</p>

    <MotionList v-if="routes.length" class="ms-rows" data-reorder-list>
      <div
        v-for="(r, index) in routes"
        :key="keyOfRoute(r)"
        data-drag-item
        class="ms-row ms-row-link"
        :class="sortable && reorder.itemClass(index)"
      >
        <button
          v-if="sortable"
          type="button"
          class="ms-handle"
          data-reorder-handle
          :aria-label="`调整 ${r.channelName} 的顺序，当前第 ${index + 1} 位`"
          @pointerdown="reorder.onPointerDown($event, index)"
          @keydown="reorder.onHandleKey($event, index)"
        >
          <GripVertical :size="14" />
        </button>
        <button type="button" class="ms-row-hit" @click="openChannel(r.channelId)">
          <ChannelAvatar
            :name="r.channelName"
            :base-url="baseUrlOf(r.channelId)"
            :preset-id="presetOf(r.channelId)"
            :official="r.official"
            size="sm"
          />
          <span class="ms-row-main">
            <span class="ms-row-title">
              <span>{{ r.channelName }}</span>
              <span v-if="r.official && officialLabel(r.channelId)" class="ms-badge">{{
                officialLabel(r.channelId)
              }}</span>
            </span>
            <span class="ms-row-sub" :class="r.blocked && 'ms-warn'">
              <span v-if="r.blocked">{{ r.blocked }} · 将被跳过</span>
              <span v-else
                ><span class="font-mono">{{ r.apiModelId }}</span
                ><template v-if="r.format"> · {{ formatLabel(r.format) }}</template></span
              >
            </span>
          </span>
          <ChevronRight :size="16" class="ms-chevron" aria-hidden="true" />
        </button>
      </div>
    </MotionList>

    <!-- Not tried while their channel is off: shown dimmed, to turn the channel back on. -->
    <MotionList v-if="offBindings.length" class="ms-rows" :class="routes.length && 'mt-0.5'">
      <div
        v-for="{ provider: p, binding: b } in offBindings"
        :key="`${p.id}::${bindingKey(b)}`"
        class="ms-row ms-row-link ms-row-dim"
      >
        <span v-if="sortable" class="ms-handle invisible" aria-hidden="true" />
        <button type="button" class="ms-row-hit" @click="openChannel(p.id)">
          <ChannelAvatar :name="p.name" :base-url="p.baseUrl" :preset-id="p.presetId" size="sm" />
          <span class="ms-row-main">
            <span class="ms-row-title"
              ><span>{{ p.name }}（未启用）</span></span
            >
            <span class="ms-row-sub"
              ><span
                ><span class="font-mono">{{ bindingKey(b) }}</span
                ><template v-if="b.supportedFormats[0]">
                  · {{ formatLabel(b.supportedFormats[0]) }}</template
                ></span
              ></span
            >
          </span>
        </button>
        <button
          type="button"
          role="switch"
          class="ui-switch"
          :aria-checked="false"
          :aria-label="`启用 ${p.name}`"
          :disabled="switching.has(p.id)"
          @click="enable(p)"
        />
        <ChevronRight :size="16" class="ms-chevron" aria-hidden="true" />
      </div>
    </MotionList>

    <p v-if="sortable" class="ms-group-note">
      <template v-if="model.providerPriorityEnabled">
        此模型单独排序 ·
        <button type="button" class="ms-link" @click="followChannelOrder">恢复跟随渠道列表</button>
      </template>
      <template v-else>跟随渠道列表的顺序；拖动即为此模型单独排序。</template>
    </p>
    <!-- Nothing tried: the way to add one, under any IDs on disabled channels. -->
    <div v-else-if="!routes.length" class="ms-rows">
      <button
        v-if="addable.length"
        type="button"
        class="ms-row ms-action ms-action-add"
        @click="picking = true"
      >
        <Plus :size="16" />选择提供此模型的渠道
      </button>
      <button
        v-else-if="!providers.length"
        type="button"
        class="ms-row ms-action ms-action-add"
        @click="openChannel('new')"
      >
        <Plus :size="16" />请先添加渠道
      </button>
    </div>

    <BaseDialog
      :is-open="picking"
      max-width="md:max-w-sm"
      :labelledby="pickTitle"
      @close="picking = false"
    >
      <div class="px-3 pt-3 pb-4">
        <h3 :id="pickTitle" class="px-2 text-base font-medium text-ink">添加到渠道</h3>
        <p class="mt-1 mb-3 px-2 text-xs leading-5 text-ink-3">
          以此模型的 ID 添加到渠道，可在渠道详情中修改。
        </p>
        <p v-if="pickError" role="alert" class="ms-error mx-2 mb-2">{{ pickError }}</p>
        <div class="ms-rows">
          <button
            v-for="p in addable"
            :key="p.id"
            type="button"
            class="ms-row"
            :class="!p.enabled && 'ms-row-dim'"
            :disabled="adding"
            @click="addTo(p)"
          >
            <ChannelAvatar :name="p.name" :base-url="p.baseUrl" :preset-id="p.presetId" />
            <span class="ms-row-main">
              <span class="ms-row-title"
                ><span>{{ p.name }}</span></span
              >
              <span v-if="!p.enabled" class="ms-row-sub"><span>未启用</span></span>
            </span>
            <Plus :size="16" class="text-ink-3" />
          </button>
        </div>
      </div>
    </BaseDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, useId } from 'vue'
import { useRouter } from 'vue-router'
import { storeToRefs } from 'pinia'
import { ChevronRight, GripVertical, Plus } from '@/shared/icons'
import MotionList from '@/shared/ui/MotionList.vue'
import BaseDialog from '@/components/chat/BaseDialog.vue'
import {
  bindingKey,
  channelIdProblem,
  useModelCatalogStore,
  useOfficialChannelStore,
  useProviderStore,
  type CatalogModel,
  type Provider,
} from '@/features/provider'
import { settingsLocation } from '@/shared/composables/useDestinationNav'
import { formatLabel } from '@/features/settings/channels/channelRules'
import {
  keyOfRoute,
  priorityOf,
  routesFor,
  type ModelWorld,
} from '@/features/settings/models/modelRules'
import ChannelAvatar from '../ui/ChannelAvatar.vue'
import { useReorder } from '../ui/useReorder'
import { errorText } from '../errorText'

const props = defineProps<{ model: CatalogModel; world: ModelWorld }>()

const router = useRouter()
const catalog = useModelCatalogStore()
const providerStore = useProviderStore()
const { providers } = storeToRefs(providerStore)
const officials = useOfficialChannelStore()
const pickTitle = useId()

const routes = computed(() => routesFor(props.world, props.model.id))
const baseUrlOf = (id: string) => providers.value.find((p) => p.id === id)?.baseUrl
const presetOf = (id: string) => providers.value.find((p) => p.id === id)?.presetId
const officialLabel = (id: string) => officials.channels.find((c) => c.id === id)?.label
const openChannel = (id: string) => router.push(settingsLocation('channels', id))

// The user's channels in the channel list's order.
const owned = computed(() => props.world.entries.flatMap((e) => (e.provider ? [e.provider] : [])))
// Its IDs on channels that are off: not tried, so not among the routes.
const offBindings = computed(() =>
  owned.value
    .filter((p) => !p.enabled)
    .flatMap((p) =>
      p.bindings
        .filter((b) => b.modelId === props.model.id)
        .map((binding) => ({ provider: p, binding }))
    )
)

const error = ref('')

// --- Order: the channel list's until the first drag makes it the model's own ---
const sortable = computed(() => routes.value.length > 1)
const reorder = useReorder(
  (from, to) => {
    const list = [...routes.value]
    list.splice(to, 0, list.splice(from, 1)[0]!)
    void saveOrder(priorityOf(list))
  },
  () => routes.value.length
)
const saveOrder = async (priority: ReturnType<typeof priorityOf> | null) => {
  error.value = ''
  try {
    await catalog.setChannelOrder(props.model.id, priority)
  } catch (err) {
    error.value = errorText('未能保存顺序', err)
  }
}
const followChannelOrder = () => saveOrder(null)

// --- A disabled channel, back on ---
const switching = reactive(new Set<string>())
const enable = async (p: Provider) => {
  error.value = ''
  switching.add(p.id)
  try {
    await providerStore.setProviderEnabled(p.id, true)
  } catch (err) {
    error.value = errorText(`未能启用「${p.name}」`, err)
  } finally {
    switching.delete(p.id)
  }
}

// --- Added to a channel: under the model's own ID ---
const picking = ref(false)
const adding = ref(false)
const pickError = ref('')
// A channel already serving it is not offered, nor one whose same ID is another model's.
const addable = computed(() =>
  owned.value.filter(
    (p) =>
      !p.bindings.some((b) => b.modelId === props.model.id) && !channelIdProblem(p, props.model.id)
  )
)
const addTo = async (p: Provider) => {
  pickError.value = ''
  adding.value = true
  try {
    await providerStore.attach(p.id, props.model.id, props.model.id)
    picking.value = false
  } catch (err) {
    pickError.value = errorText(`未能添加到「${p.name}」`, err)
  } finally {
    adding.value = false
  }
}
</script>
