import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, ApiError, fetchAll, post } from '../api'
import { describe } from '../errors'
import { Icon } from '../Icon'
import { useDraft } from '../draft'
import { count, dateTime, money, tableName, time } from '../format'
import { rememberSession } from '../recent'
import type { OrderItem, Payment, Session, Table } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, Stepper, useToast } from '../ui'
import { useUser } from '../user'
import { PayPanel, RefundDialog } from './Money'
import { OrderEntry } from './OrderEntry'
import { byNumber } from './Tables'

export function SessionPage() {
  const { id = '' } = useParams()
  // Remount per session so drafts and dialogs never carry over to another table.
  return <SessionView key={id} id={id} />
}

function SessionView({ id }: { id: string }) {
  const [view, setView] = useState<'menu' | 'bill'>('menu')
  const [moving, setMoving] = useState(false)
  const client = useQueryClient()
  const query = useQuery({
    queryKey: ['session', id],
    queryFn: () => api<Session>(`/sessions/${encodeURIComponent(id)}`),
    refetchInterval: (state) => (state.state.data?.status === 'closed' ? false : 10_000),
  })
  const payments = useQuery({
    queryKey: ['payments', id],
    queryFn: () => fetchAll<Payment>(`/sessions/${encodeURIComponent(id)}/payments`),
    refetchInterval: query.data?.status === 'open' ? 10_000 : false,
  })
  const refresh = () =>
    Promise.all([
      client.invalidateQueries({ queryKey: ['session', id] }),
      client.invalidateQueries({ queryKey: ['payments', id] }),
      client.invalidateQueries({ queryKey: ['tables'] }),
    ])

  if (query.isPending) return <Loading />
  const session = query.data
  if (!session) {
    return (
      <>
        <LoadError message={describe(query.error, { 400: 'That bill link is not valid.', 404: 'This bill was not found.' })} retry={() => void query.refetch()} />
        <Link to="/">Back to tables</Link>
      </>
    )
  }
  const open = session.status === 'open'
  return (
    <>
      <div className="page-head">
        <h1><Link to="/" className="back" aria-label="Back to tables"><Icon name="back" /></Link>{tableName(session.table.number)}</h1>
        <div className="head-side">
          <p className="muted">
            {open ? `Opened at ${time(session.opened_at)}` : `Closed ${session.closed_at ? dateTime(session.closed_at) : ''}`}
          </p>
          {open && <Button onClick={() => setMoving(true)} aria-label="Move to another table">Move</Button>}
        </div>
      </div>
      {query.isError && <ErrorNote>{describe(query.error)} The bill below may be out of date.</ErrorNote>}
      {open && (
        <div className="switch" role="group" aria-label="Choose view">
          <button type="button" aria-pressed={view === 'menu'} onClick={() => setView('menu')}>Order</button>
          <button type="button" aria-pressed={view === 'bill'} onClick={() => setView('bill')}>Bill {money(session.totals.remaining_cents)}</button>
        </div>
      )}
      <div className={open ? 'session-grid' : 'session-grid single'} data-view={view}>
        {open && <OrderEntry sessionId={id} onChanged={refresh} />}
        <Bill session={session} payments={payments} onChanged={refresh} />
      </div>
      {moving && <MoveDialog session={session} onClose={() => setMoving(false)} onChanged={refresh} />}
    </>
  )
}

type Dialog = { kind: 'cancel'; item: OrderItem } | { kind: 'refund'; payment: Payment } | { kind: 'close' }

