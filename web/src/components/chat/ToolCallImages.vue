<script setup lang="ts">
// The images a tool result shows the model (a Read of an image), shown in the
// card like a message's images.
defineProps<{
  images: string[]
  label: string
}>()
</script>

<template>
  <div class="flex flex-wrap gap-2 px-0.5 pb-1 pt-2">
    <div v-for="(src, index) in images" :key="index" class="generated-image-frame">
      <img :src="src" :alt="`${label || '图片'} 预览`" class="generated-image" />
    </div>
  </div>
</template>

<style scoped src="./messageBubble/styles/image-frame.css"></style>
