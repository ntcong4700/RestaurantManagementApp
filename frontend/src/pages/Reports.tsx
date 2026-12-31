import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { api } from '../api'
import { describe } from '../errors'
import { addDays, businessDate, daysInclusive, money, shortDate } from '../format'
import type { Report, Totals } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading } from '../ui'

const LIMIT = 50

export function Reports() {
  const today = businessDate()
  const [draft, setDraft] = useState({ from: addDays(today, -6), to: today })
  const [range, setRange] = useState({ ...draft, offset: 0 })
  const [error, setError] = useState('')
  // Every report view is audited, so load only on request, never by polling or focus.
  const query = useQuery({
    queryKey: ['report', range],
    queryFn: () => api<Report>(`/reports/revenue/daily?from=${range.from}&to=${range.to}&limit=${LIMIT}&offset=${range.offset}`),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnReconnect: false,
  })
  function show(from: string, to: string) {
    setDraft({ from, to })
    const days = daysInclusive(from, to)
    if (!(days >= 1)) return setError('Ngày kết thúc phải từ ngày bắt đầu trở đi.')
    if (days > 31) return setError('Mỗi lần xem tối đa 31 ngày.')
    setError('')
    if (from === range.from && to === range.to && range.offset === 0) void query.refetch()
    else setRange({ from, to, offset: 0 })
  }
  function submit(event: FormEvent) {
    event.preventDefault()
    show(draft.from, draft.to)
  }
  const report = query.data
  const peak = Math.max(1, ...(report?.days.map((day) => day.totals.gross_collected_cents) ?? []))
  return (
    <>
      <div className="page-head"><h1>Doanh thu</h1></div>
      <form className="report-filter" onSubmit={submit}>
        <Field label="Từ ngày" type="date" value={draft.from} onChange={(event) => setDraft({ ...draft, from: event.target.value })} required />
        <Field label="Đến ngày" type="date" value={draft.to} onChange={(event) => setDraft({ ...draft, to: event.target.value })} required />
        <Button tone="primary" type="submit" busy={query.isFetching}>Xem</Button>
        <Button disabled={query.isFetching} onClick={() => show(today, today)}>Hôm nay</Button>
        <Button disabled={query.isFetching} onClick={() => show(`${today.slice(0, 8)}01`, today)}>Tháng này</Button>
      </form>
      <ErrorNote>{error}</ErrorNote>
      {query.isPending && <Loading />}
      {query.isError && <LoadError message={describe(query.error)} retry={() => void query.refetch()} />}
      {report && (
        <>
          <dl className="summary">
            <div className="main"><dt>Thực thu</dt><dd>{money(report.totals.net_collected_cents)}</dd></div>
            <div><dt>Đã thu ({report.totals.payment_count} lần)</dt><dd>{money(report.totals.gross_collected_cents)}</dd></div>
            <div><dt>Đã hoàn ({report.totals.refund_count} lần)</dt><dd>{money(report.totals.refunds_cents)}</dd></div>
          </dl>
          <p className="muted">Tiền ghi nhận theo ngày tại Berlin, chưa tách VAT. Không thay thế sổ kế toán.</p>
          <h2>Theo ngày</h2>
          <TotalsTable head="Ngày" rows={report.days.map((day) => ({
            key: day.date, label: shortDate(day.date), totals: day.totals, bar: day.totals.gross_collected_cents / peak,
          }))} />
          <h2>Theo người thu</h2>
          {report.items.length === 0 ? <p className="empty">Không có giao dịch trong khoảng này.</p> : (
            <TotalsTable head="Người thu" rows={report.items.map((person) => ({
              key: person.id, label: person.username + (person.status === 'disabled' ? ' (đã khóa)' : ''), totals: person.totals,
            }))} />
          )}
          {report.total > LIMIT && (
            <div className="actions">
              <Button disabled={range.offset === 0 || query.isFetching} onClick={() => setRange({ ...range, offset: range.offset - LIMIT })}>Trang trước</Button>
              <Button disabled={range.offset + LIMIT >= report.total || query.isFetching} onClick={() => setRange({ ...range, offset: range.offset + LIMIT })}>Trang sau</Button>
            </div>
          )}
        </>
      )}
    </>
  )
}

function TotalsTable({ head, rows }: { head: string; rows: { key: string; label: string; totals: Totals; bar?: number }[] }) {
  return (
    <div className="scroll">
      <table>
        <thead><tr><th scope="col">{head}</th><th scope="col">Đã thu</th><th scope="col">Đã hoàn</th><th scope="col">Thực thu</th></tr></thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.key}>
              <th scope="row">{row.label}{!!row.bar && <span className="bar" style={{ width: `${row.bar * 100}%` }} />}</th>
              <td>{money(row.totals.gross_collected_cents)}</td>
              <td>{money(row.totals.refunds_cents)}</td>
              <td><strong>{money(row.totals.net_collected_cents)}</strong></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
