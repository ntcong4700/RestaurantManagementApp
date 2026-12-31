import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { ApiError, fetchAll } from '../api'
import { addToDraft, editDraft, sendDraft, useDraft, type DraftLine } from '../draft'
import { describe } from '../errors'
import { count, fold, money } from '../format'
import type { MenuItem } from '../types'
import { Button, ErrorNote, LoadError, Loading, Stepper, useToast } from '../ui'

const matches = (item: MenuItem, needle: string) => fold(`${item.menu_number} ${item.name}`).includes(needle)

/** An exact item number wins; otherwise the text must match exactly one item. */
function findItem(items: MenuItem[], needle: string) {
  const exact = items.find((item) => fold(item.menu_number) === needle)
  if (exact) return exact
  const found = items.filter((item) => matches(item, needle))
  return found.length === 1 ? found[0] : undefined
}

export function OrderEntry({ sessionId, onChanged }: { sessionId: string; onChanged: () => Promise<unknown> }) {
  const { lines: draft, sending: busy } = useDraft(sessionId)
  const [search, setSearch] = useState('')
  const [category, setCategory] = useState('')
  const [error, setError] = useState('')
  const toast = useToast()
  const menu = useQuery({ queryKey: ['menu', 'items'], queryFn: () => fetchAll<MenuItem>('/menu/items'), staleTime: 30_000 })

  const items = menu.data ?? []
  const categories = [...new Map(items.map((item) => [item.category.id, item.category.name]))]
    .toSorted((a, b) => a[1].localeCompare(b[1], 'en'))
  const needle = fold(search.trim())
  const exact = items.find((item) => fold(item.menu_number) === needle)
  const shown = items
    .filter((item) => (needle ? matches(item, needle) : !category || item.category.id === category))
    .toSorted((a, b) => Number(b === exact) - Number(a === exact))

  function add(item: MenuItem) {
    setError('')
    addToDraft(sessionId, item)
  }
  const replace = (line: DraftLine, next: DraftLine | null) =>
    editDraft(sessionId, (lines) => lines.flatMap((other) => (other !== line ? [other] : next ? [next] : [])))
  async function submitSearch(event: FormEvent) {
    event.preventDefault()
    if (busy || !needle) return
    let loaded = menu.data
    if (!loaded) {
      // Enter pressed before the menu arrived: free the field for the next entry and add this one once loaded.
      setSearch('')
      loaded = (await menu.refetch({ cancelRefetch: false })).data
      if (!loaded) return setError(`“${search.trim()}” was not added because the menu could not be loaded.`)
    }
    const match = findItem(loaded, needle)
    if (!match) return setError(`No single match for “${search.trim()}”. Enter the exact item number or choose from the list.`)
    add(match)
    if (menu.data) setSearch('')
  }

  async function send() {
    setError('')
    const { sent, failed, error: failure } = await sendDraft(sessionId)
    if (failed) {
      const unclear = !(failure instanceof ApiError) || failure.unknownOutcome
      setError(unclear
        ? `Connection lost while sending “${failed.name}”. It may already be on the bill.`
        : `Could not send “${failed.name}”. ${describe(failure, {
            404: 'The item no longer exists.',
            409: 'The item was just taken off sale, or the table is fully paid or closed.',
          })}`)
      if (!unclear) void menu.refetch()
    }
    if (sent) toast(`${count(sent, 'item')} sent.`)
    await onChanged().catch(() => {})
  }

  const quantity = draft.reduce((sum, line) => sum + line.quantity, 0)
  const unsure = !busy && draft.some((line) => line.unsure)
  return (
    <section className="order-entry" aria-label="Order">
      <form onSubmit={submitSearch} role="search">
        <input
          type="search" className="search" aria-label="Find an item by number or name" placeholder="Item number or name, Enter to add"
          value={search} onChange={(event) => { setSearch(event.target.value); setError('') }} enterKeyHint="done"
        />
      </form>
      {!needle && categories.length > 1 && (
        <div className="chips" role="group" aria-label="Categories">
          <button type="button" className="chip" aria-pressed={!category} onClick={() => setCategory('')}>All</button>
          {categories.map(([id, name]) => (
            <button key={id} type="button" className="chip" aria-pressed={category === id} onClick={() => setCategory(id)}>{name}</button>
          ))}
        </div>
      )}
      {menu.isPending && <Loading label="Loading menu…" />}
      {menu.isError && !menu.data && <LoadError message={describe(menu.error)} retry={() => void menu.refetch()} />}
      {menu.data && shown.length === 0 && <p className="empty">{needle ? `No items match “${search.trim()}”.` : 'The menu has no items yet.'}</p>}
      <ul className="menu-grid">
        {shown.map((item) => (
          <li key={item.id}>
            <button type="button" onClick={() => add(item)} disabled={busy}>
              <span className="num">{item.menu_number}</span>
              <strong>{item.name}</strong>
              <span className="amount">{money(item.price_cents)}</span>
            </button>
          </li>
        ))}
      </ul>
      {(draft.length > 0 || error) && (
        <div className="draft">
          <ErrorNote>{error}</ErrorNote>
          {draft.length > 0 && <h3>Not sent yet</h3>}
          <ul>
            {draft.map((line, index) => (
              <li key={`${line.id}-${index}`}>
                <span><strong>{line.name}</strong> <small>{money(line.price * line.quantity)}</small></span>
                {line.unsure && !busy ? (
                  <span className="actions">
                    <Button onClick={() => replace(line, null)}>On the bill, remove this</Button>
                    <Button onClick={() => replace(line, { ...line, unsure: false })}>Not there, keep it</Button>
                  </span>
                ) : (
                  <fieldset disabled={busy}>
                    <Stepper label={line.name} value={line.quantity} max={999} onChange={(value) => replace(line, value === 0 ? null : { ...line, quantity: value })} />
                  </fieldset>
                )}
              </li>
            ))}
          </ul>
          {unsure && <p className="muted">Check the bill, then resolve the unclear line before sending more.</p>}
          {draft.length > 0 && <Button tone="primary" className="wide" onClick={send} busy={busy} disabled={unsure}>Send {count(quantity, 'item')}</Button>}
        </div>
      )}
    </section>
  )
}
