import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { ApiError, fetchAll } from '../api'
import { addToDraft, editDraft, sendDraft, useDraft, type DraftLine } from '../draft'
import { describe } from '../errors'
import { fold, money } from '../format'
import type { MenuItem } from '../types'
import { Button, ErrorNote, LoadError, Loading, Stepper, useToast } from '../ui'

export function OrderEntry({ sessionId, onChanged }: { sessionId: string; onChanged: () => Promise<unknown> }) {
  const { lines: draft, sending: busy } = useDraft(sessionId)
  const [search, setSearch] = useState('')
  const [category, setCategory] = useState('')
  const [error, setError] = useState('')
  const toast = useToast()
  const menu = useQuery({ queryKey: ['menu', 'items'], queryFn: () => fetchAll<MenuItem>('/menu/items'), staleTime: 30_000 })

  const items = menu.data ?? []
  const categories = [...new Map(items.map((item) => [item.category.id, item.category.name]))]
    .toSorted((a, b) => a[1].localeCompare(b[1], 'vi'))
  const needle = fold(search.trim())
  const exact = items.find((item) => fold(item.menu_number) === needle)
  const shown = items
    .filter((item) => (needle ? fold(`${item.menu_number} ${item.name}`).includes(needle) : !category || item.category.id === category))
    .toSorted((a, b) => Number(b === exact) - Number(a === exact))

  function add(item: MenuItem) {
    setError('')
    addToDraft(sessionId, item)
  }
  const replace = (line: DraftLine, next: DraftLine | null) =>
    editDraft(sessionId, (lines) => lines.flatMap((other) => (other !== line ? [other] : next ? [next] : [])))
  function submitSearch(event: FormEvent) {
    event.preventDefault()
    if (busy) return
    const match = exact ?? (needle && shown.length === 1 ? shown[0] : undefined)
    if (!match) return setError(needle ? 'Chưa xác định được món. Nhập đúng số món hoặc chọn trong danh sách.' : '')
    add(match)
    setSearch('')
  }

  async function send() {
    setError('')
    const { sent, failed, error: failure } = await sendDraft(sessionId)
    if (failed) {
      const unclear = !(failure instanceof ApiError) || failure.unknownOutcome
      setError(unclear
        ? `Mất kết nối khi gửi “${failed.name}”. Món này có thể đã vào hóa đơn.`
        : `Chưa gửi được “${failed.name}”. ${describe(failure, {
            404: 'Món không còn tồn tại.',
            409: 'Món vừa ngừng bán, hoặc bàn đã thanh toán hết hay đã đóng.',
          })}`)
      if (!unclear) void menu.refetch()
    }
    if (sent) toast(`Đã gửi ${sent} món.`)
    await onChanged().catch(() => {})
  }

  const quantity = draft.reduce((sum, line) => sum + line.quantity, 0)
  const unsure = !busy && draft.some((line) => line.unsure)
  return (
    <section className="order-entry" aria-label="Gọi món">
      <form onSubmit={submitSearch} role="search">
        <input
          type="search" className="search" aria-label="Tìm món theo số hoặc tên" placeholder="Số món hoặc tên, Enter để thêm"
          value={search} onChange={(event) => { setSearch(event.target.value); setError('') }} enterKeyHint="done"
        />
      </form>
      {!needle && categories.length > 1 && (
        <div className="chips" role="group" aria-label="Danh mục">
          <button type="button" className="chip" aria-pressed={!category} onClick={() => setCategory('')}>Tất cả</button>
          {categories.map(([id, name]) => (
            <button key={id} type="button" className="chip" aria-pressed={category === id} onClick={() => setCategory(id)}>{name}</button>
          ))}
        </div>
      )}
      {menu.isPending && <Loading label="Đang tải thực đơn…" />}
      {menu.isError && !menu.data && <LoadError message={describe(menu.error)} retry={() => void menu.refetch()} />}
      {menu.data && shown.length === 0 && <p className="empty">{needle ? `Không có món nào khớp “${search.trim()}”.` : 'Thực đơn chưa có món nào.'}</p>}
      <ul className="menu-grid">
        {shown.map((item) => (
          <li key={item.id}>
            <button type="button" onClick={() => add(item)} disabled={busy}>
              <span className="num">{item.menu_number}</span>
              <strong>{item.name}</strong>
              <span className="amount">{money(item.price_cents)}</span>
            </button>
          </li>
        ))}
      </ul>
      {(draft.length > 0 || error) && (
        <div className="draft">
          <ErrorNote>{error}</ErrorNote>
          {draft.length > 0 && <h3>Chưa gửi</h3>}
          <ul>
            {draft.map((line, index) => (
              <li key={`${line.id}-${index}`}>
                <span><strong>{line.name}</strong> <small>{money(line.price * line.quantity)}</small></span>
                {line.unsure && !busy ? (
                  <span className="actions">
                    <Button onClick={() => replace(line, null)}>Đã có, bỏ dòng này</Button>
                    <Button onClick={() => replace(line, { ...line, unsure: false })}>Chưa có, giữ lại</Button>
                  </span>
                ) : (
                  <fieldset disabled={busy}>
                    <Stepper label={line.name} value={line.quantity} max={999} onChange={(value) => replace(line, value === 0 ? null : { ...line, quantity: value })} />
                  </fieldset>
                )}
              </li>
            ))}
          </ul>
          {unsure && <p className="muted">Kiểm tra hóa đơn, rồi chọn cho dòng chưa rõ trước khi gửi tiếp.</p>}
          {draft.length > 0 && <Button tone="primary" className="wide" onClick={send} busy={busy} disabled={unsure}>Gửi {quantity} món</Button>}
        </div>
      )}
    </section>
  )
}
