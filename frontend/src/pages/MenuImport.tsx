import { useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { post } from '../api'
import { describe } from '../errors'
import { count } from '../format'
import { EXAMPLE, readMenuFile } from '../menuFile'
import type { Category, MenuItem } from '../types'
import { Button, ErrorNote, Field, Modal, useToast } from '../ui'

export function MenuImport({ categories, items, onClose }: { categories: Category[]; items: MenuItem[]; onClose: () => void }) {
  const [source, setSource] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const id = useId()
  const client = useQueryClient()
  const toast = useToast()
  const file = source.trim() ? readMenuFile(source, categories, items) : null
  const ready = file !== null && file.errors.length === 0

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!file || !ready) return
    setBusy(true)
    setError('')
    try {
      const done = await post<{ created: number; updated: number }>('/menu/import', file.body)
      toast(`Menu imported: ${done.created} new, ${done.updated} changed.`)
      onClose()
    } catch (failure) {
      // Importing the same file twice is harmless, so an unknown outcome needs no special care.
      setError(describe(failure, { 409: 'A category in the file is not in use, or the menu was just changed. Nothing was imported.' }))
      setBusy(false)
    }
    void client.invalidateQueries({ queryKey: ['menu'] })
  }
  return (
    <Modal title="Import menu from JSON" onClose={onClose} locked={busy}>
      <form className="stack" onSubmit={submit}>
        <p>Items are matched by number: new numbers are added, existing ones are updated. Items not in the file stay as they are.</p>
        <Field label="JSON file" type="file" accept=".json,application/json" onChange={(event) => {
          setError('')
          void event.target.files?.[0]?.text().then(setSource, () => setError('That file could not be read.'))
        }} />
        <div className="field">
          <label htmlFor={id}>Or paste the JSON here</label>
          <textarea id={id} value={source} onChange={(event) => { setSource(event.target.value); setError('') }} spellCheck={false} />
        </div>
        <details>
          <summary>Show an example</summary>
          <pre className="example">{EXAMPLE}</pre>
        </details>
        {file && !ready && (
          <div className="note note-error" role="alert">
            <ul>{file.errors.slice(0, 8).map((message, index) => <li key={index}>{message}</li>)}</ul>
            {file.errors.length > 8 && <p>And {count(file.errors.length - 8, 'more problem')}.</p>}
          </div>
        )}
        {ready && (
          <div className="note note-warn" role="status">
            <p><strong>{file.created} new, {file.updated.length} changed, {file.unchanged} unchanged.</strong></p>
            {file.newCategories.length > 0 && <p>New categories: {file.newCategories.join(', ')}</p>}
            {file.updated.length > 0 && <p>Will be changed: {file.updated.slice(0, 20).join(', ')}{file.updated.length > 20 && ' …'}</p>}
          </div>
        )}
        <ErrorNote>{error}</ErrorNote>
        <div className="actions">
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button tone="primary" type="submit" busy={busy} disabled={!ready}>Import</Button>
        </div>
      </form>
    </Modal>
  )
}
