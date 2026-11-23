<template>
  <div v-if="creating || model" class="ms-body">
    <div v-if="model" class="ms-hero">
      <AgentAvatar :model-id="model.id" size="lg" :mark="false" class="ms-avatar-hero" />
      <div class="min-w-0 flex-1">
        <div class="ms-row-title !text-base !font-medium">
          <span>{{ model.name }}</span>
        </div>
        <div v-if="problem" class="ms-row-sub ms-warn">
          <AlertCircle :size="12" class="shrink-0" /><span
            >{{ problem }}，聊天中选择后无法发送</span
          >
        </div>
        <div v-else class="ms-row-sub">
          <span>{{ routes.length }} 个渠道 · 优先 {{ sendable[0]?.channelName }}</span>
        </div>
      </div>
    </div>

    <ModelRoutes v-if="model" :model="model" :world="world" />

    <section class="ms-group" aria-labelledby="model-info">
      <div class="ms-group-head"><h3 id="model-info" class="ms-group-title">信息</h3></div>
      <div class="ms-fields">
        <div class="ms-field">
          <label class="ms-label" :for="idField">模型 ID</label>
          <ModelIdInput
            :id="idField"
            v-model="draft.id"
            :readonly="!creating || !!createdId"
            :aria-invalid="(creating && !!idProblem && !!draft.id) || undefined"
            placeholder="example-model-1"
          />
          <p v-if="creating && draft.id && idProblem" class="ms-error">{{ idProblem }}</p>
          <p v-else class="ms-hint">
            {{
              creating
                ? '模型的通用 ID，用于匹配图标；各渠道可用自己的渠道内 ID 关联到此模型。'
                : '创建后不能修改。'
            }}
          </p>
        </div>
        <label class="ms-field">
          <span class="ms-label">名称</span>
          <input
            v-model="draft.name"
            class="ms-input surface-input"
            type="text"
            :placeholder="draft.id || 'Example Model 1'"
          />
        </label>
        <label class="ms-field">
          <span class="ms-label">上下文窗口</span>
          <input
            v-model.trim="draft.window"
            class="ms-input surface-input tabular-nums"
            type="text"
            autocomplete="off"
            placeholder="如 128K、1M"
            :aria-invalid="windowInvalid || undefined"
          />
          <p v-if="windowInvalid" class="ms-error">格式：128000、128K 或 1M</p>
          <p v-else class="ms-hint">
            {{
              windowTokens
                ? `${windowTokens.toLocaleString()} tokens，用于显示上下文用量。`
                : '留空时仅显示已用 token 数。'
            }}
          </p>
        </label>
        <label class="ms-field">
          <span class="ms-label">描述</span>
          <textarea
            v-model="draft.description"
            class="ms-input surface-input"
            rows="2"
            placeholder="用途简介，显示在模型菜单中"
          ></textarea>
        </label>
      </div>
    </section>

    <!-- A new model's channels, added with it: each checked one takes an ID of its own, the
         channel's closest to the model's ID first. The row toggles it; 更改 above the row's
         hit area picks another ID. -->
    <section v-if="creating && owned.length" class="ms-group" aria-labelledby="model-new-channels">
      <div class="ms-group-head">
        <h3 id="model-new-channels" class="ms-group-title tabular-nums">
          渠道 · 已选 {{ Object.keys(draft.picks).length }}/{{ owned.length }}
        </h3>
      </div>
      <div class="ms-rows" role="group" aria-labelledby="model-new-channels">
        <div
          v-for="p in owned"
          :key="p.id"
          class="ms-row ms-row-link !min-h-11"
          :class="!p.enabled && 'ms-row-dim'"
        >
          <button
            type="button"
            role="checkbox"
            class="ms-row-hit"
            :aria-checked="p.id in draft.picks"
            @click="togglePick(p)"
          >
            <span class="ms-check" :data-on="p.id in draft.picks" aria-hidden="true"
              ><Check v-if="p.id in draft.picks" :size="12"
            /></span>
            <ChannelAvatar :name="p.name" :base-url="p.baseUrl" :preset-id="p.presetId" small />
            <span class="ms-row-main">
              <span class="ms-row-title">
                <span>{{ p.name }}</span>
                <span v-if="!p.enabled" class="text-xs text-ink-2">未启用</span>
              </span>
              <template v-if="p.id in draft.picks">
                <span v-if="apiIdOf(p)" class="ms-row-sub">
                  <span class="shrink-0">渠道内 ID</span>
                  <AgentAvatar :model-id="apiIdOf(p)" size="xs" :mark="false" class="shrink-0" />
                  <span class="font-mono text-ink-2">{{ apiIdOf(p) }}</span>
                </span>
                <span v-if="channelIdProblem(p, apiIdOf(p))" class="ms-row-sub pick-problem">
                  <AlertCircle :size="12" class="shrink-0" /><span>{{
                    channelIdProblem(p, apiIdOf(p))
                  }}</span>
                </span>
              </template>
            </span>
          </button>
          <button
            v-if="p.id in draft.picks"
            type="button"
            class="ms-btn ms-btn-quiet pick-change"
            aria-haspopup="dialog"
            :aria-label="`更改 ${p.name} 的渠道内 ID`"
            @click="openSheet(p)"
          >
            更改
          </button>
        </div>
      </div>
      <p class="ms-group-note">
        勾选的渠道与模型一并添加；渠道内 ID 默认取渠道中与模型 ID 对应的一个，可点「更改」修改。
      </p>
      <ChannelIdSheet
        v-if="changing"
        :open="sheetOpen"
        :channel="changing"
        :model="target"
        :model-value="apiIdOf(changing)"
        :list="listed[changing.id]"
        @update:model-value="setPick"
        @retry="readList(changing, true)"
        @close="sheetOpen = false"
      />
    </section>

    <ThinkingLadderField
      ref="ladderField"
      v-model="draft.levels"
      :model-id="draft.id"
      :official="official"
      :creating="creating"
    />

    <section v-if="model" class="ms-group">
      <p v-if="removeError" role="alert" class="ms-error mx-2 mb-2">{{ removeError }}</p>
      <div class="ms-rows">
        <button type="button" class="ms-row ms-action ms-action-danger" @click="remove">
          <Trash2 :size="16" />删除模型
        </button>
      </div>
    </section>

    <!-- Channels apply at once on an existing model; the bar holds the fields below them. -->
    <SaveBar
      :shown="creating || dirty"
      :label="creating ? '添加模型' : '未保存的修改'"
      :message="blocker || (creating ? '' : '信息与思考档位有未保存的修改')"
      :error="error"
      :save-label="creating ? '添加' : '保存'"
      :cancel-label="creating ? '取消' : '放弃'"
      :disabled="!!blocker || saving"
      @save="save"
      @cancel="creating ? cancel() : reset()"
    />
  </div>

  <div v-else class="ms-body">
    <p class="px-3 py-8 text-center text-sm text-ink-3">
      {{ catalog.syncing ? '正在加载…' : '此模型不存在或已删除。' }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import { AlertCircle, Check, Trash2 } from '@/shared/icons'
import AgentAvatar from '@/components/chat/agent/AgentAvatar.vue'
import ModelIdInput from '../ui/ModelIdInput.vue'
import {
  channelIdProblem,
  fetchProviderModels,
  remoteModelsError,
  useModelCatalogStore,
  useProviderStore,
  type Provider,
} from '@/features/provider'
import { useAgentManagement } from '@/features/agent'
import { hostName } from '@/features/settings/channels/channelRules'
import {
  freeIds,
  modelIdProblem,
  parseWindow,
  routesFor,
  sendProblem,
  sendableRoutes,
  suggestedId,
  tokensLabel,
} from '@/features/settings/models/modelRules'
import { sameLadder, supersetLadder } from '@/features/settings/models/thinkingLadder'
import ChannelAvatar from '../ui/ChannelAvatar.vue'
import SaveBar from '../ui/SaveBar.vue'
import { confirmAction } from '../ui/confirm'
import { markCreated } from '../ui/useJustCreated'
import { useSettingsNav } from '../useSettingsNav'
import { useUnsavedGuard } from '../useUnsavedGuard'
import { errorText } from '../errorText'
import ChannelIdSheet, { type ChannelList } from './ChannelIdSheet.vue'
import ModelRoutes from './ModelRoutes.vue'
import ThinkingLadderField from './ThinkingLadderField.vue'
import { useFreshModelWorld } from './useFreshModelWorld'

const props = defineProps<{ id?: string }>()
const creating = computed(() => !props.id)

const nav = useSettingsNav()
const catalog = useModelCatalogStore()
const providerStore = useProviderStore()
const { agents, loadAgents } = useAgentManagement()
const world = useFreshModelWorld()
const model = computed(() => (props.id ? catalog.getModelById(props.id) : undefined))
const idField = useId()
onMounted(() => {
  void catalog.loadPresets()
  // The agents using a model are named when it is deleted; settings may open before chat.
  if (props.id && !agents.value.length) void loadAgents()
})

// --- The form: info and thinking wait for the save bar ---
const fromModel = () => ({
  id: model.value?.id ?? '',
  name: model.value?.name ?? '',
  window: tokensLabel(model.value?.contextWindow),
  description: model.value?.description ?? '',
  // A new model starts from every word gateways take; an existing one from what it has.
  levels: creating.value
    ? [...supersetLadder]
    : model.value?.thinkingLevels
      ? [...model.value.thinkingLevels]
      : null,
  // A new model's channels: channel id → the ID typed for it, null while it takes the closest.
  picks: {} as Record<string, string | null>,
})
const draft = ref(fromModel())
const saved = ref(JSON.stringify(draft.value))
const reset = () => {
  draft.value = fromModel()
  saved.value = JSON.stringify(draft.value)
  error.value = ''
}
const dirty = computed(() => JSON.stringify(draft.value) !== saved.value)
// The model loads late, or changes elsewhere: the form follows it while nothing is typed.
watch(model, (m, before) => {
  if (m && (!before || !dirty.value)) reset()
})
// The model once created: a retry after a channel failed adds only the rest, never the
// model again.
const createdId = ref('')
const done = ref(false)
useUnsavedGuard(() => !done.value && dirty.value)
// 取消 on a new item is the choice to leave: nothing is asked.
const cancel = () => {
  done.value = true
  nav.up()
}
const error = ref('')
watch(draft, () => (error.value = ''), { deep: true })

// The official ladder: the model's own, or for a new one a built-in model's of that ID.
const official = computed(
  () =>
    model.value?.officialThinkingLevels ??
    catalog.presets.find((p) => p.id === draft.value.id)?.officialThinkingLevels ??
    null
)

const windowTokens = computed(() => parseWindow(draft.value.window))
const windowInvalid = computed(() => windowTokens.value === null)
// Once created (a channel failed to take it), the ID stands: the retry adds to that model.
const idProblem = computed(() =>
  creating.value && !createdId.value ? modelIdProblem(draft.value.id, catalog.models) : ''
)
const ladderField = ref<InstanceType<typeof ThinkingLadderField> | null>(null)
// What keeps it from being saved, said where the disabled button is; the field says why.
const blocker = computed(() => {
  if (creating.value && !draft.value.id) return '填写模型 ID 后可添加'
  if (idProblem.value || windowInvalid.value || !(ladderField.value?.valid() ?? true))
    return '请修正上方标红的项'
  if (pickedChannels.value.some((p) => channelIdProblem(p, apiIdOf(p))))
    return '请修正所选渠道的渠道内 ID'
  return ''
})

const saving = ref(false)
const save = () => (creating.value ? create() : update())

const fields = () => ({
  name: draft.value.name.trim() || draft.value.id,
  description: draft.value.description,
  contextWindow: windowTokens.value ?? undefined,
})
const update = async () => {
  const m = model.value!
  saving.value = true
  try {
    const levels = draft.value.levels
    await catalog.updateModel(m.id, {
      ...fields(),
      // 0 clears the window.
      contextWindow: windowTokens.value ?? 0,
      ...(sameLadder(levels, m.thinkingLevels) ? {} : { thinkingLevels: levels }),
    })
    reset()
  } catch (err) {
    error.value = errorText('未能保存', err)
  } finally {
    saving.value = false
  }
}

const boundTo = new Set<string>()
const create = async () => {
  const d = draft.value
  saving.value = true
  try {
    if (!createdId.value) {
      await catalog.addModel(d.id, { ...fields(), thinkingLevels: d.levels })
      createdId.value = d.id
    }
  } catch (err) {
    saving.value = false
    return (error.value = errorText('未能添加模型', err))
  }
  const failed: string[] = []
  for (const p of pickedChannels.value) {
    if (boundTo.has(p.id)) continue
    try {
      await providerStore.attach(p.id, apiIdOf(p), d.id)
      boundTo.add(p.id)
    } catch {
      failed.push(p.name)
    }
  }
  saving.value = false
  if (failed.length) {
    error.value = `模型已添加，未能添加到 ${failed.join('、')}，可重试`
    return
  }
  done.value = true
  markCreated(createdId.value)
  nav.up()
}

// --- Channels serving it ---
const routes = computed(() => (props.id ? routesFor(world.value, props.id) : []))
const sendable = computed(() => (props.id ? sendableRoutes(world.value, props.id) : []))
const problem = computed(() => (props.id ? sendProblem(world.value, props.id) : ''))

// --- A new model's channels ---
// The user's channels in the channel list's order, the disabled ones included.
const owned = computed(() => world.value.entries.flatMap((e) => (e.provider ? [e.provider] : [])))
const pickedChannels = computed(() =>
  creating.value ? owned.value.filter((p) => p.id in draft.value.picks) : []
)
// What a channel lists, read when it is first checked; one it cannot read lists nothing.
const listed = reactive<Record<string, ChannelList>>({})
const readList = async (p: Provider, again = false) => {
  if ((p.id in listed && !again) || !hostName(p.baseUrl)) return
  listed[p.id] = { ids: [], loading: true, error: null }
  const list = listed[p.id]!
  try {
    // Read by the server with the channel's stored key, from where it sends.
    list.ids = (await fetchProviderModels({ providerId: p.id, channelId: p.channelId })).map(
      (m) => m.id
    )
  } catch (err) {
    // Its unlinked IDs and the model's own ID are still offered, and any ID can be typed.
    list.error = remoteModelsError(err)
  } finally {
    list.loading = false
  }
}
const target = computed(() => ({
  id: draft.value.id,
  name: draft.value.name.trim() || draft.value.id,
}))
const free = (p: Provider) => freeIds(p, listed[p.id]?.ids ?? [])
const apiIdOf = (p: Provider) =>
  (draft.value.picks[p.id] ?? suggestedId(free(p), target.value)).trim()
const togglePick = (p: Provider) => {
  if (p.id in draft.value.picks) delete draft.value.picks[p.id]
  else {
    draft.value.picks[p.id] = null
    void readList(p)
  }
}
// The channel whose ID the sheet changes; kept once it closes, so it can close as it opened.
const changing = ref<Provider | null>(null)
const sheetOpen = ref(false)
const openSheet = (p: Provider) => {
  changing.value = p
  sheetOpen.value = true
}
const setPick = (id: string) => {
  if (changing.value) draft.value.picks[changing.value.id] = id
}

// --- Delete: its channel IDs stay, unlinked ---
const removeError = ref('')
const remove = async () => {
  const m = model.value!
  const channels = providerStore.providers.filter((p) => p.bindings.some((b) => b.modelId === m.id))
  const users = agents.value.filter((a) => a.model === m.id)
  const parts: string[] = []
  if (channels.length) parts.push(`${channels.length} 个渠道中关联此模型的 ID 将保留为未关联`)
  if (users.length)
    parts.push(`${users.map((a) => a.name).join('、')} 使用此模型，删除后需重新选择`)
  const ok = await confirmAction({
    title: `删除「${m.name}」？`,
    body: parts.length ? `${parts.join('；')}。` : '此模型未配置渠道，也未被 Agent 使用。',
    confirm: '删除模型',
    danger: true,
  })
  if (!ok) return
  removeError.value = ''
  done.value = true
  try {
    await catalog.removeModel(m.id)
    // The server keeps the model's channel IDs, unlinked: the channels are read again.
    await providerStore.loadFromApi()
    nav.up()
  } catch (err) {
    done.value = false
    removeError.value = errorText('未能删除模型', err)
  }
}
</script>

<style scoped>
/* 更改 sits above the row's hit area, as a row's switch does. */
.pick-change {
  position: relative;
  z-index: 1;
  flex-shrink: 0;
  min-height: 28px;
  padding: 0 10px;
  font-size: 12px;
}
.pick-problem {
  color: var(--danger-ink);
}
</style>