function Bill({ session, payments, onChanged }: {
  session: Session
  payments: { data?: Payment[]; isError: boolean; error: unknown; refetch: () => unknown }
  onChanged: () => Promise<unknown>
}) {
  const user = useUser()
  const isRoot = user?.role === 'root'
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const open = session.status === 'open'
  const unsent = useDraft(session.id).lines.reduce((sum, line) => sum + line.quantity, 0)
  const names = new Map(session.items.map((item) => [item.id, item.name_snapshot]))
  const { totals } = session
  const visible = session.items.filter((item) => item.cancelled_qty < item.ordered_qty)
  const cancelled = session.items.filter((item) => item.cancelled_qty > 0)
  return (
    <section className="bill" aria-label="Bill">
      <h2>Bill</h2>
      {session.items.length === 0 && <p className="muted">Nothing ordered yet.</p>}
      <ul className="lines">
        {visible.map((item) => {
          const quantity = item.ordered_qty - item.cancelled_qty
          return (
            <li key={item.id}>
              <span className="qty">{quantity}×</span>
              <div>
                <strong>{item.name_snapshot}</strong>
                <small>
                  {item.menu_number_snapshot} · {money(item.unit_price_cents)} · {time(item.created_at)}
                  {item.paid_qty > 0 && ` · ${item.paid_qty}/${quantity} paid`}
                </small>
                {item.note && <small className="wish">{item.note}</small>}
              </div>
              <span className="amount">{money(item.unit_price_cents * quantity)}</span>
              {open && isRoot && item.remaining_qty > 0 && (
                <Button tone="quiet" onClick={() => setDialog({ kind: 'cancel', item })} aria-label={`Cancel item ${item.name_snapshot}`}>Cancel</Button>
              )}
            </li>
          )
        })}
      </ul>
      {cancelled.length > 0 && (
        <p className="muted small">Cancelled: {cancelled.map((item) => `${item.cancelled_qty}× ${item.name_snapshot}`).join(', ')}</p>
      )}
      <dl className="totals">
        <div><dt>Items total</dt><dd>{money(totals.ordered_cents - totals.cancelled_cents)}</dd></div>
        <div><dt>Paid</dt><dd>{money(totals.paid_cents)}</dd></div>
        <div className="due"><dt>Remaining</dt><dd>{money(totals.remaining_cents)}</dd></div>
      </dl>
      {open && unsent > 0 && <p className="note note-warn">{count(unsent, 'item')} not sent yet, so not on this bill.</p>}
      {/* Also shown when closed if a payment result is still unresolved. */}
      <PayPanel key={user?.id} session={session} userId={user?.id ?? ''} onChanged={onChanged} />
      {open && session.can_close && <Button className="wide" onClick={() => setDialog({ kind: 'close' })}>Close table</Button>}

      {payments.isError && <LoadError message={`Could not load the payment history. ${describe(payments.error)}`} retry={() => void payments.refetch()} />}
      {!!payments.data?.length && (
        <>
          <h3>Payments</h3>
          <ul className="lines payments">
            {payments.data.map((payment) => (
              <li key={payment.id}>
                <div>
                  <strong>{payment.method === 'cash' ? 'Cash' : 'Card'}</strong>
                  <small>
                    {dateTime(payment.created_at)}{payment.collected_by === user?.id && ' · collected by you'}
                    <br />{payment.allocations.map((line) => `${line.quantity}× ${names.get(line.order_item_id) ?? 'item'}`).join(', ')}
                  </small>
                </div>
                <span className="amount">{money(payment.amount_cents)}</span>
                {isRoot && <Button tone="quiet" onClick={() => setDialog({ kind: 'refund', payment })} aria-label={`Refund ${money(payment.amount_cents)}`}>Refund</Button>}
              </li>
            ))}
          </ul>
        </>
      )}
      {dialog?.kind === 'cancel' && <CancelDialog session={session} item={dialog.item} onClose={() => setDialog(null)} onChanged={onChanged} />}
      {dialog?.kind === 'close' && <CloseDialog session={session} onClose={() => setDialog(null)} onChanged={onChanged} />}
      {dialog?.kind === 'refund' && (
        <RefundDialog payment={dialog.payment} names={names} userId={user?.id ?? ''} onClose={() => setDialog(null)} onChanged={onChanged} />
      )}
    </section>
  )
}

function CancelDialog({ session, item, onClose, onChanged }: { session: Session; item: OrderItem; onClose: () => void; onChanged: () => Promise<unknown> }) {
  // Follow live data: someone may take a payment while this dialog is open.
  const remaining = session.items.find((line) => line.id === item.id)?.remaining_qty ?? 0
  const [wanted, setQuantity] = useState(1)
  const [reason, setReason] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [unknown, setUnknown] = useState(false)
  const toast = useToast()
  const quantity = Math.min(wanted, remaining)
  async function submit() {
    if (!reason.trim()) return setError('Enter a reason for cancelling.')
    setBusy(true)
    setError('')
    try {
      await post(`/sessions/${session.id}/items/${item.id}/cancellations`, { quantity, reason: reason.trim() })
      toast(`Cancelled ${quantity}× ${item.name_snapshot}.`)
      onClose()
    } catch (failure) {
      const unclear = failure instanceof ApiError && failure.unknownOutcome
      setUnknown(unclear)
      setError(unclear
        ? 'It is unclear whether the item was cancelled. Close this dialog and check the bill before trying again.'
        : describe(failure, { 409: 'This item was just paid or cancelled. Check the bill.' }))
      setBusy(false)
    }
    void onChanged()
  }
  return (
    <Modal title={`Cancel ${item.name_snapshot}`} onClose={onClose} locked={busy}>
      <div className="stack">
        <div className="pick"><span>Quantity to cancel ({remaining} unpaid)</span>
          <Stepper label={item.name_snapshot} value={quantity} min={1} max={remaining} onChange={setQuantity} /></div>
        <Field label="Reason" value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} placeholder="For example: guest changed their mind" />
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Keep item</Button>
          <Button tone="danger" onClick={submit} busy={busy} disabled={unknown || remaining === 0}>Cancel {count(quantity, 'item')}</Button>
        </div>
      </div>
    </Modal>
  )
}

