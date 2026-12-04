<template>
  <div v-if="creating || model" class="ms-body">
    <div v-if="model" class="ms-hero">
      <AgentAvatar :model-id="model.id" size="lg" :mark="false" class="ms-avatar-hero" />
      <div class="min-w-0 flex-1">
        <div class="ms-row-title">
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
        <div class="ms-field">
          <div class="flex items-center justify-between gap-2">
            <label class="ms-label" :for="windowField">上下文窗口</label>
            <button
              v-if="probeableChannels.length"
              type="button"
              class="ms-link inline-flex items-center gap-1"
              :disabled="probingLimits"
              @click="probeFromChannels"
            >
              <Loader2 v-if="probingLimits" :size="12" class="animate-spin" />
              <RefreshCw v-else :size="12" />
              {{ probingLimits ? '正在探测…' : '从已绑定渠道探测填充' }}
            </button>
          </div>
          <input
            :id="windowField"
            v-model.trim="draft.window"
            class="ms-input surface-input tabular-nums"
            type="text"
            autocomplete="off"
            placeholder="如 128K、1M"
            :aria-invalid="windowInvalid || undefined"
          />
          <p v-if="windowInvalid" class="ms-error">格式：128000、128K 或 1M</p>
          <p v-else-if="probeStatus" class="ms-hint" role="status">{{ probeStatus }}</p>
          <p v-else class="ms-hint">
            {{
              windowTokens
                ? `${windowTokens.toLocaleString()} tokens，用于上下文用量显示与自动压缩计算。`
                : '留空表示未知，聊天中仅显示已用 token 数，不触发主动压缩。'
            }}
          </p>
        </div>
        <div class="ms-field">
          <div class="flex items-center justify-between gap-2">
            <label class="ms-label" :for="compactionField">自动压缩阈值</label>
            <button
              type="button"
              class="ms-link compaction-auto-btn inline-flex items-center gap-1"
              :disabled="draft.compactionAuto"
              @click="useAutoCompaction"
            >
              <Check v-if="draft.compactionAuto" :size="12" />
              {{ draft.compactionAuto ? '已使用自动值' : '使用自动值' }}
            </button>
          </div>
          <input
            :id="compactionField"
            :value="compactionInputValue"
            class="ms-input surface-input tabular-nums"
            type="text"
            autocomplete="off"
            :placeholder="compactionPlaceholder"
            :aria-invalid="!!compactionProblem || undefined"
            @input="onCompactionInput(($event.target as HTMLInputElement).value)"
          />
          <p v-if="compactionProblem" class="ms-error">{{ compactionProblem }}</p>
          <p v-else class="ms-hint">{{ compactionHint }}</p>
        </div>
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
          class="ms-row ms-row-link ms-row-single"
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
            <ChannelAvatar :name="p.name" :base-url="p.baseUrl" :preset-id="p.presetId" size="sm" />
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
      <button type="button" class="ms-btn ms-btn-lg ms-btn-danger" @click="remove">
        <Trash2 :size="16" />删除模型
      </button>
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
import { AlertCircle, Check, Loader2, RefreshCw, Trash2 } from '@/shared/icons'
import AgentAvatar from '@/components/chat/agent/AgentAvatar.vue'
import ModelIdInput from '../ui/ModelIdInput.vue'
import {
  bindingKey,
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
  autoCompactionThreshold,
  compactionThresholdProblem,
  freeIds,
  modelIdProblem,
  parseWindow,
  routesFor,
  sendProblem,
  sendableRoutes,
  suggestedId,
  tokensInputValue,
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
const windowField = useId()
const compactionField = useId()
onMounted(() => {
  void catalog.loadPresets()
  // The agents using a model are named when it is deleted; settings may open before chat.
  if (props.id && !agents.value.length) void loadAgents()
})

// --- The form: info and thinking wait for the save bar ---
const fromModel = () => {
  const customThreshold =
    model.value?.compactionThreshold && model.value.compactionThreshold > 0
      ? model.value.compactionThreshold
      : 0
  return {
    id: model.value?.id ?? '',
    name: model.value?.name ?? '',
    window: tokensInputValue(model.value?.contextWindow),
    // Silent probed max_output; never exposed as a form input.
    maxOutput: model.value?.maxOutput,
    compactionAuto: customThreshold === 0,
    compactionCustom: customThreshold > 0 ? tokensInputValue(customThreshold) : '',
    description: model.value?.description ?? '',
    // A new model starts from every word gateways take; an existing one from what it has.
    levels: creating.value
      ? [...supersetLadder]
      : model.value?.thinkingLevels
        ? [...model.value.thinkingLevels]
        : null,
    // A new model's channels: channel id → the ID typed for it, null while it takes the closest.
    picks: {} as Record<string, string | null>,
  }
}
const draft = ref(fromModel())
const saved = ref(JSON.stringify(draft.value))
const probeStatus = ref('')
const reset = () => {
  draft.value = fromModel()
  saved.value = JSON.stringify(draft.value)
  error.value = ''
  probeStatus.value = ''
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
const autoThreshold = computed(() =>
  autoCompactionThreshold(windowTokens.value ?? undefined, draft.value.maxOutput)
)
const compactionProblem = computed(() =>
  compactionThresholdProblem(
    draft.value.compactionAuto,
    draft.value.compactionCustom,
    windowTokens.value
  )
)
const compactionInputValue = computed(() => {
  if (!draft.value.compactionAuto) return draft.value.compactionCustom
  return autoThreshold.value ? tokensLabel(autoThreshold.value) : ''
})
const compactionPlaceholder = computed(() => {
  if (autoThreshold.value) return `如 ${tokensLabel(autoThreshold.value)}`
  return '未知窗口，留空或输入如 160K'
})
const compactionHint = computed(() => {
  if (!draft.value.compactionAuto) {
    const parsed = parseWindow(draft.value.compactionCustom)
    return parsed
      ? `达到 ${parsed.toLocaleString()} tokens 时自动压缩上下文。`
      : '可输入具体 token 数，如 160K、450000。'
  }
  if (autoThreshold.value) {
    return `随窗口自动计算（${autoThreshold.value.toLocaleString()} tokens）；直接修改数值即可自定义。`
  }
  return '窗口未知，当前仅在溢出时被动压缩；也可直接输入自定义阈值。'
})
const onCompactionInput = (raw: string) => {
  const trimmed = raw.trim()
  if (!trimmed && !autoThreshold.value) {
    draft.value.compactionAuto = true
    draft.value.compactionCustom = ''
    return
  }
  draft.value.compactionAuto = false
  draft.value.compactionCustom = trimmed
}
const useAutoCompaction = () => {
  draft.value.compactionAuto = true
  draft.value.compactionCustom = ''
}
const compactionValueForSave = (): number => {
  if (draft.value.compactionAuto) return 0
  return parseWindow(draft.value.compactionCustom) ?? 0
}

// Bound user channels that can be probed for context_window / silent max_output.
const probeableChannels = computed(() => {
  if (creating.value) {
    return pickedChannels.value
      .filter((p) => hostName(p.baseUrl))
      .map((p) => ({ provider: p, apiId: apiIdOf(p) }))
  }
  if (!model.value) return []
  const out: { provider: Provider; apiId: string }[] = []
  for (const p of providerStore.providers) {
    if (!hostName(p.baseUrl)) continue
    const b = p.bindings.find((x) => x.modelId === model.value!.id)
    if (b) out.push({ provider: p, apiId: bindingKey(b) })
  }
  return out
})
const probingLimits = ref(false)
const probeFromChannels = async () => {
  if (probingLimits.value || !probeableChannels.value.length) return
  probingLimits.value = true
  probeStatus.value = ''
  try {
    for (const { provider, apiId } of probeableChannels.value) {
      try {
        const list = await fetchProviderModels({
          providerId: provider.id,
          channelId: provider.channelId,
        })
        const match =
          list.find((m) => m.id === apiId) ??
          list.find((m) => m.id.toLowerCase() === apiId.toLowerCase())
        if (match?.contextWindow) {
          draft.value.window = tokensInputValue(match.contextWindow)
          draft.value.maxOutput = match.maxOutput || undefined
          probeStatus.value = `已从「${provider.name}」填入 ${tokensLabel(match.contextWindow)}，点击保存生效。`
          return
        }
      } catch {
        // Try the next bound channel.
      }
    }
    probeStatus.value = '已绑定渠道未返回上下文窗口信息，可手动填写。'
  } finally {
    probingLimits.value = false
  }
}

// Once created (a channel failed to take it), the ID stands: the retry adds to that model.
const idProblem = computed(() =>
  creating.value && !createdId.value ? modelIdProblem(draft.value.id, catalog.models) : ''
)
const ladderField = ref<InstanceType<typeof ThinkingLadderField> | null>(null)
// What keeps it from being saved, said where the disabled button is; the field says why.
const blocker = computed(() => {
  if (creating.value && !draft.value.id) return '填写模型 ID 后可添加'
  if (
    idProblem.value ||
    windowInvalid.value ||
    compactionProblem.value ||
    !(ladderField.value?.valid() ?? true)
  )
    return '请修正上方标红的项'
  if (pickedChannels.value.some((p) => channelIdProblem(p, apiIdOf(p))))
    return '请修正所选渠道的渠道内 ID'
  return ''
})

const saving = ref(false)
const save = () => (creating.value ? create() : update())

const fields = () => {
  const sendMaxOutput = creating.value
    ? !!draft.value.maxOutput
    : draft.value.maxOutput !== model.value?.maxOutput
  return {
    name: draft.value.name.trim() || draft.value.id,
    description: draft.value.description,
    contextWindow: windowTokens.value ?? undefined,
    ...(sendMaxOutput ? { maxOutput: draft.value.maxOutput ?? 0 } : {}),
    compactionThreshold: compactionValueForSave(),
  }
}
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
  font-size: var(--text-xs);
}
.pick-problem {
  color: var(--danger-ink);
}
.compaction-auto-btn:disabled {
  color: var(--ink-3);
  font-weight: 400;
  cursor: default;
  text-decoration: none;
}
</style>
