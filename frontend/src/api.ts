import type { Grant, Page } from './types'

const STORAGE = 'rma.session'
const TIMEOUT_MS = 15_000

export class ApiError extends Error {
  constructor(
    readonly status: number, // 0: no response, so the server may or may not have acted
    readonly code: string,
    readonly requestId?: string,
  ) {
    super(code)
  }
  /** True when a mutation could have been committed even though we got an error. */
  get unknownOutcome() {
    return this.status === 0 || this.status >= 500
  }
}

// Per-tab session. sessionStorage survives reloads but not closing the tab.
let grant: Grant | null = load()
const listeners = new Set<() => void>()

function load(): Grant | null {
  try {
    return JSON.parse(sessionStorage.getItem(STORAGE) ?? 'null') as Grant | null
  } catch {
    return null
  }
}
export function setGrant(next: Grant | null) {
  grant = next
  if (next) sessionStorage.setItem(STORAGE, JSON.stringify(next))
  else sessionStorage.removeItem(STORAGE)
  for (const listener of listeners) listener()
}
export const getGrant = () => grant
export function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

type Options = { method?: string; body?: unknown; idempotencyKey?: string; auth?: boolean }

async function send(path: string, options: Options, token?: string): Promise<Response> {
  const headers: Record<string, string> = {}
  if (options.body !== undefined) headers['Content-Type'] = 'application/json'
  if (token) headers.Authorization = `Bearer ${token}`
  if (options.idempotencyKey) headers['Idempotency-Key'] = options.idempotencyKey
  try {
    return await fetch(`/api/v1${path}`, {
      method: options.method ?? 'GET',
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: AbortSignal.timeout(TIMEOUT_MS),
    })
  } catch {
    throw new ApiError(0, 'network')
  }
}

async function parse<T>(response: Response): Promise<T> {
  let text: string
  try {
    text = await response.text()
  } catch {
    throw new ApiError(0, 'network')
  }
  let data: unknown
  try {
    data = text ? JSON.parse(text) : undefined
  } catch {
    // A proxy error page is not an API answer.
    throw new ApiError(response.ok ? 0 : response.status, 'bad_response')
  }
  if (!response.ok) {
    const failure = data as { error?: { code?: string }; request_id?: string } | undefined
    throw new ApiError(response.status, failure?.error?.code ?? 'unknown', failure?.request_id)
  }
  return data as T
}

// Refresh tokens rotate, so concurrent 401s must share a single refresh.
let refreshing: Promise<void> | null = null
function refresh(current: Grant): Promise<void> {
  refreshing ??= (async () => {
    try {
      const response = await send('/auth/refresh', { method: 'POST', body: { refresh_token: current.refresh_token } })
      const next = await parse<Grant>(response)
      if (grant?.refresh_token === current.refresh_token) setGrant(next)
    } catch (error) {
      // Only a real rejection ends the session; outages must not log people out.
      if (error instanceof ApiError && error.status === 401 && grant?.refresh_token === current.refresh_token) {
        setGrant(null)
      }
      throw error
    } finally {
      refreshing = null
    }
  })()
  return refreshing
}

export async function api<T>(path: string, options: Options = {}): Promise<T> {
  if (options.auth === false) return parse<T>(await send(path, options))
  const used = grant
  if (!used) throw new ApiError(401, 'unauthorized')
  const response = await send(path, options, used.access_token)
  if (response.status !== 401) return parse<T>(response)

  // 401 is decided before any mutation runs, so repeating the request is safe.
  if (grant?.user.id !== used.user.id) throw new ApiError(401, 'unauthorized')
  if (grant.access_token === used.access_token) {
    try {
      await refresh(used)
    } catch (error) {
      // The business request itself was definitely rejected: never report it as "maybe done".
      if (error instanceof ApiError && error.unknownOutcome) throw new ApiError(401, 'refresh_unavailable')
      throw error
    }
  }
  const current: Grant | null = getGrant()
  if (current?.user.id !== used.user.id) throw new ApiError(401, 'unauthorized')
  return parse<T>(await send(path, options, current.access_token))
}

export const post = <T>(path: string, body: unknown = {}) => api<T>(path, { method: 'POST', body })
export const patch = <T>(path: string, body: unknown) => api<T>(path, { method: 'PATCH', body })
export const remove = (path: string) => api<void>(path, { method: 'DELETE' })

export async function fetchAll<T>(path: string): Promise<T[]> {
  const items: T[] = []
  for (let offset = 0; offset <= 10_000; offset += 100) {
    const page = await api<Page<T>>(`${path}${path.includes('?') ? '&' : '?'}limit=100&offset=${offset}`)
    items.push(...page.items)
    if (page.items.length === 0 || items.length >= page.total) break
  }
  return items
}

export async function login(username: string, password: string) {
  setGrant(await api<Grant>('/auth/login', { method: 'POST', body: { username, password }, auth: false }))
}
export async function logout() {
  try {
    await api('/auth/logout', { method: 'POST' })
  } finally {
    setGrant(null)
  }
}