function MoveDialog({ session, onClose, onChanged }: { session: Session; onClose: () => void; onChanged: () => Promise<unknown> }) {
  const [wanted, setWanted] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const client = useQueryClient()
  const toast = useToast()
  const tables = useQuery({ queryKey: ['tables'], queryFn: () => fetchAll<Table>('/tables'), refetchOnMount: 'always', refetchInterval: 10_000 })
  const free = tables.data?.filter((table) => table.status === 'available').toSorted(byNumber)
  // Drops out by itself when someone else opens the chosen table meanwhile.
  const target = free?.find((table) => table.id === wanted)
  async function submit() {
    if (!target) return
    setBusy(true)
    setError('')
    try {
      const moved = await post<Session>(`/sessions/${session.id}/move`, { table_id: target.id })
      client.setQueryData(['session', session.id], moved)
      toast(`${tableName(session.table.number)} moved to ${tableName(target.number)}.`)
      onClose()
    } catch (failure) {
      setError(failure instanceof ApiError && failure.unknownOutcome
        ? 'It is unclear whether the table was changed. Close this dialog and check the table name at the top.'
        : describe(failure, { 409: 'That table was just taken, or this bill was moved or closed. Choose again.' }))
      setBusy(false)
    }
    void onChanged()
  }
  return (
    <Modal title={`Move ${tableName(session.table.number)}`} onClose={onClose} locked={busy}>
      <p>Orders, notes and payments move along. Choose a free table:</p>
      {tables.isPending && <Loading />}
      {tables.isError && <LoadError message={describe(tables.error)} retry={() => void tables.refetch()} />}
      {free?.length === 0 && <p className="empty">No table is free right now.</p>}
      {!!free?.length && (
        <div className="choices" role="group" aria-label="Free tables">
          {free.map((table) => (
            <button key={table.id} type="button" className="btn" aria-pressed={table === target} disabled={busy} onClick={() => { setWanted(table.id); setError('') }}>
              {tableName(table.number)}
            </button>
          ))}
        </div>
      )}
      <ErrorNote>{error}</ErrorNote>
      <div className="actions">
        <Button onClick={onClose} disabled={busy}>Stay here</Button>
        <Button tone="primary" onClick={submit} busy={busy} disabled={!target}>{target ? `Move to ${tableName(target.number)}` : 'Move'}</Button>
      </div>
    </Modal>
  )
}

function CloseDialog({ session, onClose, onChanged }: { session: Session; onClose: () => void; onChanged: () => Promise<unknown> }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const client = useQueryClient()
  const navigate = useNavigate()
  const toast = useToast()
  async function submit() {
    setBusy(true)
    setError('')
    try {
      const closed = await post<Session>(`/sessions/${session.id}/close`)
      client.setQueryData(['session', session.id], closed)
      rememberSession({ id: closed.id, table: closed.table.number, closedAt: closed.closed_at ?? new Date().toISOString() })
      void client.invalidateQueries({ queryKey: ['tables'] })
      toast(`${tableName(session.table.number)} closed.`)
      void navigate('/')
    } catch (failure) {
      setError(describe(failure, { 409: 'Could not close: there are new unpaid items, or the table is already closed.' }))
      setBusy(false)
      void onChanged()
    }
  }
  return (
    <Modal title={`Close ${tableName(session.table.number)}?`} onClose={onClose} locked={busy}>
      <p>{session.items.length === 0 ? 'Nothing was ordered at this table.' : 'Every item has been paid or cancelled.'} The table will be free again.</p>
      <ErrorNote>{error}</ErrorNote>
      <div className="actions">
        <Button onClick={onClose} disabled={busy}>Keep open</Button>
        <Button tone="primary" onClick={submit} busy={busy}>Close table</Button>
      </div>
    </Modal>
  )
}
