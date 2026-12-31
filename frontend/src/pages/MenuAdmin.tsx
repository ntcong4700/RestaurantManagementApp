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
        <h1>Menu</h1>
        <div className="actions">
          <Button onClick={() => setEditing({ kind: 'category', category: null })}>Add category</Button>
          <Button tone="primary" disabled={!hasActive} onClick={() => setEditing({ kind: 'item', item: null })}>Add item</Button>
        </div>
      </div>
      {categories.data.length === 0
        ? <p className="empty">Add a category first (for example “Main courses”), then add items.</p>
        : <Field label="Find an item" type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Item number or name" />}
      {categories.data.map((category) => {
        const own = shown.filter((item) => item.category.id === category.id)
        if (needle && own.length === 0) return null
        return (
          <section key={category.id} className={category.active ? 'group' : 'group inactive'}>
            <header>
              <h2>{category.name}</h2>
              {!category.active && <span className="tag">Not in use</span>}
              <Button tone="quiet" onClick={() => setEditing({ kind: 'category', category })} aria-label={`Edit category ${category.name}`}>Edit</Button>
            </header>
            {own.length === 0 ? <p className="muted">No items yet.</p> : (
              <ul className="rows">
                {own.map((item) => (
                  <li key={item.id} className={item.active ? '' : 'inactive'}>
                    <span className="num">{item.menu_number}</span>
                    <strong>{item.name}</strong>
                    <span>{item.active ? money(item.price_cents) : 'Not on sale'}</span>
                    <Button onClick={() => setEditing({ kind: 'item', item })} aria-label={`Edit item ${item.name}`}>Edit</Button>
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
  const { error, busy, save } = useSave(onClose, 'The category could not be saved because it was just changed.')
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name')).trim()
    const active = form.get('active') === 'on'
    if (!category) return void save(() => post('/menu/categories', { name }), `Category ${name} added.`)
    const change = { ...(name !== category.name && { name }), ...(active !== category.active && { active }) }
    if (Object.keys(change).length === 0) return onClose()
    void save(() => patch(`/menu/categories/${category.id}`, change), 'Category saved.')
  }
  return (
    <Modal title={category ? 'Edit category' : 'Add category'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        <Field label="Category name" name="name" defaultValue={category?.name} maxLength={120} required />
        {category && <label className="check"><input type="checkbox" name="active" defaultChecked={category.active} /> In use</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button tone="primary" type="submit" busy={busy}>{category ? 'Save' : 'Add category'}</Button>
        </div>
      </form>
    </Modal>
  )
}

function ItemForm({ item, categories, onClose }: { item: MenuItem | null; categories: Category[]; onClose: () => void }) {
  const { error, setError, busy, save } = useSave(onClose, 'That number is already taken (possibly by an item no longer on sale), or the category is not in use.')
  const selectId = useId()
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name')).trim()
    const category_id = String(form.get('category_id'))
    const price_cents = parseMoney(String(form.get('price')))
    const active = form.get('active') === 'on'
    if (price_cents === null) return setError('That price is not valid. Example: 12.50')
    if (!item) {
      const menu_number = String(form.get('menu_number')).trim()
      return void save(() => post('/menu/items', { menu_number, name, category_id, price_cents }), `${name} added.`)
    }
    const change = {
      ...(name !== item.name && { name }),
      ...(price_cents !== item.price_cents && { price_cents }),
      ...(category_id !== item.category.id && { category_id }),
      ...(active !== item.active && { active }),
    }
    if (Object.keys(change).length === 0) return onClose()
    void save(() => patch(`/menu/items/${item.id}`, change), 'Item saved.')
  }
  return (
    <Modal title={item ? `Edit item ${item.menu_number}` : 'Add item'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        {!item && (
          <Field label="Item number" name="menu_number" maxLength={12} pattern="[A-Za-z0-9]{1,12}" title="1–12 unaccented letters or digits"
            hint="1–12 letters or digits. Cannot be changed later." autoCapitalize="characters" required />
        )}
        <Field label="Item name" name="name" defaultValue={item?.name} maxLength={120} required />
        <Field label="Price (€)" name="price" inputMode="decimal" defaultValue={item ? moneyInput(item.price_cents) : ''} placeholder="12.50"
          hint={item ? 'The new price only applies to items ordered after saving.' : undefined} required />
        <div className="field">
          <label htmlFor={selectId}>Category</label>
          <select id={selectId} name="category_id" defaultValue={item?.category.id}>
            {categories.filter((category) => category.active || category.id === item?.category.id)
              .map((category) => <option key={category.id} value={category.id}>{category.name}</option>)}
          </select>
        </div>
        {item && <label className="check"><input type="checkbox" name="active" defaultChecked={item.active} /> On sale</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button tone="primary" type="submit" busy={busy}>{item ? 'Save' : 'Add item'}</Button>
        </div>
      </form>
    </Modal>
  )
}
