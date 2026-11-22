<script setup lang="ts">
// Where the next request goes, said where the next user bubble will land: the user
// side's counterpart of the switch hint under a reply ("已从 X 切换到 Y"), under the
// user side's waiting dots, the bubble about to be.
import { computed, ref, shallowRef, watch } from 'vue'
import { describeSkipped, type NextRoute } from '@/features/provider'
import { USER_BUBBLE_WIDTH_CLASS, USER_WAITING_PILL_CLASS } from './messageBubble/bubbleWidth'
import StreamWaitingDots from './StreamWaitingDots.vue'

const props = defineProps<{
  /** Given only while the composer holds a draft. */
  route?: NextRoute | null
  /** A newer route is being checked (the model changed under the draft). */
  checking?: boolean
}>()

const describe = (route: NextRoute) => {
  const first = route.skipped[0]?.providerName
  if (!route.via) return `${first} 不可用，当前模型没有可用渠道`
  if (first) return `将从 ${first} 切换到 ${route.via.providerName}`
  return route.via.sticky
    ? `将沿用 ${route.via.providerName}（缓存期内）`
    : `将使用 ${route.via.providerName}`
}
const text = computed(() => (props.route ? describe(props.route) : ''))
// The words stay while the line folds away, so they leave with it.
const shown = shallowRef<NextRoute | null>(null)
watch(
  () => props.route,
  (route) => {
    if (route) shown.value = route
  },
  { immediate: true }
)
const shownText = computed(() => (shown.value ? describe(shown.value) : ''))
// Why the first channel is skipped; the line itself says where it goes instead.
const title = computed(() =>
  shown.value?.skipped.length ? describeSkipped(shown.value.skipped) : undefined
)

// A model changed under a draft drops its route while the new one is checked: an open
// line keeps its place until the answer, instead of closing and opening again.
const holding = ref(false)
watch([text, () => !!props.checking], ([now, checking], [before]) => {
  holding.value = !now && checking && (!!before || holding.value)
})

const open = computed(() => !!text.value || holding.value)
// Sent rather than cleared: the bubble takes this place, so the words go at once
// instead of fading before the line folds.
const handedOff = ref(false)
const fold = ref<HTMLElement | null>(null)
const emit = defineEmits<{
  /** About to open, before the patch: the list is still where it was read from. */
  opening: []
  /** Open at its full height, in the patch's own task: the list carries what is above. */
  opened: []
}>()
watch(open, (isOpen) => {
  if (!isOpen) return
  handedOff.value = false
  fold.value?.style.removeProperty('grid-template-rows')
  fold.value?.style.removeProperty('transition')
  emit('opening')
})
watch(open, (isOpen) => isOpen && emit('opened'), { flush: 'post' })
defineExpose({
  /**
   * The room the line takes, when its dots show: the sent bubble opens from them there,
   * its row holding that room meanwhile.
   */
  handOff(): number | undefined {
    const room = open.value ? fold.value?.getBoundingClientRect().height : undefined
    handedOff.value = true
    return room
  },
  /**
   * The sent bubble's row opened in this place: close the line in the same layout,
   * so the conversation moves once, by the row less this line (ChatCard carries that
   * on the layout spring), instead of rising for the row and sinking for the line.
   */
  settle() {
    if (!handedOff.value || !fold.value) return
    fold.value.style.transition = 'none'
    fold.value.style.gridTemplateRows = '0fr'
  },
})
</script>

<template>
  <div
    class="draft-route"
    :class="{ 'is-open': open, 'is-holding': holding, 'is-handed-off': handedOff }"
    data-testid="draft-route-hint"
  >
    <div ref="fold" class="draft-route-fold">
      <div class="draft-route-body">
        <div class="ml-auto flex flex-col items-end" :class="USER_BUBBLE_WIDTH_CLASS">
          <div class="draft-route-pill" :class="USER_WAITING_PILL_CLASS" aria-hidden="true">
            <StreamWaitingDots />
          </div>
          <p
            class="draft-route-text mr-1 mt-1 text-right text-xs text-ink-3 break-words"
            :title="open ? title : undefined"
            :aria-hidden="!open"
          >
            {{ shownText }}
          </p>
        </div>
      </div>
    </div>
    <span class="sr-only" role="status">{{ text }}</span>
  </div>
</template>

<style scoped>
/* The last child of a space-y-6 stack, pulled back over its 24px gap: the dots stand
   where the sent bubble's row will, right under the row above (each row keeps its own
   spacing below it), the words under them. */
.draft-route {
  margin-top: -24px;
}
/* Closing or opening as the draft changes. A send closes it at once instead, in the
   layout the bubble's row opens in (settle), so the list moves along one curve. */
.draft-route-fold {
  display: grid;
  grid-template-rows: 0fr;
  transition: grid-template-rows var(--motion-layout-duration) var(--motion-layout) 100ms;
}
.draft-route.is-handed-off .draft-route-fold {
  transition-delay: 0ms;
}
/* It opens at its full height at once, as a new row does: the list carries the rows
   above up from where they were (ChatCard). Growing it frame by frame instead, the
   pinned list trails the growth and the dots, already at their place, sink and rise. */
.draft-route.is-open .draft-route-fold {
  grid-template-rows: 1fr;
  transition: none;
}
/* Not clipped, so the dots keep their bubble's shadow. Closed, what it shows stands
   unseen above the fold, and lets the pointer through to the rows. */
.draft-route-body {
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  min-height: 0;
  pointer-events: none;
}
/* The dots pop in from their tail corner, as the bubble they become does. */
.draft-route-pill {
  transform-origin: bottom right;
  opacity: 0;
  transform: scale(0.4);
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-fade-duration) var(--motion-fade);
}
.draft-route.is-open:not(.is-handed-off) .draft-route-pill {
  opacity: 1;
  transform: none;
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-pop-duration) var(--motion-pop);
}
/* Closed, the dots hold still: nothing runs under a conversation nobody writes in. */
.draft-route:not(.is-open) .draft-route-pill :deep(span) {
  animation-play-state: paused;
}
/* Rising a little as the user bubble does, without its scale: small type blurs. */
.draft-route-text {
  opacity: 0;
  transform: translateY(6px);
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-fade-duration) var(--motion-fade);
}
.draft-route.is-open:not(.is-holding, .is-handed-off) .draft-route-text {
  pointer-events: auto;
  opacity: 1;
  transform: none;
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade) 80ms,
    transform var(--motion-layout-duration) var(--motion-layout) 80ms;
}
/* The new rows go in above this line, and it closes in their layout: gone in the
   send's own frame, so the bubble rising there replaces it rather than passing it.
   The dots go with it: the sent bubble opens from where they were. */
.draft-route.is-handed-off .draft-route-pill,
.draft-route.is-handed-off .draft-route-text {
  opacity: 0;
  transition: none;
}
@media (prefers-reduced-motion: reduce) {
  .draft-route-fold,
  .draft-route-pill,
  .draft-route-text {
    transition: none !important;
  }
}
</style>
