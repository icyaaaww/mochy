// A link to another site never replaces this page. Where the server's own
// host has a screen (hostUi), it opens there in the default browser: the
// page's window has no address bar, back button or new windows, so that
// covers a link of this server asking for a new window too (a signed file
// link, for instance). Otherwise a link to another site opens in a new tab,
// or in place when the person turned that off (newTab). A link that asks to
// be downloaded, one another handler already took, and a modified click a
// browser handles itself are left alone.
import { hostUi } from '@/shared/services/hostUi'
import { openOnHost } from '@/shared/api/hostUiApi'

type ClickedLink = {
  url: URL
  // A link to another origin.
  external: boolean
  // A link asking for a new window or tab.
  newContext: boolean
}

export async function openExternalUrl(href: string): Promise<void> {
  if (hostUi.available) {
    await openOnHost(href)
    return
  }
  window.open(href, '_blank', 'noopener,noreferrer')
}

export interface ExternalWindowHandle {
  navigate: (href: string) => Promise<void>
  close: () => void
}

/**
 * Reserves a browser tab synchronously inside a click gesture before an async URL
 * fetch (e.g. preview open-ticket) so popup blockers do not swallow the navigation.
 * On Desktop (hostUi), skips opening a blank browser window and delegates to the
 * system browser once the URL is ready.
 */
export function prepareExternalWindow(): ExternalWindowHandle {
  if (hostUi.available || typeof window === 'undefined') {
    return {
      navigate: (href) => openExternalUrl(href),
      close: () => {},
    }
  }
  const popup = window.open('', '_blank')
  if (popup) popup.opener = null
  return {
    navigate: async (href) => {
      if (popup && !popup.closed) {
        popup.location.href = href
        return
      }
      await openExternalUrl(href)
    },
    close: () => {
      if (popup && !popup.closed) popup.close()
    },
  }
}

export function installExternalLinks(root: Document, newTab: () => boolean): () => void {
  const onClick = (event: MouseEvent) => {
    const link = clickedLink(event)
    if (!link) return
    if (hostUi.available) {
      if (!link.external && !link.newContext) return
      event.preventDefault()
      void openOnHost(link.url.href).catch((e) => console.warn('host-ui: open link', e))
      return
    }
    if (!link.external || !newTab() || modified(event) || link.newContext) return
    event.preventDefault()
    window.open(link.url.href, '_blank', 'noopener,noreferrer')
  }
  root.addEventListener('click', onClick)
  return () => root.removeEventListener('click', onClick)
}

// clickedLink is the http(s) link a primary click follows, or undefined.
function clickedLink(event: MouseEvent): ClickedLink | undefined {
  if (event.defaultPrevented || event.button !== 0) return undefined
  const anchor = (event.target as Element | null)?.closest?.('a[href]')
  if (!(anchor instanceof HTMLAnchorElement) || anchor.hasAttribute('download')) return undefined
  let url: URL
  try {
    url = new URL(anchor.href, window.location.href)
  } catch {
    return undefined
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return undefined
  return {
    url,
    external: url.origin !== window.location.origin,
    newContext: anchor.target === '_blank',
  }
}

const modified = (event: MouseEvent) =>
  event.metaKey || event.ctrlKey || event.shiftKey || event.altKey
