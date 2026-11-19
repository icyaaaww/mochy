import { nextTick, onMounted, ref } from 'vue'

// The item a create page just added; its list, opened next, marks the row once.
const justCreated = ref('')

/** A create page is done: its list marks this id when it opens next. */
export const markCreated = (id: string) => (justCreated.value = id)

/**
 * A list page's new row, returned to from its create page: the id to mark with
 * `data-just-created`, taken once on mount, so coming back later marks nothing. The row
 * is scrolled into view and unmarked when its highlight ends.
 */
export function useJustCreated() {
  const fresh = ref(justCreated.value)
  justCreated.value = ''
  onMounted(async () => {
    if (!fresh.value) return
    await nextTick()
    const row = document.querySelector<HTMLElement>('[data-just-created="true"]')
    if (!row) return (fresh.value = '')
    reveal(row)
    row.addEventListener('animationend', (e) => e.target === row && (fresh.value = ''))
  })
  return fresh
}

// Centered in its scroller when any of it is out of view; the page has just come in, so
// there is no scrolling to watch.
function reveal(row: HTMLElement) {
  let box = row.parentElement
  while (box && !/(auto|scroll)/.test(getComputedStyle(box).overflowY)) box = box.parentElement
  if (!box) return
  const r = row.getBoundingClientRect()
  const b = box.getBoundingClientRect()
  if (r.top >= b.top && r.bottom <= b.bottom) return
  box.scrollTop += r.top - b.top - (b.height - r.height) / 2
}

// The channel 添加渠道 just created, for its page to say so once at the top.
const justAdded = ref<{ id: string; text: string } | null>(null)

/** 添加渠道 is done: the channel's page, opened next, says this once. */
export const markAdded = (id: string, text: string) => (justAdded.value = { id, text })

/** What the page of the channel just added says at its top; '' on any other visit. */
export function useJustAdded(id: string) {
  const text = justAdded.value?.id === id ? justAdded.value.text : ''
  justAdded.value = null
  return text
}
