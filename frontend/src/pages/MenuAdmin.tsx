import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useRef, useState, type FormEvent } from 'react'
import { fetchAll, patch, post, remove } from '../api'
import { describe } from '../errors'
import { count, fold, itemPrice, moneyInput, parseMoney } from '../format'
import type { Category, MenuItem, Size } from '../types'
import { Button, ErrorNote, Field, LoadError, Loading, Modal, useToast } from '../ui'
import { MenuImport } from './MenuImport'

type Editing = { kind: 'item'; item: MenuItem | null } | { kind: 'category'; category: Category | null } | { kind: 'import' }

export function MenuAdmin() {
  const [editing, setEditing] = useState<Editing | null>(null)
  const [search, setSearch] = useState('')
  const categories = useQuery({ queryKey: ['menu', 'categories', 'all'], queryFn: () => fetchAll<Category>('/menu/categories?active=all') })
  const items = useQuery({ queryKey: ['menu', 'items', 'all'], queryFn: () => fetchAll<MenuItem>('/menu/items?active=all') })
  const client = useQueryClient()
  const toast = useToast()
  const [moving, setMoving] = useState(false)
  async function move(category: Category, position: number) {
    setMoving(true)
    try {
      await patch(`/menu/categories/${category.id}`, { position })
    } catch (failure) {
      toast(describe(failure))
    }
    await client.invalidateQueries({ queryKey: ['menu'] })
    setMoving(false)
  }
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
          <Button onClick={() => setEditing({ kind: 'import' })}>Import JSON</Button>
          <Button onClick={() => setEditing({ kind: 'category', category: null })}>Add category</Button>
          <Button tone="primary" disabled={!hasActive} onClick={() => setEditing({ kind: 'item', item: null })}>Add item</Button>
        </div>
      </div>
      {categories.data.length === 0
        ? <p className="empty">Add a category first (for example “Main courses”), then add items. Or import a whole menu from JSON.</p>
        : <Field label="Find an item" type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Item number or name" />}
      {categories.data.map((category, index) => {
        const own = shown.filter((item) => item.category.id === category.id)
        if (needle && own.length === 0) return null
        return (
          <section key={category.id} className={category.active ? 'group' : 'group inactive'} data-tone={category.position % 4}>
            <header>
              <h2>{category.name}</h2>
              {!category.active && <span className="tag">Not in use</span>}
              <Button tone="quiet" onClick={() => setEditing({ kind: 'category', category })} aria-label={`Edit category ${category.name}`}>Edit</Button>
              {!needle && (
                <>
                  <Button tone="quiet" disabled={moving || index === 0} onClick={() => void move(category, index)} aria-label={`Move ${category.name} up`}>↑</Button>
                  <Button tone="quiet" disabled={moving || index === categories.data.length - 1} onClick={() => void move(category, index + 2)} aria-label={`Move ${category.name} down`}>↓</Button>
                </>
              )}
            </header>
            {own.length === 0 ? <p className="muted">No items yet.</p> : (
              <ul className="rows menu-rows">
                {own.map((item) => (
                  <li key={item.id} className={item.active ? '' : 'inactive'}>
                    <span className="num">{item.menu_number}</span>
                    <strong>{item.name}</strong>
                    <span>{item.active ? itemPrice(item) : 'Not on sale'}</span>
                    <Button onClick={() => setEditing({ kind: 'item', item })} aria-label={`Edit item ${item.name}`}>Edit</Button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )
      })}
      {editing?.kind === 'item' && <ItemForm item={editing.item} categories={categories.data} onClose={() => setEditing(null)} />}
      {editing?.kind === 'import' && <MenuImport categories={categories.data} items={items.data} onClose={() => setEditing(null)} />}
      {editing?.kind === 'category' && <CategoryForm category={editing.category} items={items.data.filter((item) => item.category.id === editing.category?.id).length} onClose={() => setEditing(null)} />}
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

function CategoryForm({ category, items, onClose }: { category: Category | null; items: number; onClose: () => void }) {
  const [deleting, setDeleting] = useState(false)
  const { error, setError, busy, save } = useSave(onClose, 'The category or its items were just changed. Check them and try again.')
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
  if (category && deleting) {
    return (
      <Modal title={`Delete ${category.name}?`} onClose={onClose} locked={busy}>
        {items > 0
          ? <p><strong>{count(items, 'item')} in this category will be deleted too.</strong> This cannot be undone. Bills and revenue stay as they are, and the item numbers can be used again.</p>
          : <p>This category has no items. Deleting it cannot be undone.</p>}
        {items > 0 && <p className="muted">To keep an item, move it to another category first. To hide the category for now, turn off “In use”.</p>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={() => { setError(''); setDeleting(false) }} disabled={busy}>Back</Button>
          <Button tone="danger" busy={busy} onClick={() => void save(() => remove(`/menu/categories/${category.id}?items=${items}`), `Category ${category.name} deleted.`)}>
            {items > 0 ? `Delete category and ${count(items, 'item')}` : 'Delete category'}
          </Button>
        </div>
      </Modal>
    )
  }
  return (
    <Modal title={category ? 'Edit category' : 'Add category'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        <Field label="Category name" name="name" defaultValue={category?.name} maxLength={120} required />
        {category && <label className="check"><input type="checkbox" name="active" defaultChecked={category.active} /> In use</label>}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          {category && <Button tone="quiet" className="delete" onClick={() => { setError(''); setDeleting(true) }} disabled={busy}>Delete…</Button>}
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
  const nextKey = useRef(0)
  const [deleting, setDeleting] = useState(false)
  const row = (size?: Size) => ({ key: nextKey.current++, name: size?.name ?? '', price: size ? moneyInput(size.price_cents) : '' })
  const [rows, setRows] = useState(() => (item?.sizes ?? []).map(row))
  const edit = (key: number, change: { name?: string; price?: string }) =>
    setRows((all) => all.map((other) => (other.key === key ? { ...other, ...change } : other)))
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name')).trim()
    const category_id = String(form.get('category_id'))
    const sizes: Size[] = []
    for (const { name: size, price } of rows) {
      const cents = parseMoney(price)
      if (cents === null) return setError(`The price of size “${size.trim()}” is not valid. Example: 12.50`)
      if (sizes.some((other) => other.name.toLowerCase() === size.trim().toLowerCase())) return setError(`Size “${size.trim()}” is listed twice.`)
      sizes.push({ name: size.trim(), price_cents: cents })
    }
    const price_cents = rows.length ? 0 : parseMoney(String(form.get('price')))
    const active = form.get('active') === 'on'
    if (price_cents === null) return setError('That price is not valid. Example: 12.50')
    if (!item) {
      const menu_number = String(form.get('menu_number')).trim()
      return void save(() => post('/menu/items', { menu_number, name, category_id, ...(sizes.length ? { sizes } : { price_cents }) }), `${name} added.`)
    }
    const change = {
      ...(name !== item.name && { name }),
      ...(JSON.stringify(sizes) !== JSON.stringify(item.sizes.map(({ name, price_cents }) => ({ name, price_cents }))) && { sizes }),
      ...(!sizes.length && price_cents !== item.price_cents && { price_cents }),
      ...(category_id !== item.category.id && { category_id }),
      ...(active !== item.active && { active }),
    }
    if (Object.keys(change).length === 0) return onClose()
    void save(() => patch(`/menu/items/${item.id}`, change), 'Item saved.')
  }
  if (item && deleting) {
    return (
      <Modal title={`Delete ${item.menu_number} ${item.name}?`} onClose={onClose} locked={busy}>
        <p>The item disappears from the menu and cannot be restored. Bills and revenue stay as they are, and the number {item.menu_number} can be used again.</p>
        <p className="muted">Only sold out for now? Go back and turn off “On sale” instead.</p>
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={() => { setError(''); setDeleting(false) }} disabled={busy}>Back</Button>
          <Button tone="danger" busy={busy} onClick={() => void save(() => remove(`/menu/items/${item.id}`), `${item.name} deleted.`)}>Delete item</Button>
        </div>
      </Modal>
    )
  }
  return (
    <Modal title={item ? `Edit item ${item.menu_number}` : 'Add item'} onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        {!item && (
          <Field label="Item number" name="menu_number" maxLength={12} pattern="[A-Za-z0-9]{1,12}" title="1–12 unaccented letters or digits"
            hint="1–12 letters or digits. Cannot be changed later." autoCapitalize="characters" required />
        )}
        <Field label="Item name" name="name" defaultValue={item?.name} maxLength={120} required />
        {rows.length === 0 && (
          <Field label="Price (€)" name="price" inputMode="decimal" defaultValue={item ? moneyInput(item.price_cents) : ''} placeholder="12.50" required />
        )}
        {rows.map(({ key, name, price }, index) => (
          <div key={key} className="size-row">
            <Field label={`Size ${index + 1}`} value={name} onChange={(event) => edit(key, { name: event.target.value })} maxLength={30} placeholder={index ? 'Groß' : 'Klein'} required />
            <Field label={`Price ${index + 1} (€)`} value={price} onChange={(event) => edit(key, { price: event.target.value })} inputMode="decimal" placeholder="12.50" required />
            <Button tone="quiet" onClick={() => setRows((all) => all.filter((other) => other.key !== key))} aria-label={`Remove size ${index + 1}`}>✕</Button>
          </div>
        ))}
        {rows.length < 10 && (
          <Button onClick={() => setRows((all) => (all.length ? [...all, row()] : [row(), row()]))}>{rows.length ? 'Add another size' : 'Different sizes and prices'}</Button>
        )}
        {item && <small>New prices only apply to items ordered after saving.</small>}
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
          {item && <Button tone="quiet" className="delete" onClick={() => { setError(''); setDeleting(true) }} disabled={busy}>Delete…</Button>}
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button tone="primary" type="submit" busy={busy}>{item ? 'Save' : 'Add item'}</Button>
        </div>
      </form>
    </Modal>
  )
}
