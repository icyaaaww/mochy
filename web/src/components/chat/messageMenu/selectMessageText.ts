import type { Point } from './placement'

/**
 * Selects a message's text in place, for the platform's own handles and copy menu: the
 * text of the bubble pressed, or of its message when that was its pictures. Copy already
 * takes the whole message, so the selection starts where the finger was: the line under
 * it, or the word under it when the message is a single line. On touch the bubble is not
 * selectable (a long press opens its menu instead), so it is marked selectable while the
 * selection lasts: until it collapses or leaves the bubble.
 */
export function selectMessageText(pressed: HTMLElement, row: HTMLElement, at: Point) {
  const text =
    pressed.querySelector<HTMLElement>('[data-message-text]') ??
    row.querySelector<HTMLElement>('[data-message-surface] [data-message-text]')
  const surface = text?.closest<HTMLElement>('[data-message-surface]')
  const selection = document.getSelection()
  if (!text || !surface || !selection) return
  surface.dataset.selecting = ''
  // The rule making it selectable must apply before a selection can be placed in it.
  void getComputedStyle(text).userSelect
  const caret = caretIn(text, at)
  selection.collapse(caret.node, caret.offset)
  selection.modify('move', 'backward', 'lineboundary')
  selection.modify('extend', 'forward', 'lineboundary')
  if (selection.isCollapsed || isAllOf(selection, text)) selectWord(selection, caret)

  const settle = () => {
    const current = document.getSelection()
    const inside =
      !!current &&
      !current.isCollapsed &&
      current.rangeCount > 0 &&
      surface.contains(current.getRangeAt(0).commonAncestorContainer)
    if (inside && surface.isConnected) return
    delete surface.dataset.selecting
    document.removeEventListener('selectionchange', settle)
  }
  // The change this selection makes arrives as an event too: listen after it.
  setTimeout(() => document.addEventListener('selectionchange', settle))
}

interface Caret {
  node: Node
  offset: number
}

// Where the caret goes for the point, by the browser's own hit test. A press on the
// bubble's padding or its pictures takes the text line nearest it; where something else
// covers the text there (the title bar, the composer), the text's first word.
function caretIn(text: HTMLElement, at: Point): Caret {
  const box = text.getBoundingClientRect()
  const x = Math.min(Math.max(at.x, box.left + 1), box.right - 1)
  const y = Math.min(Math.max(at.y, box.top + 1), box.bottom - 1)
  const position = document.caretPositionFromPoint?.(x, y)
  const range = position ? null : document.caretRangeFromPoint?.(x, y)
  const caret = position
    ? { node: position.offsetNode, offset: position.offset }
    : range && { node: range.startContainer, offset: range.startOffset }
  if (caret && text.contains(caret.node)) return caret
  const walker = document.createTreeWalker(text, NodeFilter.SHOW_TEXT, (node) =>
    node.nodeValue?.trim() ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_SKIP
  )
  return { node: walker.nextNode() ?? text, offset: 0 }
}

// The line selected is all of the text: as tall as it (laid out, not compared as strings,
// which differ on whitespace the layout folds).
function isAllOf(selection: Selection, text: HTMLElement) {
  const all = document.createRange()
  all.selectNodeContents(text)
  const line = selection.getRangeAt(0).getBoundingClientRect().height
  return all.getBoundingClientRect().height - line < line / 2
}

// The word containing the caret (or the nearest after it, a press between words), as the
// platform segments words (Chinese included).
function selectWord(selection: Selection, { node, offset }: Caret) {
  if (!(node instanceof Text)) return
  const parts = [...new Intl.Segmenter(undefined, { granularity: 'word' }).segment(node.data)]
  const holds = (part: Intl.SegmentData) =>
    offset >= part.index && offset < part.index + part.segment.length
  const words = parts.filter((part) => part.isWordLike)
  const word =
    words.find(holds) ??
    words.find((part) => part.index >= offset) ??
    words.at(-1) ??
    parts.find(holds)
  if (word) selection.setBaseAndExtent(node, word.index, node, word.index + word.segment.length)
}
