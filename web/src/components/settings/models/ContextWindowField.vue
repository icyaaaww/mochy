<template>
  <!-- Context window input shared between promoted required mode (unknown new models) and
       compact inline mode inside Advanced settings. -->
  <div class="ms-field" :class="compact && 'ms-field-compact'">
    <label class="ms-label inline-flex items-center gap-1.5" :for="fieldId">
      <span>上下文窗口</span>
      <span v-if="required" class="ms-badge">必填</span>
    </label>

    <div>
      <div v-if="!compact && canProbe" class="mb-1.5 flex items-center justify-end">
        <button
          type="button"
          class="ms-link inline-flex items-center gap-1"
          :disabled="probing"
          @click="emit('probe')"
        >
          <Loader2 v-if="probing" :size="12" class="animate-spin" />
          <RefreshCw v-else :size="12" />
          {{ probing ? '正在探测…' : probeLabel }}
        </button>
      </div>

      <div :class="compact ? 'flex flex-wrap items-center gap-3' : undefined">
        <input
          :id="fieldId"
          :value="model"
          type="text"
          class="ms-input surface-input tabular-nums"
          :class="compact && 'win-input-compact'"
          autocomplete="off"
          :placeholder="compact ? '如 128K、1M' : '如 128K、256K、1M'"
          :aria-invalid="invalid || undefined"
          @input="model = ($event.target as HTMLInputElement).value.trim()"
        />
        <button
          v-if="compact && canProbe"
          type="button"
          class="ms-link inline-flex shrink-0 items-center gap-1"
          :disabled="probing"
          @click="emit('probe')"
        >
          <Loader2 v-if="probing" :size="12" class="animate-spin" />
          <RefreshCw v-else :size="12" />
          {{ probing ? '正在探测…' : probeLabel }}
        </button>
        <button
          v-if="compact && canReset"
          type="button"
          class="ms-link shrink-0"
          @click="emit('reset')"
        >
          恢复默认
        </button>
      </div>

      <p v-if="invalid" class="ms-error" :class="compact ? 'mt-1' : 'mt-1.5'">
        格式：128000、128K 或 1M
      </p>
      <p
        v-else-if="probeStatus"
        class="ms-hint"
        :class="compact ? 'win-hint-compact mt-1' : 'mt-1.5'"
        role="status"
      >
        {{ probeStatus }}
      </p>
      <p
        v-else-if="windowTokens"
        class="ms-hint tabular-nums"
        :class="compact ? 'win-hint-compact mt-1' : 'mt-1.5'"
      >
        {{ windowTokens.toLocaleString() }} tokens
      </p>
      <p v-else-if="!compact && required" class="ms-hint mt-1.5">
        无法从内置目录匹配该 ID，请填写上下文窗口或选择上方参照规格。
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useId } from 'vue'
import { Loader2, RefreshCw } from '@/shared/icons'

defineProps<{
  windowTokens?: number
  invalid: boolean
  required?: boolean
  canReset?: boolean
  compact?: boolean
  canProbe: boolean
  probing: boolean
  probeStatus: string
  probeLabel: string
}>()

const emit = defineEmits<{
  (e: 'probe'): void
  (e: 'reset'): void
}>()

const model = defineModel<string>({ required: true })
const fieldId = useId()
</script>

<style scoped>
.win-input-compact {
  max-width: 140px;
  min-height: 32px;
  padding: 4px 8px;
  font-size: var(--text-xs);
  line-height: 18px;
}
.win-hint-compact {
  font-size: var(--text-meta);
  line-height: 16px;
}
</style>
