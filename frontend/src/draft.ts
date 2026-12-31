import { useSyncExternalStore } from 'react'
import { ApiError, post } from './api'
import type { MenuItem, Size } from './types'

/** `unsure`: a request was sent but its result is unknown, so staff must check the bill. */
export type DraftLine = { id: string; size?: string; number: string; name: string; price: number; quantity: number; note?: string; unsure?: boolean }
type State = { lines: DraftLine[]; sending: boolean }

// Kept outside React: sending must stay correct if the user leaves the page or reloads.
const states = new Map<string, State>()
const listeners = new Set<() => void>()
const storageKey = (sessionId: string) => `rma.draft.${sessionId}`

export function draftState(sessionId: string): State {
  let state = states.get(sessionId)
  if (!state) {
    let lines: DraftLine[] = []
    try {
      lines = JSON.parse(sessionStorage.getItem(storageKey(sessionId)) ?? '[]') as DraftLine[]
    } catch {
      // Unreadable draft: start empty.
    }
    state = { lines, sending: false }
    states.set(sessionId, state)
  }
  return state
}
function update(sessionId: string, state: State) {
  states.set(sessionId, state)
  if (state.lines.length) sessionStorage.setItem(storageKey(sessionId), JSON.stringify(state.lines))
  else sessionStorage.removeItem(storageKey(sessionId))
  for (const listener of listeners) listener()
}
/** Test hook: behave like a page reload. */
export const forgetMemory = () => states.clear()

export function editDraft(sessionId: string, edit: (lines: DraftLine[]) => DraftLine[]) {
  const state = draftState(sessionId)
  if (!state.sending) update(sessionId, { ...state, lines: edit(state.lines) })
}
export const addToDraft = (sessionId: string, item: MenuItem, size?: Size) =>
  editDraft(sessionId, (lines) => {
    const known = lines.find((line) => line.id === item.id && line.size === size?.name && !line.note?.trim() && !line.unsure)
    return known
      ? lines.map((line) => (line === known ? { ...line, quantity: line.quantity + 1 } : line))
      : [...lines, {
          id: item.id, number: item.menu_number, quantity: 1,
          ...(size ? { size: size.name, name: `${item.name} (${size.name})`, price: size.price_cents } : { name: item.name, price: item.price_cents }),
        }]
  })

/** Sends line by line. The API has no idempotency for order lines, so never auto-retry. */
export async function sendDraft(sessionId: string): Promise<{ sent: number; failed?: DraftLine; error?: unknown }> {
  let sent = 0
  if (draftState(sessionId).sending) return { sent }
  try {
    for (;;) {
      const [line, ...rest] = draftState(sessionId).lines
      if (!line || line.unsure) return { sent }
      // Saved as unsure before sending, so a reload mid-request cannot resend it silently.
      update(sessionId, { sending: true, lines: [{ ...line, unsure: true }, ...rest] })
      const note = line.note?.trim()
      try {
        await post(`/sessions/${sessionId}/items`, {
          menu_item_id: line.id, ...(line.size && { size: line.size }), quantity: line.quantity, ...(note && { note }),
        })
      } catch (error) {
        const unsure = !(error instanceof ApiError) || error.unknownOutcome
        update(sessionId, { sending: true, lines: [unsure ? { ...line, unsure } : line, ...rest] })
        return { sent, failed: line, error }
      }
      sent += line.quantity
      update(sessionId, { sending: true, lines: rest })
    }
  } finally {
    update(sessionId, { ...draftState(sessionId), sending: false })
  }
}

export const useDraft = (sessionId: string) =>
  useSyncExternalStore(
    (listener) => {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    () => draftState(sessionId),
  )
