<template>
  <!-- Advanced disclosure: collapsed summary chips fading smoothly on expand, Base-12 indented
       body containing context window (when not promoted), thinking ladder, and developer
       supplement instructions. -->
  <section class="adv-section" aria-label="高级设置">
    <div class="flex items-center gap-2">
      <button type="button" class="adv-bar" :aria-expanded="open" @click="open = !open">
        <ChevronRight :size="16" class="adv-chevron" aria-hidden="true" />
        <span class="adv-title">高级</span>
        <span class="adv-chips" :aria-hidden="open || undefined">
          <span
            v-if="!pureImage && !windowPromoted"
            :class="[windowDiffers ? 'ms-badge' : 'ms-chip', 'tabular-nums']"
          >
            窗口 {{ windowTokens ? tokensLabel(windowTokens) : '未知' }}
          </span>
          <span :class="ladderCustomized ? 'ms-badge' : 'ms-chip'">{{ ladderChipText }}</span>
          <span v-if="!pureImage" :class="instructionsCustomized ? 'ms-badge' : 'ms-chip'">
            {{ instructionsCustomized ? '已设补充指令' : '无补充指令' }}
          </span>
        </span>
      </button>
      <button
        type="button"
        class="ms-link adv-reset-btn shrink-0 pr-2"
        :class="{ 'is-shown': open && resettableCount > 0 }"
        :inert="!(open && resettableCount > 0) || undefined"
        @click="resetAll"
      >
        恢复默认
      </button>
    </div>

    <Collapse :open="open" reveal>
      <div class="adv-body">
        <div v-if="!pureImage && !windowPromoted" class="adv-fields">
          <ContextWindowField
            v-model="windowText"
            :window-tokens="windowTokens"
            :invalid="windowInvalid"
            :can-reset="windowDiffers"
            compact
            :can-probe="canProbe"
            :probing="probingLimits"
            :probe-status="probeStatus"
            :probe-label="probeLabel"
            @probe="emit('probe')"
            @reset="resetWindow"
          />
        </div>

        <ThinkingLadderField ref="ladderField" v-model="levels" :official="official" embedded />

        <div v-if="!pureImage" class="adv-fields">
          <div class="ms-field ms-field-compact">
            <label class="ms-label" :for="instructionsField">补充指令</label>
            <div>
              <textarea
                :id="instructionsField"
                v-model="instructions"
                rows="2"
                class="ms-input surface-input adv-textarea"
                placeholder="追加给此模型的指令（选填）"
              />
              <div class="mt-1.5 flex items-center justify-between gap-2">
                <span class="ms-hint adv-hint">以 developer 角色追加给该模型</span>
                <button
                  v-if="instructions.trim()"
                  type="button"
                  class="ms-link shrink-0"
                  @click="instructions = ''"
                >
                  清空
                </button>
                <button
                  v-else-if="officialTemplate"
                  type="button"
                  class="ms-link shrink-0"
                  @click="instructions = officialTemplate"
                >
                  填入官方优化模板
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Collapse>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { ChevronRight } from '@/shared/icons'
import Collapse from '@/shared/ui/Collapse.vue'
import { tokensInputValue, tokensLabel } from '@/features/settings/models/modelRules'
import ContextWindowField from './ContextWindowField.vue'
import ThinkingLadderField from './ThinkingLadderField.vue'

const props = defineProps<{
  pureImage: boolean
  official: readonly string[] | null
  windowPromoted: boolean
  windowTokens?: number
  defaultWindow?: number
  windowInvalid: boolean
  canProbe: boolean
  probingLimits: boolean
  probeStatus: string
  probeLabel: string
  officialTemplate: string
}>()

const emit = defineEmits<{
  (e: 'probe'): void
}>()

const windowText = defineModel<string>('windowText', { required: true })
const levels = defineModel<string[] | null>('levels', { required: true })
const instructions = defineModel<string>('instructions', { required: true })

const open = ref(false)
const instructionsField = useId()
const ladderField = ref<InstanceType<typeof ThinkingLadderField> | null>(null)

const windowDiffers = computed(
  () => !!props.defaultWindow && props.windowTokens !== props.defaultWindow
)
const effectiveLadder = computed(() => levels.value ?? props.official ?? [])
const ladderCustomized = computed(() => levels.value !== null)
const ladderChipText = computed(() => {
  const n = effectiveLadder.value.length
  if (!n) return '无思考档位'
  return `思考 ${n} 档${ladderCustomized.value ? ' · 自定义' : ''}`
})
const instructionsCustomized = computed(() => !!instructions.value.trim())

// Only count items that 恢复默认 can actually revert so the button is never a no-op.
const resettableCount = computed(() => {
  let count = 0
  if (!props.pureImage && !props.windowPromoted && windowDiffers.value) count++
  if (ladderCustomized.value && !!props.official) count++
  if (!props.pureImage && instructionsCustomized.value) count++
  return count
})

const resetWindow = () => {
  if (props.defaultWindow) windowText.value = tokensInputValue(props.defaultWindow)
}

const resetAll = () => {
  if (!props.pureImage && !props.windowPromoted && props.defaultWindow) resetWindow()
  if (props.official) levels.value = null
  if (!props.pureImage) instructions.value = ''
}

defineExpose({
  valid: () => ladderField.value?.valid() ?? true,
  open,
})
</script>

<style scoped>
.adv-section {
  margin-top: 28px;
  padding-top: 16px;
  border-top: 1px solid var(--line);
}
.adv-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 36px;
  padding: 6px 8px;
  border-radius: 8px;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--motion-fade-duration) var(--motion-fade);
}
.adv-bar:hover {
  background: var(--fill-1);
}
.adv-bar:focus-visible {
  outline: 2px solid var(--mark);
  outline-offset: -2px;
}
.adv-chevron {
  width: 16px;
  height: 16px;
  color: var(--ink-3);
  flex-shrink: 0;
  transition: transform var(--motion-layout-duration) var(--motion-layout);
}
.adv-bar[aria-expanded='true'] .adv-chevron {
  transform: rotate(90deg);
}
.adv-title {
  font-size: var(--text-sm);
  line-height: var(--text-sm--line-height);
  font-weight: 500;
  color: var(--ink-2);
  flex-shrink: 0;
  transition: color var(--motion-fade-duration) var(--motion-fade);
}
.adv-bar[aria-expanded='true'] .adv-title,
.adv-bar:hover .adv-title {
  color: var(--ink);
}
.adv-chips {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  min-width: 0;
  opacity: 1;
  transform: translateX(0);
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-layout-duration) var(--motion-layout);
}
.adv-bar[aria-expanded='true'] .adv-chips {
  opacity: 0;
  transform: translateX(-6px);
  pointer-events: none;
}
.adv-reset-btn {
  opacity: 0;
  pointer-events: none;
  transition: opacity var(--motion-fade-duration) var(--motion-fade);
}
.adv-reset-btn.is-shown {
  opacity: 1;
  pointer-events: auto;
}
.adv-body {
  padding: 8px 8px 4px 20px;
  display: flex;
  flex-direction: column;
  gap: 20px;
}
.adv-fields {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.adv-textarea {
  min-height: 32px;
  padding: 6px 12px;
  font-size: var(--text-xs);
  line-height: 18px;
}
.adv-hint {
  font-size: var(--text-meta);
  line-height: 16px;
}
@media (prefers-reduced-motion: reduce) {
  .adv-bar,
  .adv-chevron,
  .adv-title,
  .adv-chips,
  .adv-reset-btn {
    transition: none;
  }
}
</style>
