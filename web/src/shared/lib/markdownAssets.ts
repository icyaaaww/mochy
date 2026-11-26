import { config } from 'md-editor-v3'

// What md-editor-v3 6.2.1 injects on its first MdPreview mount (useHighlight/useKatex):
// the same ids, so whichever of us runs first, the tags exist once. Pinned to that
// version together with patches/md-editor-v3@6.2.1.patch and the diagram id shape the sanitizer
// trusts (DIAGRAM_ID in markdownSanitizer.ts): an upgrade checks all three. Every preview here
// uses code-theme="github" with preview-theme="default", which md-editor's
// codeStyleReverse always styles with the dark sheet, in both app themes.
const CDN = 'https://unpkg.com'
const TAGS = {
  hljs: { id: 'md-editor-hljs', src: `${CDN}/@highlightjs/cdn-assets@11.10.0/highlight.min.js` },
  hlCss: {
    id: 'md-editor-hlCss',
    href: `${CDN}/@highlightjs/cdn-assets@11.10.0/styles/github-dark.min.css`,
  },
  katex: { id: 'md-editor-katex', src: `${CDN}/katex@0.16.22/dist/katex.min.js` },
  katexCss: { id: 'md-editor-katexCss', href: `${CDN}/katex@0.16.22/dist/katex.min.css` },
} as const

type Global = 'hljs' | 'katex'

function stylesheet({ id, href }: { id: string; href: string }) {
  if (document.getElementById(id)) return
  document.head.append(
    Object.assign(document.createElement('link'), { id, href, rel: 'stylesheet' })
  )
}

/** Resolves with window[name] once its script (ours or md-editor's) has loaded. */
function script(name: Global, { id, src }: { id: string; src: string }) {
  return new Promise<unknown>((resolve, reject) => {
    const ready = () => (window as unknown as Record<Global, unknown>)[name]
    if (ready()) return resolve(ready())
    const tag =
      (document.getElementById(id) as HTMLScriptElement | null) ??
      document.head.appendChild(Object.assign(document.createElement('script'), { id, src }))
    tag.addEventListener('load', () => resolve(ready()))
    tag.addEventListener('error', reject)
  })
}

/**
 * Loads highlight.js and KaTeX ahead of the first message and hands them to md-editor,
 * so each MdPreview mounts with both and renders once instead of twice. md-editor then
 * skips its own injection, so this also places the stylesheets it would have.
 */
export function preloadMarkdownAssets(): Promise<void> {
  // Plain tags like md-editor's own: it adds integrity attributes only when configured to.
  stylesheet(TAGS.hlCss)
  stylesheet(TAGS.katexCss)
  const highlight = script('hljs', TAGS.hljs).then((instance) => {
    config({ editorExtensions: { highlight: { instance } } })
  })
  const katex = script('katex', TAGS.katex).then((instance) => {
    config({ editorExtensions: { katex: { instance } } })
  })
  return Promise.all([highlight, katex]).then(() => undefined)
}
