import { useCallback, useRef, useState } from 'react'
import { api, ApiError } from './api'
import { randomText } from './format'

export type Intent = { key: string; path: string; body: unknown; cents: number }
export type IntentStore = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

export function readIntent(name: string, store: IntentStore = sessionStorage): Intent | null {
  try {
    return JSON.parse(store.getItem(name) ?? 'null') as Intent | null
  } catch {
    return null
  }
}

/**
 * Sends one money operation. The idempotency key is saved before sending and
 * kept while the outcome is unknown, so a retry can never charge twice.
 */
export async function runIntent<T>(
  name: string,
  next: Omit<Intent, 'key'> | null,
  store: IntentStore = sessionStorage,
): Promise<T> {
  const previous = readIntent(name, store)
  if (previous && next) throw new Error('An earlier operation is still unresolved')
  const intent = previous ?? (next && { ...next, key: `web-${randomText(32)}` })
  if (!intent) throw new Error('Nothing to send')
  store.setItem(name, JSON.stringify(intent))
  try {
    const result = await api<T>(intent.path, { method: 'POST', body: intent.body, idempotencyKey: intent.key })
    store.removeItem(name)
    return result
  } catch (error) {
    // The backend checks the key first: these answers to the same key prove it never committed.
    const rejected = error instanceof ApiError && [400, 404, 409, 413, 415, 422].includes(error.status)
    const unknown = !(error instanceof ApiError) || error.unknownOutcome
    // 401/403/429 say nothing about an earlier attempt, so only drop a brand-new intent.
    if (rejected || (!unknown && !previous)) store.removeItem(name)
    throw error
  }
}

export function useIntent<T>(name: string) {
  const [pending, setPending] = useState(() => readIntent(name))
  const [busy, setBusy] = useState(false)
  const lock = useRef(false)
  const run = useCallback(
    async (next: Omit<Intent, 'key'> | null): Promise<T | undefined> => {
      if (lock.current) return undefined
      lock.current = true
      setBusy(true)
      try {
        return await runIntent<T>(name, next)
      } finally {
        lock.current = false
        setBusy(false)
        setPending(readIntent(name))
      }
    },
    [name],
  )
  const discard = useCallback(() => {
    sessionStorage.removeItem(name)
    setPending(null)
  }, [name])
  return { pending, busy, run, discard }
}
