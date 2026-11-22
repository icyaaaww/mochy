<template>
  <!-- One choice of several: a radio group, one tab stop, arrows move the choice. -->
  <div
    ref="rootRef"
    role="radiogroup"
    :aria-disabled="disabled || undefined"
    class="relative flex bg-fill-1 rounded-md p-0.5"
    :class="disabled && 'opacity-50 cursor-not-allowed'"
    @keydown="onKey"
  >
    <!-- A tight contact shadow: a long drop shadow makes the thumb read as sitting low. -->
    <div
      class="absolute top-0.5 bottom-0.5 rounded-[6px] bg-raised shadow-0 motion-safe:transition-[transform,width] ease-layout duration-(--motion-layout-duration)"
      :style="pillStyle"
    ></div>
    <button
      v-for="option in options"
      :key="String(option.value)"
      :ref="(el) => setRef(String(option.value), el as HTMLElement | null)"
      :class="[
        'relative z-10 px-2.5 py-1 text-xs font-medium rounded-[6px] transition-colors duration-150',
        modelValue === option.value
          ? 'text-ink'
          : disabled
            ? 'text-ink-2'
            : 'text-ink-2 hover:text-ink',
      ]"
      type="button"
      role="radio"
      :disabled="disabled"
      :aria-checked="modelValue === option.value"
      :tabindex="disabled ? -1 : isStop(option.value) ? 0 : -1"
      @click="!disabled && emit('update:modelValue', option.value)"
    >
      <slot name="option" :option="option">
        {{ option.label }}
      </slot>
    </button>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'

type PillValue = string | number | boolean

export interface PillOption {
  value: PillValue
  label: string
}

const props = defineProps<{
  modelValue: PillValue
  options: PillOption[]
  disabled?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: PillValue): void
}>()

const rootRef = ref<HTMLElement | null>(null)
const pillRefs = ref<Record<string, HTMLElement | null>>({})

const setRef = (key: string, el: HTMLElement | null) => {
  pillRefs.value[key] = el
}

const pillStyle = computed(() => {
  const el = pillRefs.value[String(props.modelValue)]
  if (!el) {
    const idx = props.options.findIndex((o) => String(o.value) === String(props.modelValue))
    return { width: `${100 / props.options.length}%`, transform: `translateX(${idx * 100}%)` }
  }
  return {
    width: `${el.offsetWidth}px`,
    transform: `translateX(${el.offsetLeft - 2}px)`,
  }
})

// The chosen option takes the group's one tab stop; the first one when none is chosen.
const isStop = (value: PillValue) =>
  props.options.some((o) => o.value === props.modelValue)
    ? value === props.modelValue
    : value === props.options[0]?.value
const onKey = (e: KeyboardEvent) => {
  if (props.disabled) return
  const n = props.options.length
  const from = props.options.findIndex((o) => o.value === props.modelValue)
  const step: Record<string, number> = {
    ArrowRight: from + 1,
    ArrowDown: from + 1,
    ArrowLeft: from - 1,
    ArrowUp: from - 1,
    Home: 0,
    End: n - 1,
  }
  const to = step[e.key]
  if (to === undefined || !n) return
  e.preventDefault()
  const option = props.options[(to + n) % n]
  if (!option) return
  emit('update:modelValue', option.value)
  nextTick(() => pillRefs.value[String(option.value)]?.focus())
}

const refreshRefs = () => {
  pillRefs.value = { ...pillRefs.value }
}

defineExpose({ refreshRefs })

watch(
  () => props.modelValue,
  () => refreshRefs()
)

// When this toggle mounts inside a hidden (display:none) tab, the option buttons
// measure offsetWidth=0, so the sliding pill collapses to zero width. A
// ResizeObserver on the root re-measures the moment the tab becomes visible (the
// root resizes from 0 to its real width), without depending on parent timing.
let ro: ResizeObserver | null = null
onMounted(() => {
  if (!rootRef.value) return
  ro = new ResizeObserver(() => refreshRefs())
  ro.observe(rootRef.value)
})
onUnmounted(() => {
  ro?.disconnect()
  ro = null
})
</script>
