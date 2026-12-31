import { useState, type FormEvent } from 'react'
import { login, post, setGrant } from '../api'
import { describe } from '../errors'
import { passwordOk } from '../format'
import { Button, ErrorNote, Field, useToast } from '../ui'

export function Login() {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setBusy(true)
    setError('')
    try {
      await login(String(form.get('username')).trim(), String(form.get('password')))
    } catch (failure) {
      setError(describe(failure, {
        401: 'Sai tên đăng nhập hoặc mật khẩu, hoặc tài khoản đã bị khóa.',
        429: 'Đăng nhập quá nhiều lần. Hãy chờ tối đa 15 phút rồi thử lại.',
      }))
      setBusy(false)
    }
  }
  return (
    <main className="center-page">
      <form className="card stack" onSubmit={submit}>
        <h1>Đăng nhập</h1>
        <Field label="Tên đăng nhập" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus />
        <Field label="Mật khẩu" name="password" type="password" autoComplete="current-password" required />
        <ErrorNote>{error}</ErrorNote>
        <Button tone="primary" type="submit" busy={busy}>Đăng nhập</Button>
      </form>
    </main>
  )
}

export function ChangePassword({ forced }: { forced?: boolean }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const [current, next, again] = ['current', 'next', 'again'].map((name) => String(form.get(name)))
    if (!passwordOk(next!)) return setError('Mật khẩu mới cần từ 12 đến 128 ký tự.')
    if (next !== again) return setError('Hai lần nhập mật khẩu mới chưa giống nhau.')
    if (next === current) return setError('Mật khẩu mới phải khác mật khẩu hiện tại.')
    setBusy(true)
    setError('')
    try {
      await post('/auth/change-password', { current_password: current, new_password: next })
      toast('Đã đổi mật khẩu. Hãy đăng nhập lại bằng mật khẩu mới.')
      setGrant(null) // the server has revoked every session of this account
    } catch (failure) {
      setError(describe(failure, { 401: 'Mật khẩu hiện tại không đúng, hoặc phiên đã hết hạn.' }))
      setBusy(false)
    }
  }
  const form = (
    <form className="card stack" onSubmit={submit}>
      <h1>{forced ? 'Đặt mật khẩu mới' : 'Đổi mật khẩu'}</h1>
      <p className="muted">
        {forced ? 'Bạn đang dùng mật khẩu tạm. Hãy đặt mật khẩu riêng để tiếp tục.' : 'Mọi thiết bị đang đăng nhập sẽ bị đăng xuất.'}
      </p>
      <Field label={forced ? 'Mật khẩu tạm' : 'Mật khẩu hiện tại'} name="current" type="password" autoComplete="current-password" required />
      <Field label="Mật khẩu mới" name="next" type="password" autoComplete="new-password" hint="Ít nhất 12 ký tự" required />
      <Field label="Nhập lại mật khẩu mới" name="again" type="password" autoComplete="new-password" required />
      <ErrorNote>{error}</ErrorNote>
      <Button tone="primary" type="submit" busy={busy}>Đổi mật khẩu</Button>
      {forced && <Button tone="quiet" onClick={() => setGrant(null)}>Dùng tài khoản khác</Button>}
    </form>
  )
  return forced ? <main className="center-page">{form}</main> : <div className="narrow">{form}</div>
}
