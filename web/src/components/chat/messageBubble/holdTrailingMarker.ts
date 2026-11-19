// A trailing line of only marker chars is ambiguous until it ends, and markdown-it's
// guess reshapes the block above it, then reverts:
// - "`" or "``" is one more code line in an open fence; it vanishes once "```" closes it.
// - "-" or "=" under a paragraph makes it a setext heading; "- item" turns it back.
// The first line has no block above to reshape. The list/quote prefix stays: it
// already renders on its own.
const TRAILING_MARKER = /(\n[ \t>]*)(?:`+|~+|-+|=+)[ \t]*$/
// A link whose destination is still arriving shows as its raw source, URL and all, and
// collapses to its text once ")" closes it: a source list grows lines of URL that
// vanish. Until then it shows as its text; an image, as nothing.
const OPEN_LINK = /(!?)\[([^[\]\n]*)\]\([^)\s]*$/
const FENCE = /^[ \t>]*(?:```|~~~)/gm

/** The link destination `text` ends inside, if any; code shows its source as written. */
function openLink(text: string) {
  const link = OPEN_LINK.exec(text)
  if (!link) return undefined
  const before = text.slice(0, link.index)
  const inFence = (before.match(FENCE)?.length ?? 0) % 2 === 1
  const line = before.slice(before.lastIndexOf('\n') + 1)
  const inCode = (line.match(/`/g)?.length ?? 0) % 2 === 1
  return inFence || inCode ? undefined : { before, image: !!link[1], text: link[2]! }
}

/** Streaming Markdown without a trailing marker line or link destination still being typed. */
export function holdTrailingMarker(text: string, live: boolean): string {
  if (!live) return text
  const held = text.replace(TRAILING_MARKER, '$1')
  const link = openLink(held)
  return link ? link.before + (link.image ? '' : link.text) : held
}

/**
 * How many of the `queued` chars after `shown` would only lengthen a link destination
 * held from view: shown at once, they cost the typewriter no time. Up to and with its ")".
 */
export function heldLinkDestination(shown: string, queued: readonly string[]): number {
  if (!queued.length || !openLink(shown)) return 0
  for (let i = 0; i < queued.length; i++) {
    const char = queued[i]!
    if (char === ')') return i + 1
    if (/\s/.test(char)) return i
  }
  return queued.length
}
