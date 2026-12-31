import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { fetchAll, patch, post } from '../api'
import { describe } from '../errors'
import { fold, money, moneyInput, parseMoney } from '../format'
import type { Category, MenuItem } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, useToast } from '../ui'

type Editing = { kind: 'item'; item: MenuItem | null } | { kind: 'category'; category: Category | null }

export function MenuAdmin() {
  const [editing, setEditing] = useState<Editing | null>(null)
  const [search, setSearch] = useState('')
  const categories = useQuery({ queryKey: ['menu', 'categories', 'all'], queryFn: () => fetchAll<Category>('/menu/categories?active=all') })
  const items = useQuery({ queryKey: ['menu', 'items', 'all'], queryFn: () => fetchAll<MenuItem>('/menu/items?active=all') })
  const failed = [categories, items].find((query) => query.isError)
  if (failed) return <LoadError message={describe(failed.error)} retry={() => { void categories.refetch(); void items.refetch() }} />
  if (!categories.data || !items.data) return <Loading />
  const needle = fold(search.trim())
  const shown = items.data.filter((item) => fold(`${item.menu_number} ${item.name}`).includes(needle))
  const hasActive = categories.data.some((category) => category.active)
  return (
    <>
      <div className="page-head">
        <h1>Thực đơn</h1>
        <div className="actions">
          <Button onClick={() => setEditing({ kind: 'category', category: null })}>Thêm danh mục</Button>
          <Button tone="primary" disabled={!hasActive} onClick={() => setEditing({ kind: 'item', item: null })}>Thêm món</Button>
        </div>
      </div>
      {categories.data.length === 0
        ? <p className="empty">Thêm danh mục trước (ví dụ “Món chính”), sau đó thêm món.</p>
        : <Field label="Tìm món" type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Số món hoặc tên" />}
      {categories.data.map((category) => {
        const own = shown.filter((item) => item.category.id === category.id)
        if (needle && own.length === 0) return null
        return (
          <section key={category.id} className={category.active ? 'group' : 'group inactive'}>
            <header>
              <h2>{category.name}</h2>
              {!category.active && <span className="tag">Ngừng dùng</span>}
              <Button tone="quiet" onClick={() => setEditing({ kind: 'category', category })} aria-label={`Sửa danh mục ${category.name}`}>Sửa</Button>
            </header>
            {own.length === 0 ? <p className="muted">Chưa có món.</p> : (
              <ul className="rows">
                {own.map((item) => (
                  <li key={item.id} className={item.active ? '' : 'inactive'}>
                    <span className="num">{item.menu_number}</span>
                    <strong>{item.name}</strong>
                    <span>{item.active ? money(item.price_cents) : 'Ngừng bán'}</span>
                    <Button onClick={() => setEditing({ kind: 'item', item })} aria-label={`Sửa món ${item.name}`}>Sửa</Button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )
      })}
      {editing?.kind === 'item' && <ItemForm item={editing.item} categories={categories.data} onClose={() => setEditing(null)} />}
      {editing?.kind === 'category' && <CategoryForm category={editing.category} onClose={() => setEditing(null)} />}
    </>
  )
}

function useSave(onClose: () => void, conflict: string) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const client = useQueryClient()
  const toast = useToast()
  async function save(action: () => Promise<unknown>, done: string) {
    setBusy(true)
    setError('')
    try {
      await action()
      toast(done)
      onClose()
    } catch (failure) {
      setError(describe(failure, { 409: conflict }))
      setBusy(false)
    }
    void client.invalidateQueries({ queryKey: ['menu'] })
  }
  return { error, setError, busy, save }
}

function CategoryForm({ category, onClose }: { category: Category | null; onClose: () => void }) {
  const { error, busy, save } = useSave(onClose, 'Không lưu được danh mục vì dữ liệu vừa thay đổi.')
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name')).trim()
    const active = form.get('active') === 'on'
    if (!category) return void save(() => post('/menu/categories', { name }), `Đã thêm danh mục ${name}.`)
    const change = { ...(name !== category.name && { name }), ...(active !== category.active && { active }) }
    if (Object.keys(change).length === 0) return onClose()
    void save(() => patch(`/menu/categories/${category.id}`, change), 'Đã lưu danh mục.')
  }
  return (
    <Modal title={category ? 'Sửa danh mục' : 'Thêm danh mục'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        <Field label="Tên danh mục" name="name" defaultValue={category?.name} maxLength={120} required />
        {category && <label className="check"><input type="checkbox" name="active" defaultChecked={category.active} /> Đang sử dụng</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Hủy</Button>
          <Button tone="primary" type="submit" busy={busy}>{category ? 'Lưu' : 'Thêm danh mục'}</Button>
        </div>
      </form>
    </Modal>
  )
}

function ItemForm({ item, categories, onClose }: { item: MenuItem | null; categories: Category[]; onClose: () => void }) {
  const { error, setError, busy, save } = useSave(onClose, 'Số món đã được dùng (kể cả bởi món ngừng bán), hoặc danh mục đã ngừng dùng.')
  const selectId = useId()
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name')).trim()
    const category_id = String(form.get('category_id'))
    const price_cents = parseMoney(String(form.get('price')))
    const active = form.get('active') === 'on'
    if (price_cents === null) return setError('Giá chưa đúng. Ví dụ: 12,50')
    if (!item) {
      const menu_number = String(form.get('menu_number')).trim()
      return void save(() => post('/menu/items', { menu_number, name, category_id, price_cents }), `Đã thêm món ${name}.`)
    }
    const change = {
      ...(name !== item.name && { name }),
      ...(price_cents !== item.price_cents && { price_cents }),
      ...(category_id !== item.category.id && { category_id }),
      ...(active !== item.active && { active }),
    }
    if (Object.keys(change).length === 0) return onClose()
    void save(() => patch(`/menu/items/${item.id}`, change), 'Đã lưu món.')
  }
  return (
    <Modal title={item ? `Sửa món ${item.menu_number}` : 'Thêm món'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        {!item && (
          <Field label="Số món" name="menu_number" maxLength={12} pattern="[A-Za-z0-9]{1,12}" title="1–12 chữ cái không dấu hoặc chữ số"
            hint="1–12 chữ hoặc số. Không đổi được sau khi tạo." autoCapitalize="characters" required />
        )}
        <Field label="Tên món" name="name" defaultValue={item?.name} maxLength={120} required />
        <Field label="Giá (€)" name="price" inputMode="decimal" defaultValue={item ? moneyInput(item.price_cents) : ''} placeholder="12,50"
          hint={item ? 'Giá mới chỉ áp dụng cho món gọi sau khi lưu.' : undefined} required />
        <div className="field">
          <label htmlFor={selectId}>Danh mục</label>
          <select id={selectId} name="category_id" defaultValue={item?.category.id}>
            {categories.filter((category) => category.active || category.id === item?.category.id)
              .map((category) => <option key={category.id} value={category.id}>{category.name}</option>)}
          </select>
        </div>
        {item && <label className="check"><input type="checkbox" name="active" defaultChecked={item.active} /> Đang bán</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Hủy</Button>
          <Button tone="primary" type="submit" busy={busy}>{item ? 'Lưu' : 'Thêm món'}</Button>
        </div>
      </form>
    </Modal>
  )
}
