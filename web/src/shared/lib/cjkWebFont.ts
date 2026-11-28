import notoSansScCss from '@fontsource-variable/noto-sans-sc/index.css?url'

// Windows has no installed Chinese font close to PingFang; other systems have PingFang or Noto
// Sans CJK (docs/design-system.md). A stylesheet link marked optional rather than import(): if it
// fails, text stays in YaHei instead of the failure reading as a stale build and reloading the app.
export function loadCjkWebFont(): void {
  if (!navigator.userAgent.includes('Windows')) return
  const link = document.createElement('link')
  link.rel = 'stylesheet'
  link.href = notoSansScCss
  link.dataset.optional = ''
  document.head.append(link)
}
