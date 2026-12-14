import MarkdownIt from 'markdown-it'
import image from 'markdown-it/lib/rules_inline/image.mjs'
import type Token from 'markdown-it/lib/token.mjs'
import {
  formatAttachmentUri,
  mayHoldAttachmentUri,
  parseAttachmentUri,
} from '@/shared/uri/resourceUri'

export interface MarkdownSegmentImage {
  /** The canonical attachment:/ reference. */
  ref: string
  alt: string
}

export type MarkdownSegment =
  | { kind: 'text'; key: string; markdown: string }
  | { kind: 'images'; key: string; images: MarkdownSegmentImage[] }

export interface MarkdownImageSplit {
  segments: MarkdownSegment[]
  /** Attachment references left inside the text: in quotes, lists, tables or links. */
  textRefs: string[]
}

// Raw HTML stays text here: an <img> the model writes is not a picture of the reply's own.
const md = new MarkdownIt('default', { html: false, linkify: false })
// Images keep where their syntax starts and ends in the inline source they were read from.
md.inline.ruler.at('image', (state, silent) => {
  const start = state.pos
  if (!image(state, silent)) return false
  const token = silent ? undefined : state.tokens.at(-1)
  if (token) token.meta = { start, end: state.pos }
  return true
})

interface Cut {
  start: number
  end: number
  images: MarkdownSegmentImage[]
  // The cut ends before its paragraph does: the text after it goes on in that paragraph.
  inside: boolean
}

const textOnly = (markdown: string): MarkdownSegment[] => [{ kind: 'text', key: 't-0', markdown }]

const attachmentOf = (token: Token) => {
  const ref = parseAttachmentUri(token.attrGet('src') ?? undefined)
  return ref && formatAttachmentUri(ref)
}

/**
 * A reply split at its top-level pictures: a paragraph's attachment:/ images outside any
 * inline span (a link, emphasis), inline or by reference, become picture segments between
 * the text around them, neighbours with only space between them one segment. Everything
 * else keeps its Markdown: code, quotes, lists, tables and pictures in a span never split. Each text segment
 * carries the reply's reference definitions, so `[text][id]` still links in every part.
 */
export function splitMarkdownImages(markdown: string): MarkdownImageSplit {
  if (!mayHoldAttachmentUri(markdown)) return { segments: textOnly(markdown), textRefs: [] }
  // Positions are in the source as markdown-it reads it.
  const source = markdown.replace(/\r\n?/g, '\n').replace(/\0/g, '�')
  const env: { references?: Record<string, unknown> } = {}
  const tokens = md.parse(source, env)
  const lineStarts = [0]
  for (let i = source.indexOf('\n'); i >= 0; i = source.indexOf('\n', i + 1)) lineStarts.push(i + 1)
  const covered = new Set<number>()
  const cuts: Cut[] = []
  const textRefs = new Set<string>()
  tokens.forEach((token, index) => {
    if (token.level === 0 && token.map)
      for (let line = token.map[0]; line < token.map[1]; line++) covered.add(line)
    if (token.type !== 'inline') return
    const paragraph = tokens[index - 1]
    const top = paragraph?.type === 'paragraph_open' && paragraph.level === 0
    const line = top && paragraph.map ? lineStarts[paragraph.map[0]] : undefined
    const at = line === undefined ? -1 : source.indexOf(token.content, line)
    // Inside a span (a link, emphasis, a strikethrough) a cut would part the span's ends.
    let spanDepth = 0
    for (const child of token.children ?? []) {
      spanDepth += child.nesting
      const ref = child.type === 'image' ? attachmentOf(child) : undefined
      if (!ref) continue
      const span = child.meta as { start: number; end: number } | null
      if (at < 0 || spanDepth > 0 || !span) {
        textRefs.add(ref)
        continue
      }
      const images = [{ ref, alt: child.content }]
      const inside = span.end < token.content.length
      cuts.push({ start: at + span.start, end: at + span.end, images, inside })
    }
  })
  if (!cuts.length) return { segments: textOnly(markdown), textRefs: [...textRefs] }

  // Neighbouring pictures with only space between them make one pile.
  const piles: Cut[] = []
  for (const cut of cuts) {
    const last = piles.at(-1)
    if (last && !source.slice(last.end, cut.start).trim())
      piles[piles.length - 1] = {
        ...cut,
        start: last.start,
        images: [...last.images, ...cut.images],
      }
    else piles.push(cut)
  }

  // Lines outside every block are blank or reference definitions. The text is read with
  // them blanked out (same length, so positions hold) and each part gets them back.
  const lines = source.split('\n')
  const defined = (text: string, line: number) =>
    !!env.references && !covered.has(line) && !!text.trim()
  const definitions = lines.filter(defined).join('\n')
  const text = lines
    .map((line, at) => (defined(line, at) ? ' '.repeat(line.length) : line))
    .join('\n')
  const segments: MarkdownSegment[] = []
  const pushText = (part: string) => {
    if (!part.trim()) return
    // Ahead of the text: a fence still open at its end would take them in as code.
    const markdown = definitions ? `${definitions}\n\n${part}` : part
    segments.push({ kind: 'text', key: `t-${segments.length}`, markdown })
  }
  let from = 0
  let inside = false
  for (const pile of piles) {
    pushText(textAfter(text.slice(from, pile.start), inside).trimEnd())
    // A picture shown twice in a row is one picture.
    const images = pile.images.filter(
      (image, index) => pile.images.findIndex((other) => other.ref === image.ref) === index
    )
    segments.push({ kind: 'images', key: `i-${segments.length}`, images })
    from = pile.end
    inside = pile.inside
  }
  pushText(textAfter(text.slice(from), inside).trimEnd())
  return { segments, textRefs: [...textRefs] }
}

/**
 * Text that follows a picture: the rest of its paragraph starts at its first word (an
 * indent there would read as code); after the paragraph, its blank lines go.
 */
function textAfter(text: string, inside: boolean) {
  return inside ? text.replace(/^\s+/, '') : text.replace(/^(?:[ \t]*\n)+/, '')
}

// Share the latest split between the row, the card's spacing and share preview.
// During streaming the bubble can still be revealing a prefix of the message.
const byMessage = new WeakMap<object, { markdown: string; split: MarkdownImageSplit }>()
export function messageMarkdownImages(message: object, markdown: string): MarkdownImageSplit {
  const current = byMessage.get(message)
  if (current && current.markdown === markdown) return current.split
  const split = splitMarkdownImages(markdown)
  byMessage.set(message, { markdown, split })
  return split
}
