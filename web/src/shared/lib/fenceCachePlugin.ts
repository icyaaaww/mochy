import type MarkdownIt from 'markdown-it'
import type { MarkdownItConfigPlugin } from 'md-editor-v3'

/**
 * A fence the highlighter renders differently once highlight.js is in. diff (in the
 * pinned common bundle) has about the cheapest grammar to compile on first use;
 * javascript cost ~15 ms at 4x CPU throttling, paid before a conversation's first row.
 */
const PROBE = ['+', 'diff', ''] as const

/**
 * Caches each fence's rendered HTML within one MdPreview, so a streaming render
 * re-highlights only the fence still being written instead of every fence on the page.
 *
 * The key holds everything the fence output depends on: info string, content, source
 * line (md-editor renders it as data-line) and the highlighter itself. md-editor swaps
 * highlight.js in per instance once it loads; a probe fence through md.options.highlight
 * shows exactly what the next fence would get, so any change there drops the cache.
 * The probe runs once per render that has a cacheable fence; fence-free renders skip it.
 *
 * Mermaid and echarts fences depend on more than their tokens and code-tab groups
 * hide the tokens that follow, so those go straight to the original rule.
 */
function fenceCache(md: MarkdownIt): void {
  const upstream = md.renderer.rules.fence
  if (!upstream) return
  // Entries used by the previous render; anything not reused is dropped next render.
  let previous = new Map<string, string>()
  let current = new Map<string, string>()
  let highlighter: string | undefined

  md.core.ruler.push('fence_cache', () => {
    previous = current
    current = new Map()
    highlighter = undefined
    return false
  })

  md.renderer.rules.fence = (tokens, idx, options, env, self) => {
    const token = tokens[idx]
    const info = token?.info.trim() ?? ''
    const lang = info.split(/\s/)[0]
    if (!token || lang === 'mermaid' || lang === 'echarts' || /\[.*\]/.test(info))
      return upstream(tokens, idx, options, env, self)
    highlighter ??= md.options.highlight?.(...PROBE) ?? ''
    const key = [info, token.content, token.map?.[0], highlighter].join('\0')
    const html = current.get(key) ?? previous.get(key) ?? upstream(tokens, idx, options, env, self)
    current.set(key, html)
    return html
  }
}

export function createFenceCachePlugin(): MarkdownItConfigPlugin {
  return { type: 'fenceCache', plugin: fenceCache, options: {} }
}
