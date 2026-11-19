<script setup lang="ts">
import { computed, ref } from 'vue'
import { X } from '@/shared/icons'
import type { DraftConfig, ToolOption } from '@/features/agent/sessionTypes'
import ModelAvatar from '../ModelAvatar.vue'
import { thinkingSummary } from '@/features/agent/thinking'
const props = defineProps<{
  config: DraftConfig
  currentName: string
  isSaved: boolean
  modified: boolean
  models: { id: string; name: string }[]
  tools: ToolOption[]
  saving: boolean
  error: string
}>()
const emit = defineEmits<{ save: [name: string, update: boolean] }>()
const dialog = ref<HTMLDialogElement>()
const name = ref('')
const action = ref('new')
const modelName = computed(
  () => props.models.find((m) => m.id === props.config.model)?.name || props.config.model
)
function open() {
  name.value = props.isSaved ? props.currentName : ''
  action.value = props.isSaved && props.modified ? 'update' : 'new'
  dialog.value?.showModal()
}
function close() {
  dialog.value?.close()
}
function dismiss() {
  if (!props.saving) close()
}
function submit() {
  if (!props.saving && name.value.trim())
    emit('save', name.value.trim(), props.isSaved && action.value === 'update')
}
defineExpose({ open, close })
</script>
<template>
  <dialog
    ref="dialog"
    class="save-agent-dialog workspace-popover"
    @click="$event.target === dialog && dismiss()"
    @cancel="props.saving && $event.preventDefault()"
  >
    <form @submit.prevent="submit">
      <div class="dialog-title">
        <h2>{{ isSaved ? '保存 Agent' : '给这个 Agent 起个名字' }}</h2>
        <button type="button" aria-label="关闭保存" @click="dismiss"><X :size="17" /></button>
      </div>
      <p class="dialog-subtitle">
        {{
          isSaved
            ? '修改只在当前会话中生效，保存后下次也能使用。'
            : '保存当前模型、思考选项、能力和指令，下次可以直接选用。'
        }}
      </p>
      <label for="agent-name">名称</label
      ><input
        id="agent-name"
        v-model="name"
        class="surface-input"
        autofocus
        required
        maxlength="40"
        placeholder="例如：我的资料助手"
      />
      <div class="config-summary">
        <div>
          <ModelAvatar
            :avatars="config.model ? [{ type: 'model', id: config.model }] : []"
            size="message"
            class="shrink-0"
          /><strong>{{ modelName }}</strong
          ><span class="config-thinking">{{ thinkingSummary(config.thinking) }}</span>
        </div>
        <p>
          {{
            props.tools
              .filter((t) => config.tools.includes(t.id))
              .map((t) => t.name)
              .join(' · ') || '未启用工具'
          }}
        </p>
        <p v-if="config.instruction">{{ config.instruction }}</p>
      </div>
      <div v-if="isSaved" class="save-actions">
        <label><input v-model="action" type="radio" value="update" />更新当前 Agent</label
        ><label><input v-model="action" type="radio" value="new" />另存为新 Agent</label>
      </div>
      <p v-if="error" role="alert" class="text-xs text-destructive mt-3">{{ error }}</p>
      <div class="dialog-footer">
        <button type="button" @click="dismiss">取消</button
        ><button
          type="submit"
          class="save-confirm"
          data-testid="confirm-save"
          :disabled="!name.trim() || saving"
        >
          {{ saving ? '保存中…' : action === 'update' ? '保存修改' : '保存 Agent' }}
        </button>
      </div>
    </form>
  </dialog>
</template>
<style scoped>
.save-agent-dialog {
  border-radius: 16px;
  padding: 23px;
  margin: auto;
  width: min(400px, calc(100vw - 32px));
  max-height: 85dvh;
  color: var(--ink);
}
.save-agent-dialog[open] {
  animation: agent-popover-reveal var(--motion-fade-duration) var(--motion-fade);
}
.save-agent-dialog::backdrop {
  background: hsl(var(--dialog-backdrop) / var(--dialog-backdrop-op));
  animation: agent-popover-reveal var(--motion-fade-duration) var(--motion-fade);
}
.dialog-title {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
}
.dialog-title h2 {
  font-size: var(--text-base);
  line-height: var(--text-base--line-height);
  font-weight: 500;
}
.dialog-title button {
  padding: 5px;
  border-radius: 50%;
  cursor: pointer;
}
.dialog-subtitle {
  font-size: var(--text-meta);
  line-height: 1.25rem;
  color: var(--ink-2);
  margin: 10px 0 22px;
}
form > label {
  display: block;
  font-size: var(--text-meta);
  margin-bottom: 8px;
  color: var(--ink-2);
  line-height: var(--text-meta--line-height);
}
#agent-name {
  width: 100%;
  padding: 10px 12px;
  border-radius: 8px;
  font-size: var(--text-xs);
}
.config-summary {
  padding: 13px;
  border: 1px solid var(--edge);
  border-radius: 9px;
  background: var(--fill-1);
  margin-top: 18px;
}
.config-summary > div {
  display: flex;
  align-items: center;
  gap: 8px;
}
.config-summary strong {
  font-size: var(--text-xs);
  font-weight: 500;
  line-height: var(--text-xs--line-height);
}
.config-thinking {
  margin-left: auto;
  font-size: var(--text-meta);
  color: var(--ink-2);
  line-height: var(--text-meta--line-height);
}
.config-summary p {
  font-size: var(--text-xs);
  line-height: 1.25rem;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  color: var(--ink-3);
  margin-top: 10px;
}
.save-actions {
  display: flex;
  gap: 18px;
  font-size: var(--text-xs);
  margin-top: 20px;
  line-height: var(--text-xs--line-height);
}
.save-actions label {
  display: flex;
  gap: 6px;
  align-items: center;
}
.save-actions input {
  accent-color: hsl(var(--primary));
}
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 23px;
}
.dialog-footer button {
  padding: 9px 14px;
  font-size: var(--text-xs);
  border-radius: 8px;
  cursor: pointer;
  background: var(--fill-1);
  transition:
    background-color 120ms ease,
    transform 120ms ease;
  line-height: var(--text-xs--line-height);
}
.dialog-footer button:hover {
  background: var(--fill-2);
}
.dialog-footer button:not(:disabled):active {
  transform: scale(0.98);
}
.dialog-footer .save-confirm {
  background: var(--accent-color);
  color: var(--on-accent);
}
.dialog-footer .save-confirm:hover {
  background: var(--accent-hover);
}
.dialog-footer .save-confirm:disabled {
  background: var(--fill-2);
  color: var(--ink-3);
  cursor: default;
}
@media (prefers-reduced-motion: reduce) {
  .save-agent-dialog[open],
  .save-agent-dialog::backdrop {
    animation: none;
  }
}
</style>
