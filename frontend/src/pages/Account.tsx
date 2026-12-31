import { useState, type FormEvent } from 'react'
import { login, post, setGrant } from '../api'
import { Bowl } from '../Bowl'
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
        401: 'Wrong username or password, or the account is disabled.',
        429: 'Too many sign-in attempts. Wait up to 15 minutes and try again.',
      }))
      setBusy(false)
    }
  }
  return (
    <main className="center-page login">
      <h1 className="welcome">
        <Bowl />
        <span lang="vi">Xin chào</span> <strong>Restaurant</strong>
      </h1>
      <form className="card stack" onSubmit={submit}>
        <h2>Sign in</h2>
        <Field label="Username" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus />
        <Field label="Password" name="password" type="password" autoComplete="current-password" required />
        <ErrorNote>{error}</ErrorNote>
        <Button tone="primary" type="submit" busy={busy}>Sign in</Button>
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
    if (!passwordOk(next!)) return setError('The new password must be 12 to 128 characters long.')
    if (next !== again) return setError('The two new passwords do not match.')
    if (next === current) return setError('The new password must differ from the current one.')
    setBusy(true)
    setError('')
    try {
      await post('/auth/change-password', { current_password: current, new_password: next })
      toast('Password changed. Sign in again with the new password.')
      setGrant(null) // the server has revoked every session of this account
    } catch (failure) {
      setError(describe(failure, { 401: 'The current password is wrong, or your sign-in has expired.' }))
      setBusy(false)
    }
  }
  const form = (
    <form className="card stack" onSubmit={submit}>
      <h1>{forced ? 'Set a new password' : 'Change password'}</h1>
      <p className="muted">
        {forced ? 'You are using a temporary password. Choose your own to continue.' : 'You will be signed out on every device.'}
      </p>
      <Field label={forced ? 'Temporary password' : 'Current password'} name="current" type="password" autoComplete="current-password" required />
      <Field label="New password" name="next" type="password" autoComplete="new-password" hint="At least 12 characters" required />
      <Field label="Repeat new password" name="again" type="password" autoComplete="new-password" required />
      <ErrorNote>{error}</ErrorNote>
      <Button tone="primary" type="submit" busy={busy}>Change password</Button>
      {forced && <Button tone="quiet" onClick={() => setGrant(null)}>Use another account</Button>}
    </form>
  )
  return forced ? <main className="center-page">{form}</main> : <div className="narrow">{form}</div>
}
