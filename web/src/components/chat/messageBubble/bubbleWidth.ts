// Bubble width caps, one source for every row that lines up with a bubble (the bubble
// itself, its action row, the edit box that replaces it, queued turns waiting to become one).
// AI replies stop 5% short of the column edge (dad#72); user turns take the prototype's 80%,
// 85% on mobile.
export const ASSISTANT_BUBBLE_WIDTH_CLASS = 'max-w-[95%]'
export const USER_BUBBLE_WIDTH_CLASS = 'max-w-[85%] md:max-w-[80%]'

// The user side's waiting dots: the draft's (DraftRouteHint) and the sent bubble's as it
// mounts as them before opening (MessageBubble). One shape, so the bubble takes over the
// dots where and as they were: the reply's waiting pill (animations.css, .ai-bubble
// .waiting-state, same padding) mirrored, its tail bottom right.
export const USER_WAITING_PILL_CLASS =
  'border px-3 py-2.5 shadow-bubble rounded-lg rounded-br-sm message-bubble-surface message-bubble-surface--user'
