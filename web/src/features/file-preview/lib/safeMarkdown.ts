import MarkdownIt from 'markdown-it'

const markdown = new MarkdownIt({
  html: false,
  linkify: false,
  breaks: true,
})

markdown.renderer.rules.image = (tokens, index) => {
  const alt = markdown.utils.escapeHtml(tokens[index]?.content ?? '')
  return `<span class="file-preview-disabled-resource">[image: ${alt || 'blocked'}]</span>`
}
markdown.renderer.rules.link_open = () => '<span class="file-preview-disabled-link">'
markdown.renderer.rules.link_close = () => '</span>'

export const renderSafeMarkdown = (source: string): string => markdown.render(source)
