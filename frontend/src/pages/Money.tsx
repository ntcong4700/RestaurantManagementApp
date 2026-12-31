import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, ApiError } from '../api'
import { describe } from '../errors'
import { dateTime, money, tableName } from '../format'
import { useIntent } from '../intent'
import type { Payment, RefundPage, Session } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, Stepper, useToast } from '../ui'

const MAX_LINES = 100 // backend limit for one payment or refund

type Choice = { id: string; name: string; note?: string; price: number; max: number }

/** Quantities are clamped to live data, so another till's payment cannot be charged twice. */
function useSelection(choices: Choice[]) {
  const [wanted, setWanted] = useState<Record<string, number>>({})
  const lines = choices.map((choice) => ({ ...choice, quantity: Math.min(wanted[choice.id] ?? 0, choice.max) }))
  const chosen = lines.filter((line) => line.quantity > 0)
  return {
    lines,
    chosen,
    cents: chosen.reduce((sum, line) => sum + line.price * line.quantity, 0),
    set: (id: string, quantity: number) => setWanted((all) => ({ ...all, [id]: quantity })),
    all: () => setWanted(Object.fromEntries(choices.map((choice) => [choice.id, choice.max]))),
    clear: () => setWanted({}),
  }
}

function Picker({ selection, disabled }: { selection: ReturnType<typeof useSelection>; disabled: boolean }) {
  return (
    <fieldset disabled={disabled} className="picker">
      <div className="actions start">
        <Button onClick={selection.all}>Select all</Button>
        <Button tone="quiet" onClick={selection.clear} disabled={selection.chosen.length === 0}>Clear</Button>
      </div>
      <ul>
        {selection.lines.map((line) => (
          <li key={line.id} className="pick">
            <span><strong>{line.name}</strong><small>{money(line.price)} · {line.max} left</small>{line.note && <small className="wish">{line.note}</small>}</span>
            <Stepper label={line.name} value={line.quantity} max={line.max} onChange={(value) => selection.set(line.id, value)} />
          </li>
        ))}
      </ul>
    </fieldset>
  )
}

/** Shown while we do not know whether the server recorded the operation. */
function Unresolved({ what, cents, busy, onRetry, onDiscard }: { what: string; cents: number; busy: boolean; onRetry: () => void; onDiscard: () => void }) {
  const [checking, setChecking] = useState(false)
  return (
    <div className="note note-warn" role="alert">
      <p><strong>It is unclear whether the {what} of {money(cents)} went through.</strong> Press “Check again” to confirm. It will not be recorded twice.</p>
      <div className="actions start">
        <Button tone="primary" onClick={onRetry} busy={busy}>Check again</Button>
        {checking
          ? <Button tone="danger" onClick={onDiscard} disabled={busy}>I checked the history, dismiss</Button>
          : <Button tone="quiet" onClick={() => setChecking(true)} disabled={busy}>Dismiss…</Button>}
      </div>
    </div>
  )
}

export function PayPanel({ session, userId, onChanged }: { session: Session; userId: string; onChanged: () => Promise<unknown> }) {
  const intent = useIntent<{ payment: Payment }>(`rma.pay.${userId}.${session.id}`)
  const [open, setOpen] = useState(false)
  const [method, setMethod] = useState<Payment['method']>('cash')
  const [error, setError] = useState('')
  const toast = useToast()
  const selection = useSelection(session.items.filter((item) => item.remaining_qty > 0)
    .map((item) => ({ id: item.id, name: item.name_snapshot, note: item.note, price: item.unit_price_cents, max: item.remaining_qty })))

  async function run(next: Parameters<typeof intent.run>[0]) {
    setError('')
    try {
      const receipt = await intent.run(next)
      if (!receipt) return
      toast(`${money(receipt.payment.amount_cents)} ${receipt.payment.method === 'cash' ? 'cash' : 'card'} payment recorded.`)
      selection.clear()
      setOpen(false)
    } catch (failure) {
      const unknown = failure instanceof ApiError && failure.unknownOutcome
      if (unknown) setOpen(false)
      setError(unknown ? '' : describe(failure, { 409: 'Payment not taken: an item was just paid or cancelled. Select again.' }))
    }
    void onChanged()
  }
  if (intent.pending && !open) {
    return (
      <>
        <Unresolved what="payment" cents={intent.pending.cents} busy={intent.busy} onRetry={() => void run(null)} onDiscard={() => { intent.discard(); setError('') }} />
        <ErrorNote>{error}</ErrorNote>
      </>
    )
  }
  const tooMany = selection.chosen.length > MAX_LINES
  return (
    <>
      {!open && <ErrorNote>{error}</ErrorNote>}
      {session.totals.remaining_qty > 0 && (
        <Button tone="primary" className="wide" onClick={() => { setError(''); selection.all(); setOpen(true) }}>Take payment</Button>
      )}
      {open && (
        <Modal title={`Take payment: ${tableName(session.table.number)}`} onClose={() => setOpen(false)} locked={intent.busy}>
          <Picker selection={selection} disabled={intent.busy} />
          <div className="switch" role="group" aria-label="Payment method">
            <button type="button" disabled={intent.busy} aria-pressed={method === 'cash'} onClick={() => setMethod('cash')}>Cash</button>
            <button type="button" disabled={intent.busy} aria-pressed={method === 'card'} onClick={() => setMethod('card')}>Card</button>
          </div>
          {method === 'card' && <p className="muted">Charge the card on your card terminal first. This app only records the payment.</p>}
          <ErrorNote>{tooMany ? `A payment can cover up to ${MAX_LINES} lines. Select fewer and take several payments.` : error}</ErrorNote>
          <Button
            tone="primary" className="wide" busy={intent.busy} disabled={selection.chosen.length === 0 || tooMany}
            // Explicit lines, not "pay all": charge exactly what is on screen.
            onClick={() => void run({
              path: `/sessions/${session.id}/payments`, cents: selection.cents,
              body: { method, items: selection.chosen.map((line) => ({ order_item_id: line.id, quantity: line.quantity })) },
            })}
          >
            Take {money(selection.cents)}
          </Button>
        </Modal>
      )}
    </>
  )
}

