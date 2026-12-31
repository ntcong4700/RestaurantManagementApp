import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { api, fetchAll, patch } from '../api'
import { describe } from '../errors'
import { passwordOk, randomText } from '../format'
import type { Staff } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, useToast } from '../ui'

type Dialog = { kind: 'create' } | { kind: 'reset' | 'status'; staff: Staff }

export function StaffPage() {
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const query = useQuery({ queryKey: ['staff'], queryFn: () => fetchAll<Staff>('/users') })
  const close = () => setDialog(null)
  return (
    <>
      <div className="page-head"><h1>Staff</h1><Button tone="primary" onClick={() => setDialog({ kind: 'create' })}>Add staff</Button></div>
      {query.isPending && <Loading />}
      {query.isError && <LoadError message={describe(query.error)} retry={() => void query.refetch()} />}
      {query.data?.length === 0 && <p className="empty">There are no staff accounts yet.</p>}
      <ul className="rows staff-rows">
        {query.data?.map((staff) => (
          <li key={staff.id} className={staff.status === 'active' ? '' : 'inactive'}>
            <strong>{staff.username}</strong>
            <span>{staff.status === 'disabled' ? 'Disabled' : staff.must_change_password ? 'Must change password' : 'Active'}</span>
            <Button onClick={() => setDialog({ kind: 'reset', staff })} aria-label={`Reset password for ${staff.username}`}>Reset password</Button>
            <Button onClick={() => setDialog({ kind: 'status', staff })} aria-label={`${staff.status === 'active' ? 'Disable' : 'Enable'} ${staff.username}`}>
              {staff.status === 'active' ? 'Disable' : 'Enable'}
            </Button>
          </li>
        ))}
      </ul>
      {dialog?.kind === 'create' && <PasswordForm staff={null} onClose={close} />}
      {dialog?.kind === 'reset' && <PasswordForm staff={dialog.staff} onClose={close} />}
      {dialog?.kind === 'status' && <StatusDialog staff={dialog.staff} onClose={close} />}
    </>
  )
}

function PasswordForm({ staff, onClose }: { staff: Staff | null; onClose: () => void }) {
  const [password, setPassword] = useState(() => randomText(14))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState('')
  const client = useQueryClient()
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const username = staff?.username ?? String(new FormData(event.currentTarget).get('username')).trim()
    if (!passwordOk(password)) return setError('The temporary password must be 12 to 128 characters long.')
    setBusy(true)
    setError('')
    try {
      await api(staff ? `/users/${staff.id}/reset-password` : '/users', { method: 'POST', body: staff ? { password } : { username, password } })
      setDone(username)
    } catch (failure) {
      setError(describe(failure, { 409: 'That username is already taken.' }))
    }
    setBusy(false)
    void client.invalidateQueries({ queryKey: ['staff'] })
  }
  const title = staff ? `Reset password for ${staff.username}` : 'Add staff'
  if (done) {
    return (
      <Modal title="Give these details to the staff member" onClose={onClose} locked>
        <dl className="credentials"><dt>Username</dt><dd>{done}</dd><dt>Temporary password</dt><dd>{password}</dd></dl>
        <p className="muted">You cannot see this password again after closing. They must change it when they first sign in.</p>
        <div className="actions"><Button tone="primary" onClick={onClose}>I have noted it</Button></div>
      </Modal>
    )
  }
  return (
    <Modal title={title} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        {!staff && (
          <Field label="Username" name="username" autoComplete="off" autoCapitalize="none" spellCheck={false} minLength={3} maxLength={64}
            pattern="[A-Za-z0-9][A-Za-z0-9_.\-]{2,63}" title="3–64 characters: unaccented letters, digits, dots, underscores or hyphens"
            hint="Unaccented letters, digits, dots, underscores or hyphens" required />
        )}
        <Field label="Temporary password" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="off" spellCheck={false} hint="At least 12 characters" required />
        {staff && <p className="muted">{staff.username} will be signed out on every device.</p>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button tone="primary" type="submit" busy={busy}>{staff ? 'Reset password' : 'Add staff'}</Button>
        </div>
      </form>
    </Modal>
  )
}

function StatusDialog({ staff, onClose }: { staff: Staff; onClose: () => void }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const client = useQueryClient()
  const toast = useToast()
  const disabling = staff.status === 'active'
  async function submit() {
    setBusy(true)
    setError('')
    try {
      await patch(`/users/${staff.id}/status`, { status: disabling ? 'disabled' : 'active' })
      toast(disabling ? `${staff.username} disabled.` : `${staff.username} enabled.`)
      onClose()
    } catch (failure) {
      setError(describe(failure))
      setBusy(false)
    }
    void client.invalidateQueries({ queryKey: ['staff'] })
  }
  return (
    <Modal title={`${disabling ? 'Disable' : 'Enable'} ${staff.username}?`} onClose={onClose} locked={busy}>
      <p>{disabling ? 'They are signed out immediately and cannot sign in again. Their payment history is kept.' : 'They can sign in again with their existing password.'}</p>
      <ErrorNote>{error}</ErrorNote>
      <div className="actions">
        <Button onClick={onClose} disabled={busy}>Cancel</Button>
        <Button tone={disabling ? 'danger' : 'primary'} onClick={submit} busy={busy}>{disabling ? 'Disable' : 'Enable'}</Button>
      </div>
    </Modal>
  )
}
