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
      <div className="page-head"><h1>Nhân viên</h1><Button tone="primary" onClick={() => setDialog({ kind: 'create' })}>Thêm nhân viên</Button></div>
      {query.isPending && <Loading />}
      {query.isError && <LoadError message={describe(query.error)} retry={() => void query.refetch()} />}
      {query.data?.length === 0 && <p className="empty">Chưa có nhân viên nào.</p>}
      <ul className="rows">
        {query.data?.map((staff) => (
          <li key={staff.id} className={staff.status === 'active' ? '' : 'inactive'}>
            <strong>{staff.username}</strong>
            <span>{staff.status === 'disabled' ? 'Đã khóa' : staff.must_change_password ? 'Chờ đổi mật khẩu' : 'Đang hoạt động'}</span>
            <Button onClick={() => setDialog({ kind: 'reset', staff })} aria-label={`Đặt lại mật khẩu ${staff.username}`}>Đặt lại mật khẩu</Button>
            <Button onClick={() => setDialog({ kind: 'status', staff })} aria-label={`${staff.status === 'active' ? 'Khóa' : 'Mở khóa'} ${staff.username}`}>
              {staff.status === 'active' ? 'Khóa' : 'Mở khóa'}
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
    if (!passwordOk(password)) return setError('Mật khẩu tạm cần từ 12 đến 128 ký tự.')
    setBusy(true)
    setError('')
    try {
      await api(staff ? `/users/${staff.id}/reset-password` : '/users', { method: 'POST', body: staff ? { password } : { username, password } })
      setDone(username)
    } catch (failure) {
      setError(describe(failure, { 409: 'Tên đăng nhập này đã có người dùng.' }))
    }
    setBusy(false)
    void client.invalidateQueries({ queryKey: ['staff'] })
  }
  const title = staff ? `Đặt lại mật khẩu ${staff.username}` : 'Thêm nhân viên'
  if (done) {
    return (
      <Modal title="Đưa thông tin này cho nhân viên" onClose={onClose} locked>
        <dl className="credentials"><dt>Tên đăng nhập</dt><dd>{done}</dd><dt>Mật khẩu tạm</dt><dd>{password}</dd></dl>
        <p className="muted">Mật khẩu không xem lại được sau khi đóng. Nhân viên phải đổi mật khẩu ở lần đăng nhập đầu.</p>
        <div className="actions"><Button tone="primary" onClick={onClose}>Đã ghi lại</Button></div>
      </Modal>
    )
  }
  return (
    <Modal title={title} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        {!staff && (
          <Field label="Tên đăng nhập" name="username" autoComplete="off" autoCapitalize="none" spellCheck={false} minLength={3} maxLength={64}
            pattern="[A-Za-z0-9][A-Za-z0-9_.\-]{2,63}" title="3–64 ký tự: chữ không dấu, số, dấu chấm, gạch dưới, gạch ngang"
            hint="Chữ không dấu, số, dấu chấm, gạch dưới hoặc gạch ngang" required />
        )}
        <Field label="Mật khẩu tạm" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="off" spellCheck={false} hint="Ít nhất 12 ký tự" required />
        {staff && <p className="muted">{staff.username} sẽ bị đăng xuất khỏi mọi thiết bị.</p>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Hủy</Button>
          <Button tone="primary" type="submit" busy={busy}>{staff ? 'Đặt lại mật khẩu' : 'Thêm nhân viên'}</Button>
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
      toast(disabling ? `Đã khóa ${staff.username}.` : `Đã mở khóa ${staff.username}.`)
      onClose()
    } catch (failure) {
      setError(describe(failure))
      setBusy(false)
    }
    void client.invalidateQueries({ queryKey: ['staff'] })
  }
  return (
    <Modal title={`${disabling ? 'Khóa' : 'Mở khóa'} ${staff.username}?`} onClose={onClose} locked={busy}>
      <p>{disabling ? 'Nhân viên bị đăng xuất ngay và không đăng nhập lại được. Lịch sử thu tiền vẫn giữ nguyên.' : 'Nhân viên có thể đăng nhập lại bằng mật khẩu hiện có.'}</p>
      <ErrorNote>{error}</ErrorNote>
      <div className="actions">
        <Button onClick={onClose} disabled={busy}>Hủy</Button>
        <Button tone={disabling ? 'danger' : 'primary'} onClick={submit} busy={busy}>{disabling ? 'Khóa' : 'Mở khóa'}</Button>
      </div>
    </Modal>
  )
}
