/** A call to the game node's JSON API: the decoded body, or an error
 *  message fit to show the player. Never throws. */
export type Result<T> = { ok: true; data: T } | { ok: false; status: number; error: string }

export async function get<T>(path: string): Promise<Result<T>> {
  return call<T>(path, {})
}

export async function del<T>(path: string): Promise<Result<T>> {
  return call<T>(path, { method: 'DELETE' })
}

export async function post<T>(path: string, body?: unknown): Promise<Result<T>> {
  return call<T>(path, {
    method: 'POST',
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

async function call<T>(path: string, init: RequestInit): Promise<Result<T>> {
  let res: Response
  try {
    res = await fetch(path, { ...init, credentials: 'same-origin' })
  } catch {
    return { ok: false, status: 0, error: 'Could not reach the server.' }
  }
  const body = res.status === 204 ? null : await res.json().catch(() => null)
  if (res.ok) return { ok: true, data: body as T }
  const error = typeof body?.error === 'string' ? capitalize(body.error) : `Something went wrong (${res.status}).`
  return { ok: false, status: res.status, error }
}

function capitalize(s: string) {
  const t = s.charAt(0).toUpperCase() + s.slice(1)
  return /[.!?]$/.test(t) ? t : t + '.'
}
