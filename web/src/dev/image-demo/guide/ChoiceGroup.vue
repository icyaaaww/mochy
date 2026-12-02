<script setup lang="ts" generic="T extends string">
defineProps<{
  legend: string
  name: string
  options: ReadonlyArray<{ value: T; label: string }>
  modelValue: T
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: T] }>()
</script>

<template>
  <fieldset :disabled="disabled" class="min-w-0">
    <legend class="mb-1 text-xs text-ink-2">{{ legend }}</legend>
    <div class="flex flex-wrap gap-1 rounded-lg bg-fill-1 p-1">
      <label v-for="option in options" :key="option.value" class="relative">
        <input
          type="radio"
          class="peer sr-only"
          :name="name"
          :value="option.value"
          :checked="modelValue === option.value"
          @change="emit('update:modelValue', option.value)"
        />
        <span
          class="block cursor-pointer rounded-md px-2 py-1 text-xs text-ink-2 peer-checked:bg-raised peer-checked:text-ink peer-checked:shadow-0 peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-mark peer-disabled:cursor-not-allowed peer-disabled:opacity-50 hover:text-ink"
        >
          {{ option.label }}
        </span>
      </label>
    </div>
    <slot />
  </fieldset>
</template>