export function RefundDialog({ payment, names, userId, onClose, onChanged }: {
  payment: Payment
  names: Map<string, string>
  userId: string
  onClose: () => void
  onChanged: () => Promise<unknown>
}) {
  const path = `/payments/${payment.id}/refunds`
  const intent = useIntent<{ refund: { amount_cents: number } }>(`rma.refund.${userId}.${payment.id}`)
  const [reason, setReason] = useState('')
  const [error, setError] = useState('')
  const client = useQueryClient()
  const toast = useToast()
  const query = useQuery({ queryKey: ['refunds', payment.id], queryFn: () => api<RefundPage>(`${path}?limit=100`), staleTime: 0 })
  const selection = useSelection((query.data?.refundable.allocations ?? []).filter((line) => line.remaining_qty > 0)
    .map((line) => ({ id: line.payment_allocation_id, name: names.get(line.order_item_id) ?? 'Item', price: line.unit_price_cents, max: line.remaining_qty })))

  async function run(next: Parameters<typeof intent.run>[0]) {
    setError('')
    try {
      const receipt = await intent.run(next)
      if (!receipt) return
      toast(`${money(receipt.refund.amount_cents)} refund recorded.`)
      onClose()
    } catch (failure) {
      const unknown = failure instanceof ApiError && failure.unknownOutcome
      setError(unknown ? '' : describe(failure, { 409: 'Not refunded: an item was just refunded. Select again.' }))
    }
    void client.invalidateQueries({ queryKey: ['refunds', payment.id] })
    void client.invalidateQueries({ queryKey: ['report'] })
    void onChanged()
  }
  function submit() {
    if (!reason.trim()) return setError('Enter a reason for the refund.')
    void run({
      path, cents: selection.cents,
      body: { reason: reason.trim(), items: selection.chosen.map((line) => ({ payment_allocation_id: line.id, quantity: line.quantity })) },
    })
  }
  const tooMany = selection.chosen.length > MAX_LINES
  return (
    <Modal title={`Refund from ${money(payment.amount_cents)} payment`} onClose={onClose} locked={intent.busy}>
      <div className="stack">
        {query.isPending && <Loading />}
        {query.isError && <LoadError message={describe(query.error)} retry={() => void query.refetch()} />}
        {!!query.data?.items.length && (
          <div>
            <h3>Already refunded</h3>
            <ul className="plain">
              {query.data.items.map((refund) => <li key={refund.id}>{money(refund.amount_cents)} · {dateTime(refund.created_at)} · {refund.reason}</li>)}
            </ul>
          </div>
        )}
        {intent.pending ? (
          <>
            <Unresolved what="refund" cents={intent.pending.cents} busy={intent.busy} onRetry={() => void run(null)} onDiscard={() => { intent.discard(); setError('') }} />
            <ErrorNote>{error}</ErrorNote>
          </>
        ) : query.data && (selection.lines.length === 0 ? <p>This payment has been fully refunded.</p> : (
          <>
            <Picker selection={selection} disabled={intent.busy} />
            <Field label="Reason" value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} disabled={intent.busy} />
            <p className="muted">This only records the refund. You still need to give the guest their money. Refunded items do not return to the bill.</p>
            <ErrorNote>{tooMany ? `A refund can cover up to ${MAX_LINES} lines.` : error}</ErrorNote>
            <Button tone="danger" className="wide" busy={intent.busy} disabled={selection.chosen.length === 0 || tooMany} onClick={submit}>Refund {money(selection.cents)}</Button>
          </>
        ))}
      </div>
    </Modal>
  )
}
