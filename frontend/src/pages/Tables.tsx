import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { fetchAll, post } from '../api'
import { Bowl } from '../Bowl'
import { describe } from '../errors'
import { tableName } from '../format'
import type { Session, Table } from '../types'
import { Button, ErrorNote, LoadError, Loading, Modal } from '../ui'
import { useUser } from '../user'

export const byNumber = (a: Table, b: Table) => a.number.localeCompare(b.number, 'en', { numeric: true })

export function Tables() {
  const [filter, setFilter] = useState<'all' | Table['status']>('all')
  const [opening, setOpening] = useState<Table | null>(null)
  const user = useUser()
  const query = useQuery({
    queryKey: ['tables'],
    queryFn: () => fetchAll<Table>('/tables'),
    refetchInterval: 10_000,
  })
  if (query.isPending) return <Loading />
  if (!query.data) return <LoadError message={describe(query.error)} retry={() => void query.refetch()} />
  const tables = query.data.toSorted(byNumber)
  const count = (status: Table['status']) => tables.filter((table) => table.status === status).length
  const shown = tables.filter((table) => filter === 'all' || table.status === filter)
  return (
    <>
      <section className="hello" aria-label="Welcome">
        <Bowl />
        <p><strong><span lang="vi">Xin chào</span>, {user?.username}!</strong> <span>Welcome to the restaurant. Who is hungry today?</span></p>
      </section>
      <div className="page-head">
        <h1>Tables</h1>
        <div className="chips" role="group" aria-label="Filter tables">
          {([['all', `All ${tables.length}`], ['available', `Free ${count('available')}`], ['occupied', `Occupied ${count('occupied')}`]] as const)
            .map(([value, label]) => (
              <button key={value} type="button" className="chip" aria-pressed={filter === value} onClick={() => setFilter(value)}>{label}</button>
            ))}
        </div>
      </div>
      {query.isError && <ErrorNote>{describe(query.error)} The list below may be out of date.</ErrorNote>}
      {tables.length === 0 && (
        <div className="empty">
          <p>There are no tables yet.</p>
          {user?.role === 'root' ? <Link className="btn btn-primary" to="/admin/tables">Add table</Link> : <p className="muted">Ask the manager to add tables.</p>}
        </div>
      )}
      {tables.length > 0 && shown.length === 0 && <p className="empty">No tables with this status.</p>}
      <ul className="table-grid">
        {shown.map((table) => (
          <li key={table.id}>
            {table.current_session_id ? (
              <Link className="table-tile occupied" to={`/sessions/${table.current_session_id}`}>
                <strong>{table.number}</strong><span>Occupied</span>
              </Link>
            ) : (
              <button type="button" className="table-tile" onClick={() => setOpening(table)}>
                <strong>{table.number}</strong><span>Free</span>
              </button>
            )}
          </li>
        ))}
      </ul>
      {opening && <OpenTable table={opening} onClose={() => setOpening(null)} />}
    </>
  )
}

function OpenTable({ table, onClose }: { table: Table; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const navigate = useNavigate()
  const client = useQueryClient()
  async function open() {
    setBusy(true)
    setError('')
    try {
      const session = await post<Session>(`/tables/${table.id}/sessions`)
      client.setQueryData(['session', session.id], session)
      void client.invalidateQueries({ queryKey: ['tables'] })
      void navigate(`/sessions/${session.id}`)
    } catch (failure) {
      setError(describe(failure, { 409: 'This table was just opened or is no longer in use. Close this dialog to see its current status.' }))
      setBusy(false)
      void client.invalidateQueries({ queryKey: ['tables'] })
    }
  }
  return (
    <Modal title={`Open ${tableName(table.number)}?`} onClose={onClose} locked={busy}>
      <p>The table becomes “Occupied” and you can start ordering.</p>
      <ErrorNote>{error}</ErrorNote>
      <div className="actions">
        <Button onClick={onClose} disabled={busy}>Cancel</Button>
        <Button tone="primary" onClick={open} busy={busy}>Open table</Button>
      </div>
    </Modal>
  )
}
