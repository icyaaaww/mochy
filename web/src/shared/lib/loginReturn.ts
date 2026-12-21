// Only the path and a one-use marker go through the login page. In particular,
// the pairing link's query must not end up in a second request or a Referer.
const pending = 'mochy:login-return'
const ttl = 10 * 60_000

// The devices page can preview a returned pairing once, without putting
// the pairing value back in the URL or changing the approval flow.
let returnedPair = ''
export function hasLoginPair(): boolean {
  return returnedPair !== ''
}

export function takeLoginPair(): string {
  const value = returnedPair
  returnedPair = ''
  return value
}

function captureReturnedPair(url: URL): void {
  const pairs = url.searchParams.getAll('pair')
  if (pairs.length) url.searchParams.delete('pair')
  if (
    pairs.length === 1 &&
    (url.pathname.endsWith('/chat/settings/devices') || url.pathname.endsWith('/chat/environments'))
  ) {
    returnedPair = pairs[0] ?? ''
  }
}

// Stashes url.search and url.hash in sessionStorage behind a one-time #login-<id>
// marker on url.origin + url.pathname, strips search/hash from the current address
// bar, and returns the '#login-<id>' suffix (or '' when there is nothing to stash).
function stashReturnParams(url: URL): string {
  const origin = window.location.origin
  let suffix = ''
  if (url.search || url.hash) {
    try {
      const id = crypto.getRandomValues(new Uint32Array(4)).join('-')
      suffix = '#login-' + id
      const marker = origin + url.pathname + suffix
      const entry = { marker, search: url.search, hash: url.hash, until: Date.now() + ttl }
      sessionStorage.setItem(pending, JSON.stringify(entry))
    } catch {
      suffix = ''
    }
  }
  if (window.location.search || window.location.hash) {
    window.history.replaceState(window.history.state, '', origin + window.location.pathname)
  }
  return suffix
}

function restoreStashedParams(url: URL): boolean {
  if (!url.hash.startsWith('#login-')) return false
  const markerHref = url.origin + url.pathname + url.hash
  url.hash = ''
  try {
    const raw = sessionStorage.getItem(pending)
    if (!raw) return false
    const { marker, search, hash, until } = JSON.parse(raw)
    if (marker !== markerHref) return false
    sessionStorage.removeItem(pending)
    if (!(until > Date.now())) return false
    url.search = search
    url.hash = hash
    captureReturnedPair(url)
    return true
  } catch {
    return false
  }
}

export function browserLoginPath(target: string): string {
  const url = new URL(target, window.location.href)
  const origin = window.location.origin
  if (url.origin !== origin || url.username || url.password) return '/api/auth/login'

  const returnTo = origin + url.pathname + stashReturnParams(url)
  return '/api/auth/login?return_to=' + encodeURIComponent(returnTo)
}

export interface SpaLoginLocation {
  name: 'login'
  query: { return_to?: string }
}

// Single builder for in-app /login destinations: normalizes same-origin targets,
// stashes query/hash/pairing tokens once, and omits return_to for the default /chat landing.
export function spaLoginLocation(target: string): SpaLoginLocation {
  const url = new URL(target, window.location.href)
  const origin = window.location.origin
  if (url.origin !== origin || url.username || url.password || url.pathname === '/login') {
    return { name: 'login', query: {} }
  }
  const returnTo = url.pathname + stashReturnParams(url)
  return {
    name: 'login',
    query: returnTo && returnTo !== '/chat' ? { return_to: returnTo } : {},
  }
}

export function spaLoginHref(target: string): string {
  const loc = spaLoginLocation(target)
  return loc.query.return_to
    ? '/login?return_to=' + encodeURIComponent(loc.query.return_to)
    : '/login'
}

// Resolves the post-login SPA destination for /login, restoring any stashed
// query/hash/pairing parameters and rejecting external or malformed targets.
export function consumeSpaLoginReturn(rawReturnTo?: string): string {
  const candidate = (rawReturnTo ?? '').trim()
  if (
    !candidate ||
    !candidate.startsWith('/') ||
    candidate.startsWith('//') ||
    candidate.includes('\\')
  ) {
    return '/chat'
  }
  let url: URL
  try {
    url = new URL(candidate, window.location.origin)
  } catch {
    return '/chat'
  }
  if (
    url.origin !== window.location.origin ||
    url.username ||
    url.password ||
    url.pathname === '/login'
  ) {
    return '/chat'
  }
  if (!restoreStashedParams(url)) {
    captureReturnedPair(url)
  }
  return url.pathname + url.search + url.hash
}

// Restore the local link before vue-router reads it. Never navigate to
// a stored destination on another path, or reuse a previous login's parameters.
export function restoreLoginReturn(): void {
  if (!window.location.hash.startsWith('#login-')) return
  try {
    const url = new URL(window.location.href)
    if (restoreStashedParams(url)) {
      window.history.replaceState(window.history.state, '', url.href)
    }
  } catch {
    // An unavailable or invalid tab entry cannot block application startup.
  }
}
