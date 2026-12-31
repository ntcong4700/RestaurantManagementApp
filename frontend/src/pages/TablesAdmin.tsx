import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { fetchAll, patch, post } from '../api'
import { describe } from '../errors'
import { tableName } from '../format'
import type { Table } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, useToast } from '../ui'
import { byNumber } from './Tables'

export function TablesAdmin() {
  const [editing, setEditing] = useState<Table | 'new' | null>(null)
  const query = useQuery({ queryKey: ['tables', 'admin'], queryFn: () => fetchAll<Table>('/tables?active=all') })
  return (
    <>
      <div className="page-head"><h1>Manage tables</h1><Button tone="primary" onClick={() => setEditing('new')}>Add table</Button></div>
      {query.isPending && <Loading />}
      {query.isError && <LoadError message={describe(query.error)} retry={() => void query.refetch()} />}
      {query.data?.length === 0 && <p className="empty">There are no tables yet. Add the first one to start serving guests.</p>}
      <ul className="rows">
        {query.data?.toSorted(byNumber).map((table) => (
          <li key={table.id} className={table.active ? '' : 'inactive'}>
            <strong>{table.number}</strong>
            <span>{!table.active ? 'Not in use' : table.status === 'occupied' ? 'Occupied' : 'Free'}</span>
            <Button onClick={() => setEditing(table)} aria-label={`Edit ${tableName(table.number)}`}>Edit</Button>
          </li>
        ))}
      </ul>
      {editing && <TableForm table={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </>
  )
}

function TableForm({ table, onClose }: { table: Table | null; onClose: () => void }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const client = useQueryClient()
  const toast = useToast()
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const number = String(form.get('number')).trim()
    const active = form.get('active') === 'on'
    // Send only what changed, so a stale form cannot undo someone else's edit.
    const change = table && {
      ...(number !== table.number && { number }),
      ...(active !== table.active && { active }),
    }
    if (change && Object.keys(change).length === 0) return onClose()
    setBusy(true)
    setError('')
    try {
      await (table ? patch(`/tables/${table.id}`, change) : post('/tables', { number }))
      toast(table ? 'Table saved.' : `${tableName(number)} added.`)
      onClose()
    } catch (failure) {
      setError(describe(failure, { 409: 'That name is already taken, or the table is occupied and cannot be taken out of use yet.' }))
      setBusy(false)
    }
    void client.invalidateQueries({ queryKey: ['tables'] })
  }
  return (
    <Modal title={table ? `Edit ${tableName(table.number)}` : 'Add table'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        <Field label="Table name or number" name="number" defaultValue={table?.number} maxLength={64} required />
        {table && <label className="check"><input type="checkbox" name="active" defaultChecked={table.active} /> In use</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button tone="primary" type="submit" busy={busy}>{table ? 'Save' : 'Add table'}</Button>
        </div>
      </form>
    </Modal>
  )
}
