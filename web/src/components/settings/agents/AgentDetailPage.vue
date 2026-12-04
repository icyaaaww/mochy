<template>
  <div v-if="creating || agent" class="ms-body">
    <div class="ms-hero">
      <AgentAvatar :model-id="draft.model || undefined" size="lg" class="ms-avatar-hero" />
      <div class="min-w-0 flex-1">
        <div class="ms-row-title">
          <span>{{ draft.name.trim() || '新 Agent' }}</span>
        </div>
        <div class="ms-row-sub">
          <span>{{ heroLine }}</span>
        </div>
      </div>
    </div>

    <section class="ms-group" aria-labelledby="agent-basic">
      <div class="ms-group-head"><h3 id="agent-basic" class="ms-group-title">基本</h3></div>
      <div class="ms-fields">
        <label class="ms-field">
          <span class="ms-label">名称</span>
          <input
            v-model="draft.name"
            class="ms-input surface-input"
            type="text"
            autocomplete="off"
            placeholder="代码助手"
            :aria-invalid="!!nameError || undefined"
          />
          <p v-if="nameError" class="ms-error">{{ nameError }}</p>
        </label>
        <label class="ms-field">
          <span class="ms-label">描述</span>
          <input
            v-model="draft.description"
            class="ms-input surface-input"
            type="text"
            placeholder="简要说明用途"
          />
          <p class="ms-hint">主 Agent 分派子任务时据此选择。</p>
        </label>
      </div>
    </section>

    <section class="ms-group" aria-labelledby="agent-model">
      <!-- The row picks another model; the link opens the chosen one's own page. -->
      <div class="ms-group-head">
        <h3 id="agent-model" class="ms-group-title">模型</h3>
        <button
          v-if="chosen"
          type="button"
          class="ms-link"
          data-testid="agent-model-settings"
          @click="openModel"
        >
          模型设置
        </button>
      </div>
      <div class="ms-rows">
        <button type="button" class="ms-row" aria-haspopup="dialog" @click="picking = true">
          <AgentAvatar :model-id="draft.model || undefined" size="lg" :mark="false" />
          <span class="ms-row-main">
            <span class="ms-row-title"
              ><span>{{ draft.model ? modelNameOf(world, draft.model) : '未选择模型' }}</span></span
            >
            <span v-if="problem" class="ms-row-sub ms-warn">
              <AlertCircle :size="12" class="shrink-0" /><span>{{ problem }}</span>
            </span>
            <span v-else class="ms-row-sub"
              ><span>优先 {{ sendable[0]?.channelName }}</span></span
            >
          </span>
          <span class="ms-row-value">{{ draft.model ? '更换' : '选择' }}</span>
          <ChevronRight :size="16" class="ms-chevron" aria-hidden="true" />
        </button>
      </div>
      <div class="ms-fields mt-3">
        <div class="ms-field">
          <span class="ms-label">思考</span>
          <template v-if="chosen && ladder.length">
            <ThinkingControl
              v-model="draft.thinking"
              inline
              :supported="ladder"
              :model-name="chosen.name"
            />
            <p class="ms-hint">档位取自模型的思考档位设置；点击灯泡切换自动。</p>
          </template>
          <p v-else-if="chosen" class="ms-hint">该模型无可选思考档位。</p>
          <p v-else class="ms-hint">选择模型后可设置思考档位。</p>
        </div>
      </div>
    </section>

    <section class="ms-group" aria-labelledby="agent-prompt">
      <div class="ms-group-head">
        <h3 id="agent-prompt" class="ms-group-title">系统提示词</h3>
        <span class="text-xs tabular-nums text-ink-3">{{ draft.system_prompt.length }} 字</span>
      </div>
      <div class="px-2">
        <textarea
          v-model="draft.system_prompt"
          class="ms-input surface-input !min-h-44 !p-3"
          rows="8"
          aria-labelledby="agent-prompt"
          placeholder="定义 Agent 的角色、工作方式与边界"
        ></textarea>
      </div>
    </section>

    <section class="ms-group" aria-labelledby="agent-tools">
      <div class="ms-group-head">
        <h3 id="agent-tools" class="ms-group-title tabular-nums">
          工具 · 已选 {{ toolsChosen }}/{{ registryTools.length }}
        </h3>
        <button v-if="registryTools.length" type="button" class="ms-link" @click="toggleAllTools">
          {{ allTools ? '全不选' : '全选' }}
        </button>
      </div>
      <div
        v-if="registryTools.length"
        class="agent-tools"
        role="group"
        aria-labelledby="agent-tools"
      >
        <button
          v-for="tool in registryTools"
          :key="tool"
          type="button"
          role="checkbox"
          class="ms-row ms-row-single"
          :aria-checked="draft.tools.includes(tool)"
          @click="toggle(draft.tools, tool)"
        >
          <span class="ms-check" :data-on="draft.tools.includes(tool)" aria-hidden="true"
            ><Check v-if="draft.tools.includes(tool)" :size="12"
          /></span>
          <span class="ms-row-main truncate font-mono text-code text-ink">{{ tool }}</span>
        </button>
      </div>
      <p v-else class="ms-group-note">暂无可用工具。</p>
      <div v-if="draft.tools.includes('image')" class="mt-3">
        <div class="ms-rows">
          <button
            type="button"
            class="ms-row"
            data-testid="agent-image-model-row"
            aria-haspopup="dialog"
            @click="pickingImageModel = true"
          >
            <span class="ms-row-main">
              <span class="ms-row-title"><span>画图模型</span></span>
              <span class="ms-row-sub">
                <span>{{
                  draft.image_model ? modelNameOf(world, draft.image_model) : '跟随上次选用'
                }}</span>
              </span>
            </span>
            <span class="ms-row-value">{{ draft.image_model ? '更换' : '选择' }}</span>
            <ChevronRight :size="16" class="ms-chevron" aria-hidden="true" />
          </button>
        </div>
      </div>
    </section>

    <section class="ms-group" aria-labelledby="agent-skills">
      <div class="ms-group-head">
        <h3 id="agent-skills" class="ms-group-title tabular-nums">
          技能 · 已选 {{ skillsChosen }}/{{ registrySkills.length }}
        </h3>
      </div>
      <div v-if="registrySkills.length" class="ms-rows" role="group" aria-labelledby="agent-skills">
        <button
          v-for="skill in registrySkills"
          :key="skill.name"
          type="button"
          role="checkbox"
          class="ms-row"
          :aria-checked="draft.skills.includes(skill.name)"
          @click="toggle(draft.skills, skill.name)"
        >
          <span class="ms-check" :data-on="draft.skills.includes(skill.name)" aria-hidden="true"
            ><Check v-if="draft.skills.includes(skill.name)" :size="12"
          /></span>
          <span class="ms-row-main">
            <span class="ms-row-title"
              ><span class="font-mono text-code">{{ skill.name }}</span></span
            >
            <span v-if="skill.description" class="ms-row-sub"
              ><span>{{ skill.description }}</span></span
            >
          </span>
        </button>
      </div>
      <p class="ms-group-note">
        {{
          registrySkills.length
            ? '勾选的技能由 Agent 按需加载；未勾选的技能对此 Agent 不可用。'
            : '暂无可用技能。'
        }}
      </p>
    </section>

    <section v-if="agent" class="ms-group">
      <p v-if="removeError" role="alert" class="ms-error mx-2 mb-2">{{ removeError }}</p>
      <button type="button" class="ms-btn ms-btn-lg ms-btn-danger" @click="remove">
        <Trash2 :size="16" />删除 Agent
      </button>
    </section>

    <SaveBar
      :shown="creating || dirty"
      :label="creating ? '添加 Agent' : '未保存的修改'"
      :message="blocker || (creating ? '' : '有未保存的修改')"
      :error="error"
      :save-label="creating ? '添加' : '保存'"
      :cancel-label="creating ? '取消' : '放弃'"
      :disabled="!!blocker || saving"
      @save="save"
      @cancel="creating ? cancel() : reset()"
    />
    <ModelPickerSheet
      v-model="draft.model"
      :open="picking"
      :world="world"
      :filter="isAgentPrimaryModel"
      @close="closePicker"
    />
    <ModelPickerSheet
      v-model="draft.image_model"
      :open="pickingImageModel"
      :world="world"
      title="选择画图模型"
      empty-label="跟随上次选用"
      empty-hint="使用会话能力面板最近选择的画图模型"
      :filter="outputsImage"
      @close="pickingImageModel = false"
    />
  </div>

  <div v-else class="ms-body">
    <p class="px-3 py-8 text-center text-sm text-ink-3">
      {{ isLoading || !loaded ? '正在加载…' : '此 Agent 不存在或已删除。' }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { AlertCircle, Check, ChevronRight, Trash2 } from '@/shared/icons'
import AgentAvatar from '@/components/chat/agent/AgentAvatar.vue'
import ThinkingControl from '@/components/chat/agent/ThinkingControl.vue'
import { agentConflictMessage, useAgentManagement, useAgentStore } from '@/features/agent'
import { ladderOf, type CatalogModel } from '@/features/provider'
import { outputsImage, supportsAgentTools } from '@/shared/models/imageCapabilities'
import { settingsLocation } from '@/shared/composables/useDestinationNav'
import { sendProblem, sendableRoutes } from '@/features/settings/models/modelRules'
import {
  agentSummary,
  draftOf,
  modelNameOf,
  nameProblem,
  requestOf,
} from '@/features/settings/agents/agentRules'
import SaveBar from '../ui/SaveBar.vue'
import { confirmAction } from '../ui/confirm'
import { markCreated } from '../ui/useJustCreated'
import { useSettingsNav } from '../useSettingsNav'
import { useUnsavedGuard } from '../useUnsavedGuard'
import { errorText } from '../errorText'
import { useFreshModelWorld } from '../models/useFreshModelWorld'
import ModelPickerSheet from './ModelPickerSheet.vue'

const props = defineProps<{ id?: string }>()
const creating = computed(() => !props.id)

const nav = useSettingsNav()
const router = useRouter()
const store = useAgentStore()
const {
  agents,
  isLoading,
  registryTools,
  registrySkills,
  loadAgents,
  loadRegistry,
  addAgent,
  editAgent,
  removeAgent,
} = useAgentManagement()
const world = useFreshModelWorld()
const agent = computed(() => agents.value.find((a) => a.id === props.id))

// The model picker. A link opens it by address (<id>/model), kept while it is open;
// closing it returns to the Agent's own address.
const picking = ref(false)
const pickingImageModel = ref(false)
const isAgentPrimaryModel = (m: CatalogModel) => supportsAgentTools(m) || m.id === draft.value.model
watch(
  () => nav.sheet.value[0] === 'model',
  (asked) => {
    if (asked) picking.value = true
  },
  { immediate: true }
)
const closePicker = () => {
  picking.value = false
  nav.closeSheet()
}
const loaded = ref(false)
onMounted(async () => {
  await Promise.all([loadAgents(), loadRegistry()])
  loaded.value = true
})

// --- The form: every field waits for the save bar ---
const fromAgent = () => draftOf(world.value, agent.value, store.defaultConfig)
const draft = ref(fromAgent())
const saved = ref(JSON.stringify(draft.value))
const baseVersion = ref<number | null>(agent.value?.version ?? null)
const baseMode = ref<'agent' | 'chat'>(agent.value?.mode ?? 'agent')
const error = ref('')
const reset = () => {
  const current = agent.value
  draft.value = fromAgent()
  saved.value = JSON.stringify(draft.value)
  baseVersion.value = current?.version ?? null
  baseMode.value = current?.mode ?? 'agent'
  error.value = ''
}
const dirty = computed(() => JSON.stringify(draft.value) !== saved.value)
// The agent, the defaults or the model list load late, or change elsewhere: the form
// follows them while nothing is typed. When dirty, baseVersion stays locked so saving
// against a newer server version triggers 409 conflict instead of overwriting.
watch(
  () => [JSON.stringify(fromAgent()), agent.value?.version, agent.value?.mode] as const,
  () => {
    if (!dirty.value) reset()
  }
)
watch(draft, () => (error.value = ''), { deep: true })
// Created or deleted: leaving drops nothing.
const done = ref(false)
useUnsavedGuard(() => !done.value && dirty.value)
// 取消 on a new item is the choice to leave: nothing is asked.
const cancel = () => {
  done.value = true
  nav.up()
}

const chosen = computed(() => world.value.catalog.find((m) => m.id === draft.value.model))
const openModel = () => router.push(settingsLocation('models', draft.value.model))
const ladder = computed(() => (chosen.value ? ladderOf(chosen.value) : []))
const problem = computed(() =>
  draft.value.model ? sendProblem(world.value, draft.value.model) : '未选择模型，请选择'
)
const sendable = computed(() => sendableRoutes(world.value, draft.value.model))

const heroLine = computed(() => {
  const d = draft.value
  const line = agentSummary(world.value, d)
  return d.skills.length ? `${line} · ${d.skills.length} 个技能` : line
})

// Counted against what the server offers now: a tool it no longer has is not one chosen.
const toolsChosen = computed(
  () => registryTools.value.filter((t) => draft.value.tools.includes(t)).length
)
const skillsChosen = computed(
  () => registrySkills.value.filter((s) => draft.value.skills.includes(s.name)).length
)
const allTools = computed(() => toolsChosen.value === registryTools.value.length)
const toggleAllTools = () => {
  draft.value.tools = allTools.value ? [] : [...registryTools.value]
}
const toggle = (list: string[], item: string) => {
  const at = list.indexOf(item)
  if (at >= 0) list.splice(at, 1)
  else list.push(item)
}

// --- Saving ---
const nameIssue = computed(() => nameProblem(draft.value.name, agents.value, props.id))
// An empty name is said by the save bar; a taken one where it is typed.
const nameError = computed(() => (draft.value.name.trim() ? nameIssue.value : ''))
// A model the list does not have (deleted) cannot be saved; while the list loads, it may.
const modelMissing = computed(
  () => !draft.value.model || (world.value.catalog.length > 0 && !chosen.value)
)
// What keeps it from being saved, said where the disabled button is.
const blocker = computed(() => {
  if (!draft.value.name.trim()) return creating.value ? '填写名称后可添加' : '名称不能为空'
  if (nameIssue.value) return nameIssue.value
  if (modelMissing.value) return '请选择模型'
  return ''
})

const saving = ref(false)
const save = async () => {
  saving.value = true
  error.value = ''
  try {
    const req = requestOf(draft.value)
    if (creating.value) {
      const created = await addAgent(req)
      done.value = true
      markCreated(created.id)
      nav.up()
    } else {
      if (baseVersion.value === null) {
        error.value = 'Agent 版本信息缺失，请刷新后重试'
        return
      }
      await editAgent(props.id!, { ...req, version: baseVersion.value, mode: baseMode.value })
      reset()
    }
  } catch (err) {
    done.value = false
    error.value =
      agentConflictMessage(err) ?? errorText(creating.value ? '未能添加 Agent' : '未能保存', err)
  } finally {
    saving.value = false
  }
}

// --- Delete ---
const removeError = ref('')
const remove = async () => {
  const a = agent.value!
  const version = a.version
  const ok = await confirmAction({
    title: `删除「${a.name}」？`,
    body: '删除后无法恢复。',
    confirm: '删除 Agent',
    danger: true,
  })
  if (!ok) return
  removeError.value = ''
  done.value = true
  try {
    await removeAgent(a.id, version)
    nav.up()
  } catch (err) {
    done.value = false
    removeError.value = errorText('未能删除 Agent', err)
  }
}
</script>

<style scoped>
.agent-tools {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 2px 8px;
}
</style>
