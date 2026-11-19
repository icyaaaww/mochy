<template>
  <!-- Pick an agent's model by name; a model that cannot send now says why. -->
  <BaseDialog :is-open="open" max-width="md:max-w-sm" :labelledby="titleId" @close="$emit('close')">
    <div class="flex max-h-[80vh] flex-col">
      <div class="px-5 pt-3 pb-3">
        <h3 :id="titleId" class="text-base font-medium text-ink">选择模型</h3>
        <div class="relative mt-3">
          <Search
            :size="14"
            class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-ink-3"
          />
          <input
            v-model="query"
            class="ms-input surface-input !pl-9"
            type="search"
            placeholder="搜索模型"
            aria-label="搜索模型"
          />
        </div>
      </div>
      <div
        class="min-h-0 flex-1 overflow-y-auto px-3 pb-4"
        role="listbox"
        aria-label="模型"
        @keydown="rovingKey"
      >
        <div class="ms-rows">
          <button
            v-for="m in matches"
            :key="m.id"
            type="button"
            role="option"
            class="ms-row"
            :aria-selected="modelValue === m.id"
            :tabindex="tabStop === m.id ? 0 : -1"
            @click="pick(m.id)"
          >
            <AgentAvatar :model-id="m.id" size="lg" :mark="false" />
            <span class="ms-row-main">
              <span class="ms-row-title"
                ><span>{{ m.name }}</span></span
              >
              <span v-if="problemOf(m.id)" class="ms-row-sub ms-warn">
                <AlertCircle :size="12" class="shrink-0" /><span>{{ problemOf(m.id) }}</span>
              </span>
            </span>
            <Check v-if="modelValue === m.id" :size="16" class="text-primary" />
          </button>
        </div>
        <p v-if="!matches.length" class="px-3 py-8 text-center text-xs text-ink-3">
          {{ query.trim() ? '没有匹配的模型' : '还没有模型。' }}
        </p>
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { AlertCircle, Check, Search } from '@/shared/icons'
import BaseDialog from '@/components/chat/BaseDialog.vue'
import AgentAvatar from '@/components/chat/agent/AgentAvatar.vue'
import { sendProblem, type ModelWorld } from '@/features/settings/models/modelRules'
import { rovingKey } from '../ui/roving'

const props = defineProps<{ open: boolean; modelValue: string; world: ModelWorld }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'update:modelValue', id: string): void }>()

const titleId = useId()
const query = ref('')
watch(
  () => props.open,
  () => (query.value = '')
)
const problemOf = (id: string) => sendProblem(props.world, id)
const matches = computed(() => {
  const q = query.value.trim().toLowerCase()
  return props.world.catalog.filter(
    (m) => !q || m.id.toLowerCase().includes(q) || m.name.toLowerCase().includes(q)
  )
})
// One tab stop for the list: the chosen model when it is shown, else the first.
const tabStop = computed(() =>
  matches.value.some((m) => m.id === props.modelValue) ? props.modelValue : matches.value[0]?.id
)
const pick = (id: string) => {
  emit('update:modelValue', id)
  emit('close')
}
</script>
