// Only the path and a one-use marker go through the login page. In particular,
// the pairing link's query must not end up in a second request or a Referer.
const pending = 'mochy:login-return'
const ttl = 10 * 60_000

export function browserLoginPath(target: string): string {
  const url = new URL(target, window.location.href)
  const origin = window.location.origin
  if (url.origin !== origin || url.username || url.password) return '/api/auth/login'

  const path = origin + url.pathname
  let returnTo = path
  if (url.search || url.hash) {
    try {
      const id = crypto.getRandomValues(new Uint32Array(4)).join('-')
      const marker = path + '#login-' + id
      const entry = { marker, search: url.search, hash: url.hash, until: Date.now() + ttl }
      sessionStorage.setItem(pending, JSON.stringify(entry))
      returnTo = marker
    } catch {
      // Storage blocked: still return to the page, without leaking its parameters.
    }
  }
  if (window.location.search || window.location.hash) {
    window.history.replaceState(window.history.state, '', origin + window.location.pathname)
  }
  return '/api/auth/login?return_to=' + encodeURIComponent(returnTo)
}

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

// Restore the local link before vue-router reads it. Never navigate to
// a stored destination on another path, or reuse a previous login's parameters.
export function restoreLoginReturn(): void {
  if (!window.location.hash.startsWith('#login-')) return
  try {
    const raw = sessionStorage.getItem(pending)
    if (!raw) return
    const { marker, search, hash, until } = JSON.parse(raw)
    if (marker !== window.location.href) return
    sessionStorage.removeItem(pending)
    if (!(until > Date.now())) return
    const url = new URL(window.location.href)
    url.search = search
    url.hash = hash
    const pairs = url.searchParams.getAll('pair')
    if (pairs.length) url.searchParams.delete('pair')
    window.history.replaceState(window.history.state, '', url.href)
    if (
      pairs.length === 1 &&
      (url.pathname.endsWith('/chat/settings/devices') ||
        url.pathname.endsWith('/chat/environments'))
    ) {
      returnedPair = pairs[0] ?? ''
    }
  } catch {
    // An unavailable or invalid tab entry cannot block application startup.
  }
}
