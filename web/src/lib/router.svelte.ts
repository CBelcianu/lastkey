/** The client's pages. The game node serves the app at every one of these
 *  paths, so they can be linked to and reloaded. */
export type Route =
  | { page: 'play' }
  | { page: 'leaderboard'; mode: string } // '' for the first mode
  | { page: 'profile'; username: string }
  | { page: 'game'; id: string }
  | { page: 'privacy' }
  | { page: 'notfound' }

export function parse(path: string): Route {
  let parts: string[]
  try {
    parts = path.split('/').filter(Boolean).map(decodeURIComponent)
  } catch {
    return { page: 'notfound' }
  }
  const [first, second] = parts
  if (parts.length === 0) return { page: 'play' }
  if (first === 'leaderboard' && parts.length <= 2) return { page: 'leaderboard', mode: second ?? '' }
  if (first === 'u' && parts.length === 2) return { page: 'profile', username: second }
  if (first === 'games' && parts.length === 2) return { page: 'game', id: second }
  if (first === 'privacy' && parts.length === 1) return { page: 'privacy' }
  return { page: 'notfound' }
}

export const paths = {
  leaderboard: (mode = '') => (mode ? `/leaderboard/${encodeURIComponent(mode)}` : '/leaderboard'),
  profile: (username: string) => `/u/${encodeURIComponent(username)}`,
  game: (id: string) => `/games/${encodeURIComponent(id)}`,
}

// Paths the server answers itself: never handled in the page.
const serverPaths = /^\/(auth|api|ws)(\/|$)/

class Router {
  route = $state<Route>(parse(location.pathname))

  constructor() {
    addEventListener('popstate', () => (this.route = parse(location.pathname)))
    // Plain left clicks on same-site links change page without reloading.
    document.addEventListener('click', (e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
      const a = (e.target as Element | null)?.closest?.('a')
      if (!a || a.target || a.hasAttribute('download')) return
      const url = new URL(a.href)
      if (url.origin !== location.origin || serverPaths.test(url.pathname)) return
      e.preventDefault()
      this.navigate(url.pathname + url.search)
    })
  }

  navigate(path: string, replace = false) {
    if (path === location.pathname + location.search) return
    if (replace) history.replaceState(null, '', path)
    else history.pushState(null, '', path)
    this.route = parse(location.pathname)
    scrollTo(0, 0)
  }
}

export const router = new Router()
