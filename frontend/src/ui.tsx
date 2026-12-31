import {
  createContext, useCallback, useContext, useEffect, useId, useRef, useState,
  type ButtonHTMLAttributes, type InputHTMLAttributes, type ReactNode,
} from 'react'
import { Icon } from './Icon'

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  tone?: 'primary' | 'plain' | 'danger' | 'quiet'
  busy?: boolean
}
export function Button({ tone = 'plain', busy, disabled, className = '', type = 'button', ...rest }: ButtonProps) {
  return (
    <button {...rest} type={type} className={`btn btn-${tone} ${className}`} disabled={disabled || busy} aria-busy={busy || undefined} />
  )
}

export function Field({ label, hint, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: string }) {
  const id = useId()
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <input id={id} aria-describedby={hint ? `${id}-hint` : undefined} {...rest} />
      {hint && <small id={`${id}-hint`}>{hint}</small>}
    </div>
  )
}

export const ErrorNote = ({ children }: { children?: ReactNode }) =>
  children ? <p className="note note-error" role="alert">{children}</p> : null

export function Loading({ label = 'Loading…' }: { label?: string }) {
  return <p className="loading" role="status">{label}</p>
}

export function LoadError({ message, retry }: { message: string; retry: () => void }) {
  return (
    <div className="note note-error" role="alert">
      <p>{message}</p>
      <Button onClick={retry}>Try again</Button>
    </div>
  )
}

export function Modal({ title, children, onClose, locked }: {
  title: string
  children: ReactNode
  onClose: () => void
  locked?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  return (
    <dialog
      ref={ref}
      aria-labelledby={id}
      onCancel={(event) => {
        event.preventDefault()
        if (!locked) onClose()
      }}
    >
      <header className="modal-head">
        <h2 id={id}>{title}</h2>
        <Button className="round" onClick={onClose} disabled={locked} aria-label="Close dialog"><Icon name="close" /></Button>
      </header>
      {children}
    </dialog>
  )
}

export function Stepper({ value, max, onChange, label, min = 0 }: {
  value: number
  max: number
  min?: number
  onChange: (value: number) => void
  label: string
}) {
  return (
    <div className="stepper" role="group" aria-label={label}>
      <button type="button" onClick={() => onChange(value - 1)} disabled={value <= min} aria-label={`Remove one ${label}`}>−</button>
      <output>{value}</output>
      <button type="button" onClick={() => onChange(value + 1)} disabled={value >= max} aria-label={`Add one ${label}`}>+</button>
    </div>
  )
}

const ToastContext = createContext<(message: string) => void>(() => {})
export const useToast = () => useContext(ToastContext)
export function ToastProvider({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState('')
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const show = useCallback((text: string) => {
    clearTimeout(timer.current)
    setMessage(text)
    timer.current = setTimeout(() => setMessage(''), 4000)
  }, [])
  return (
    <ToastContext value={show}>
      {children}
      <div className="toast" role="status" data-show={message !== ''}>{message}</div>
    </ToastContext>
  )
}
