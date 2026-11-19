<script setup lang="ts">
import { useAttrs } from 'vue'
import { PhPaperPlaneTilt } from '@phosphor-icons/vue'

defineOptions({ inheritAttrs: false })
withDefaults(defineProps<{ size?: number | string; color?: string }>(), {
  size: 24,
  color: 'currentColor',
})
const attrs = useAttrs()
</script>

<template>
  <PhPaperPlaneTilt
    :size="size"
    :color="color"
    :aria-hidden="attrs['aria-label'] || attrs['aria-labelledby'] ? undefined : true"
    v-bind="attrs"
    weight="regular"
    class="app-icon app-icon-send"
    data-icon="send"
    data-icon-library="phosphor"
  />
</template>
