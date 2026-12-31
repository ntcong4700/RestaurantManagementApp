// The API has no closed-session list; remember the ones closed on this device.
export type Recent = { id: string; table: string; closedAt: string }
const KEY = 'rma.recent'

export function recentSessions(): Recent[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(KEY) ?? '[]')
    return Array.isArray(value) ? (value as Recent[]) : []
  } catch {
    return []
  }
}
export function rememberSession(entry: Recent) {
  const rest = recentSessions().filter((item) => item.id !== entry.id)
  localStorage.setItem(KEY, JSON.stringify([entry, ...rest].slice(0, 50)))
}
