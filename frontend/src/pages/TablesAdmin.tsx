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
      <div className="page-head"><h1>Quản lý bàn</h1><Button tone="primary" onClick={() => setEditing('new')}>Thêm bàn</Button></div>
      {query.isPending && <Loading />}
      {query.isError && <LoadError message={describe(query.error)} retry={() => void query.refetch()} />}
      {query.data?.length === 0 && <p className="empty">Chưa có bàn nào. Thêm bàn đầu tiên để bắt đầu nhận khách.</p>}
      <ul className="rows">
        {query.data?.toSorted(byNumber).map((table) => (
          <li key={table.id} className={table.active ? '' : 'inactive'}>
            <strong>{table.number}</strong>
            <span>{!table.active ? 'Ngừng dùng' : table.status === 'occupied' ? 'Đang phục vụ' : 'Trống'}</span>
            <Button onClick={() => setEditing(table)} aria-label={`Sửa ${tableName(table.number)}`}>Sửa</Button>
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
      toast(table ? 'Đã lưu bàn.' : `Đã thêm ${tableName(number)}.`)
      onClose()
    } catch (failure) {
      setError(describe(failure, { 409: 'Tên bàn đã tồn tại, hoặc bàn đang phục vụ nên chưa ngừng dùng được.' }))
      setBusy(false)
    }
    void client.invalidateQueries({ queryKey: ['tables'] })
  }
  return (
    <Modal title={table ? `Sửa ${tableName(table.number)}` : 'Thêm bàn'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        <Field label="Tên hoặc số bàn" name="number" defaultValue={table?.number} maxLength={64} required />
        {table && <label className="check"><input type="checkbox" name="active" defaultChecked={table.active} /> Đang sử dụng</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Hủy</Button>
          <Button tone="primary" type="submit" busy={busy}>{table ? 'Lưu' : 'Thêm bàn'}</Button>
        </div>
      </form>
    </Modal>
  )
}
