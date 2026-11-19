import { ref } from 'vue'
import { defineStore } from 'pinia'

export const useUiStore = defineStore('ui', () => {
  const isNavButtonExpanded = ref(false)

  const setNavButtonExpanded = (expanded: boolean): void => {
    isNavButtonExpanded.value = expanded
  }

  return {
    isNavButtonExpanded,
    setNavButtonExpanded,
  }
})
