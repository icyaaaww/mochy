import { ref } from 'vue'

export function useCardImageDrop(
  getTarget: () => { addImageFiles: (files: File[]) => Promise<void> } | null | undefined
) {
  const isDragOverCard = ref(false)

  const handleCardDragOver = (event: DragEvent) => {
    if (!event.dataTransfer?.types.includes('Files')) return
    event.preventDefault()
    isDragOverCard.value = true
  }

  const handleCardDragLeave = (event: DragEvent) => {
    if (!event.currentTarget) return
    const currentTarget = event.currentTarget as HTMLElement
    const relatedTarget = event.relatedTarget as Node | null
    if (!relatedTarget || !currentTarget.contains(relatedTarget)) {
      isDragOverCard.value = false
    }
  }

  const handleCardDrop = async (event: DragEvent) => {
    if (!event.dataTransfer?.types.includes('Files')) return
    event.preventDefault()
    isDragOverCard.value = false
    const files = Array.from(event.dataTransfer?.files || [])
    if (files.length === 0) return
    await getTarget()?.addImageFiles(files)
  }

  return { isDragOverCard, handleCardDragOver, handleCardDragLeave, handleCardDrop }
}
