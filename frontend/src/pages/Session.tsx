import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, ApiError, fetchAll, post } from '../api'
import { describe } from '../errors'
import { useDraft } from '../draft'
import { dateTime, money, tableName, time } from '../format'
import { rememberSession } from '../recent'
import type { OrderItem, Payment, Session } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, Stepper, useToast } from '../ui'
import { useUser } from '../user'
import { PayPanel, RefundDialog } from './Money'
import { OrderEntry } from './OrderEntry'

export function SessionPage() {
  const { id = '' } = useParams()
  // Remount per session so drafts and dialogs never carry over to another table.
  return <SessionView key={id} id={id} />
}

function SessionView({ id }: { id: string }) {
  const [view, setView] = useState<'menu' | 'bill'>('menu')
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
        <LoadError message={describe(query.error, { 400: 'Đường dẫn phiên không đúng.', 404: 'Không tìm thấy phiên này.' })} retry={() => void query.refetch()} />
        <Link to="/">Về danh sách bàn</Link>
      </>
    )
  }
  const open = session.status === 'open'
  return (
    <>
      <div className="page-head">
        <h1><Link to="/" className="back" aria-label="Về danh sách bàn">←</Link> {tableName(session.table.number)}</h1>
        <p className="muted">
          {open ? `Mở lúc ${time(session.opened_at)}` : `Đã đóng ${session.closed_at ? dateTime(session.closed_at) : ''}`}
        </p>
      </div>
      {query.isError && <ErrorNote>{describe(query.error)} Hóa đơn bên dưới có thể đã cũ.</ErrorNote>}
      {open && (
        <div className="switch" role="group" aria-label="Chọn phần hiển thị">
          <button type="button" aria-pressed={view === 'menu'} onClick={() => setView('menu')}>Gọi món</button>
          <button type="button" aria-pressed={view === 'bill'} onClick={() => setView('bill')}>Hóa đơn {money(session.totals.remaining_cents)}</button>
        </div>
      )}
      <div className={open ? 'session-grid' : 'session-grid single'} data-view={view}>
        {open && <OrderEntry sessionId={id} onChanged={refresh} />}
        <Bill session={session} payments={payments} onChanged={refresh} />
      </div>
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
    <section className="bill" aria-label="Hóa đơn">
      <h2>Hóa đơn</h2>
      {session.items.length === 0 && <p className="muted">Chưa gọi món nào.</p>}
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
                  {item.paid_qty > 0 && ` · đã trả ${item.paid_qty}/${quantity}`}
                </small>
              </div>
              <span className="amount">{money(item.unit_price_cents * quantity)}</span>
              {open && isRoot && item.remaining_qty > 0 && (
                <Button tone="quiet" onClick={() => setDialog({ kind: 'cancel', item })} aria-label={`Hủy món ${item.name_snapshot}`}>Hủy</Button>
              )}
            </li>
          )
        })}
      </ul>
      {cancelled.length > 0 && (
        <p className="muted small">Đã hủy: {cancelled.map((item) => `${item.cancelled_qty}× ${item.name_snapshot}`).join(', ')}</p>
      )}
      <dl className="totals">
        <div><dt>Tổng món</dt><dd>{money(totals.ordered_cents - totals.cancelled_cents)}</dd></div>
        <div><dt>Đã trả</dt><dd>{money(totals.paid_cents)}</dd></div>
        <div className="due"><dt>Còn lại</dt><dd>{money(totals.remaining_cents)}</dd></div>
      </dl>
      {open && unsent > 0 && <p className="note note-warn">Còn {unsent} món chưa gửi, chưa tính vào hóa đơn.</p>}
      {/* Also shown when closed if a payment result is still unresolved. */}
      <PayPanel key={user?.id} session={session} userId={user?.id ?? ''} onChanged={onChanged} />
      {open && session.can_close && <Button className="wide" onClick={() => setDialog({ kind: 'close' })}>Đóng bàn</Button>}

      {payments.isError && <LoadError message={`Chưa tải được lịch sử thanh toán. ${describe(payments.error)}`} retry={() => void payments.refetch()} />}
      {!!payments.data?.length && (
        <>
          <h3>Thanh toán</h3>
          <ul className="lines payments">
            {payments.data.map((payment) => (
              <li key={payment.id}>
                <div>
                  <strong>{payment.method === 'cash' ? 'Tiền mặt' : 'Thẻ'}</strong>
                  <small>
                    {dateTime(payment.created_at)}{payment.collected_by === user?.id && ' · bạn thu'}
                    <br />{payment.allocations.map((line) => `${line.quantity}× ${names.get(line.order_item_id) ?? 'món'}`).join(', ')}
                  </small>
                </div>
                <span className="amount">{money(payment.amount_cents)}</span>
                {isRoot && <Button tone="quiet" onClick={() => setDialog({ kind: 'refund', payment })} aria-label={`Hoàn tiền ${money(payment.amount_cents)}`}>Hoàn tiền</Button>}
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
    if (!reason.trim()) return setError('Hãy ghi lý do hủy.')
    setBusy(true)
    setError('')
    try {
      await post(`/sessions/${session.id}/items/${item.id}/cancellations`, { quantity, reason: reason.trim() })
      toast(`Đã hủy ${quantity}× ${item.name_snapshot}.`)
      onClose()
    } catch (failure) {
      const unclear = failure instanceof ApiError && failure.unknownOutcome
      setUnknown(unclear)
      setError(unclear
        ? 'Chưa rõ món đã được hủy chưa. Đóng hộp thoại và kiểm tra hóa đơn trước khi hủy lại.'
        : describe(failure, { 409: 'Món vừa được thanh toán hoặc hủy. Hãy xem lại hóa đơn.' }))
      setBusy(false)
    }
    void onChanged()
  }
  return (
    <Modal title={`Hủy ${item.name_snapshot}`} onClose={onClose} locked={busy}>
      <div className="stack">
        <div className="pick"><span>Số lượng hủy (còn {remaining} chưa trả)</span>
          <Stepper label={item.name_snapshot} value={quantity} min={1} max={remaining} onChange={setQuantity} /></div>
        <Field label="Lý do" value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} placeholder="Ví dụ: khách đổi món" />
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Giữ món</Button>
          <Button tone="danger" onClick={submit} busy={busy} disabled={unknown || remaining === 0}>Hủy {quantity} món</Button>
        </div>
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
      toast(`Đã đóng ${tableName(session.table.number)}.`)
      void navigate('/')
    } catch (failure) {
      setError(describe(failure, { 409: 'Chưa đóng được: có món mới chưa thanh toán, hoặc bàn đã được đóng.' }))
      setBusy(false)
      void onChanged()
    }
  }
  return (
    <Modal title={`Đóng ${tableName(session.table.number)}?`} onClose={onClose} locked={busy}>
      <p>{session.items.length === 0 ? 'Bàn chưa gọi món nào.' : 'Mọi món đã được thanh toán hoặc hủy.'} Bàn sẽ trở lại trạng thái trống.</p>
      <ErrorNote>{error}</ErrorNote>
      <div className="actions">
        <Button onClick={onClose} disabled={busy}>Chưa đóng</Button>
        <Button tone="primary" onClick={submit} busy={busy}>Đóng bàn</Button>
      </div>
    </Modal>
  )
}
