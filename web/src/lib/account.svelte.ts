import { del, get, post } from './api'
import { game } from './game.svelte'

/** loading: asking the server; guest: not signed in; pending: signed in with
 *  Google, no username yet; signed-in; unavailable: this server has no
 *  sign-in (or can't be reached), so everyone plays as a guest. */
export type Status = 'loading' | 'guest' | 'pending' | 'signed-in' | 'unavailable'

const USERNAME = /^[A-Za-z0-9_-]{3,16}$/
export const usernameRules = '3 to 16 letters, digits, _ or -'

const signinMessages: Record<string, string> = {
  failed: 'Sign-in failed. Please try again.',
  expired: 'Sign-in took too long, or your browser blocked its cookie. Please try again.',
  cancelled: 'Sign-in was cancelled.',
  unavailable: 'Sign-in is unavailable right now. You can still play as a guest.',
}

interface Me {
  username?: string
  pendingSignup?: boolean
}

/** Who is signed in. Sessions live in an HttpOnly cookie, so the server is
 *  the only one who knows; this mirrors what /api/me says. */
class Account {
  status = $state<Status>('loading')
  username = $state('')
  /** Why the last sign-in didn't work, from the ?signin= the server sent
   *  the player back with. */
  signinError = $state('')
  /** Something to tell the player on the menu, such as a deleted account. */
  notice = $state('')

  signedIn = $derived(this.status === 'signed-in')

  constructor() {
    const url = new URL(location.href)
    const reason = url.searchParams.get('signin')
    if (reason) {
      this.signinError = signinMessages[reason] ?? signinMessages.failed
      url.searchParams.delete('signin')
      history.replaceState(history.state, '', url.pathname + url.search + url.hash)
    }
  }

  async load() {
    const r = await get<Me>('/api/me')
    if (r.ok && r.data.username) {
      this.set('signed-in', r.data.username)
    } else if (r.ok && r.data.pendingSignup) {
      this.set('pending', '')
    } else if (!r.ok && r.status === 401) {
      this.set('guest', '')
    } else {
      this.set('unavailable', '')
    }
  }

  /** Where the sign-in button goes; the player comes back to returnTo. */
  signInHref(returnTo = location.pathname) {
    return '/auth/google/login?return=' + encodeURIComponent(returnTo)
  }

  validUsername(name: string) {
    return USERNAME.test(name)
  }

  /** Finishes signing up, or renames a signed-in player. Returns an error
   *  message, or '' on success. */
  async chooseUsername(name: string): Promise<string> {
    if (!this.validUsername(name)) return `Usernames are ${usernameRules}.`
    const r = await post<Me>('/api/me/username', { username: name })
    if (r.ok && r.data.username) {
      this.set('signed-in', r.data.username)
      return ''
    }
    if (!r.ok && r.status === 401) {
      this.set('guest', '')
      return 'Your sign-in expired. Please sign in again.'
    }
    return r.ok ? 'Something went wrong.' : r.error
  }

  /** Returns an error message, or '' once signed out. */
  async signOut(): Promise<string> {
    const r = await post<null>('/auth/logout')
    if (!r.ok) return r.error
    this.set('guest', '')
    return ''
  }

  /** Deletes the account for good. Returns an error message, or '' once
   *  deleted (and signed out). */
  async deleteAccount(): Promise<string> {
    const r = await del<null>('/api/me')
    if (!r.ok && r.status !== 401) return r.error
    this.set('guest', '')
    this.notice = 'Your account was deleted.'
    return ''
  }

  private set(status: Status, username: string) {
    const changed = status !== this.status || username !== this.username
    this.status = status
    this.username = username
    // The game connection knows who you are from when it opened.
    if (changed) game.dropConnection()
  }
}

export const account = new Account()
