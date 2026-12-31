import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, fetchAll, getGrant, setGrant } from './api'
import { addToDraft, draftState, editDraft, forgetMemory, sendDraft } from './draft'
import { addDays, businessDate, daysInclusive, fold, moneyInput, parseMoney, passwordOk, randomText, shortDate, tableName } from './format'
import { readIntent, runIntent } from './intent'
import { EXAMPLE, readMenuFile } from './menuFile'
import type { Category, Grant, MenuItem } from './types'

const grant = (n: number, id = 'u1'): Grant => ({
  access_token: `a${n}`, refresh_token: `r${n}`, access_expires_at: '', refresh_expires_at: '',
  user: { id, username: 'x', role: 'staff', must_change_password: false },
})
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const fail = (status: number) => json(status, { error: { code: 'x' }, request_id: 'req' })
const fetchMock = vi.fn<typeof fetch>()
const header = (call: number, name: string) =>
  (fetchMock.mock.calls[call]![1]!.headers as Record<string, string>)[name]

beforeEach(() => {
  sessionStorage.clear()
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
  setGrant(grant(1))
})
afterEach(() => vi.unstubAllGlobals())

describe('format', () => {
  it('parses money exactly and rejects ambiguous input', () => {
    expect(['12', '12,5', '12.50', '0,07', '19,99'].map(parseMoney)).toEqual([1200, 1250, 1250, 7, 1999])
    expect(['', '-1', '1.234', '1,2,3', '1e3', 'abc'].map(parseMoney)).toEqual([null, null, null, null, null, null])
    expect(parseMoney(moneyInput(1905))).toBe(1905)
  })
  it('uses the Berlin business date and calendar arithmetic', () => {
    expect(businessDate(new Date('2026-06-30T22:30:00Z'))).toBe('2026-07-01')
    expect(businessDate(new Date('2026-12-31T22:30:00Z'))).toBe('2026-12-31')
    expect(addDays('2026-03-01', -1)).toBe('2026-02-28')
    expect(shortDate('2026-12-25')).toBe('25 Dec')
    expect(daysInclusive('2026-03-28', '2026-03-30')).toBe(3)
  })
  it('folds Vietnamese text and counts password bytes', () => {
    expect(fold('Phở Đặc Biệt')).toBe('pho dac biet')
    expect(['2', 'Table 2', 'Bàn 2', 'Tablet'].map(tableName)).toEqual(['Table 2', 'Table 2', 'Bàn 2', 'Table Tablet'])
    expect(passwordOk('a'.repeat(11))).toBe(false)
    expect(passwordOk('ổ'.repeat(4))).toBe(true)
    expect(randomText(32)).toMatch(/^[A-Za-z0-9]{32}$/)
  })
})

describe('api session', () => {
  it('shares one refresh between concurrent 401s and retries both', async () => {
    fetchMock.mockImplementation(async (url, init) => {
      if (String(url).endsWith('/auth/refresh')) return json(200, grant(2))
      return (init!.headers as Record<string, string>).Authorization === 'Bearer a2' ? json(200, { ok: 1 }) : fail(401)
    })
    await Promise.all([api('/tables'), api('/menu/items')])
    expect(fetchMock.mock.calls.filter(([url]) => String(url).endsWith('/auth/refresh'))).toHaveLength(1)
    expect(getGrant()?.access_token).toBe('a2')
  })
  it('logs out only when the refresh token is rejected', async () => {
    fetchMock.mockResolvedValueOnce(fail(401)).mockRejectedValueOnce(new TypeError('offline'))
    await expect(api('/tables')).rejects.toMatchObject({ status: 401, code: 'refresh_unavailable' })
    expect(getGrant()).not.toBeNull()
    fetchMock.mockResolvedValueOnce(fail(401)).mockResolvedValueOnce(fail(401))
    await expect(api('/tables')).rejects.toMatchObject({ status: 401 })
    expect(getGrant()).toBeNull()
  })
  it('loads every page', async () => {
    fetchMock
      .mockResolvedValueOnce(json(200, { items: Array(100).fill(1), total: 101 }))
      .mockResolvedValueOnce(json(200, { items: [2], total: 101 }))
    expect(await fetchAll('/tables?active=all')).toHaveLength(101)
    expect(String(fetchMock.mock.calls[1]?.[0])).toBe('/api/v1/tables?active=all&limit=100&offset=100')
  })
})

describe('money intents', () => {
  const next = { path: '/sessions/s/payments', body: { method: 'cash' }, cents: 100 }
  it('retries an unknown outcome with the same key and body', async () => {
    fetchMock.mockRejectedValueOnce(new TypeError('offline'))
    await expect(runIntent('p', next)).rejects.toBeInstanceOf(ApiError)
    expect(readIntent('p')).not.toBeNull()
    await expect(runIntent('p', next)).rejects.toThrow('unresolved')
    fetchMock.mockResolvedValueOnce(json(201, { done: true }))
    expect(await runIntent('p', null)).toEqual({ done: true })
    expect(header(1, 'Idempotency-Key')).toBe(header(0, 'Idempotency-Key'))
    expect(fetchMock.mock.calls[1]?.[1]?.body).toBe(fetchMock.mock.calls[0]?.[1]?.body)
    expect(readIntent('p')).toBeNull()
  })
  it('drops an intent the server definitely rejected', async () => {
    fetchMock.mockResolvedValueOnce(fail(409))
    await expect(runIntent('p', next)).rejects.toMatchObject({ status: 409 })
    expect(readIntent('p')).toBeNull()
  })
  it('keeps an unresolved intent through a later 403', async () => {
    fetchMock.mockResolvedValueOnce(fail(500)).mockResolvedValueOnce(fail(403))
    await expect(runIntent('p', next)).rejects.toMatchObject({ status: 500 })
    await expect(runIntent('p', null)).rejects.toMatchObject({ status: 403 })
    expect(readIntent('p')).not.toBeNull()
  })
})

describe('menu file', () => {
  const one = (item: object) => JSON.stringify({ categories: [{ name: 'Food', items: [item] }] })
  it('reads the example with exact cents and compares it with the menu', () => {
    const main = { id: 'c', name: 'hauptspeisen', active: true, position: 1 } as Category
    const soup = { menu_number: '15', name: 'Bún bò Huế', price_cents: 950, category: main, sizes: [{ name: 'Klein', price_cents: 950 }, { name: 'Groß', price_cents: 1250 }] } as MenuItem
    const file = readMenuFile(`\uFEFF${EXAMPLE}`, [main], [soup])
    expect(file).toMatchObject({ errors: [], newCategories: ['Vorspeisen', 'Nachtisch'], created: 2, updated: [], unchanged: 1 })
    expect(file.body.categories[0]?.items).toEqual([{ menu_number: '1', name: 'Frühlingsrollen', price_cents: 550 }])
    expect(readMenuFile(EXAMPLE, [main], [{ ...soup, sizes: [] }]).updated).toEqual(['15 Bún bò Huế'])
    expect(readMenuFile(one({ number: 7, name: 'x', price: '19,99' }), [], []).body.categories[0]?.items[0]).toEqual({ menu_number: '7', name: 'x', price_cents: 1999 })
  })
  it('explains every problem', () => {
    for (const bad of ['{', '[]', '{"categories":[]}', one({ number: 'A-1', name: 'x', price: 1 }), one({ number: 1, name: 'x' }),
      one({ number: 1, name: 'x', price: 1.234 }), one({ number: 1, name: 'x', price: 1, sizes: [] }), one({ number: 1, name: 'x', preis: 1 }),
      one({ number: 1, name: 'x', sizes: [{ name: 'S', price: 1 }, { name: 's', price: 2 }] })]) {
      expect(readMenuFile(bad, [], []).errors, bad).not.toEqual([])
    }
    const off = { id: 'c', name: 'Food', active: false, position: 1 } as Category
    expect(readMenuFile(one({ number: 1, name: 'x', price: 1 }), [off], []).errors).toHaveLength(1)
  })
})

describe('order draft', () => {
  const item = (id: string) => ({ id, menu_number: id, name: id, price_cents: 100 }) as MenuItem
  beforeEach(() => forgetMemory())
  it('sends each line once and keeps only the rejected remainder', async () => {
    for (const id of ['a', 'a', 'b', 'c']) addToDraft('s', item(id))
    fetchMock.mockResolvedValueOnce(json(201, {})).mockResolvedValueOnce(fail(409))
    expect(await sendDraft('s')).toMatchObject({ sent: 2, failed: { id: 'b' } })
    expect(draftState('s')).toMatchObject({ sending: false, lines: [{ id: 'b' }, { id: 'c' }] })
    expect(draftState('s').lines[0]?.unsure).toBeFalsy()
  })
  it('keeps sizes of one item apart and sends the chosen size', async () => {
    const [small, large] = [{ name: 'Klein', price_cents: 950 }, { name: 'Groß', price_cents: 1250 }]
    for (const size of [small, large, small]) addToDraft('s', item('a'), size)
    expect(draftState('s').lines).toMatchObject([{ name: 'a (Klein)', price: 950, quantity: 2 }, { name: 'a (Groß)', price: 1250, quantity: 1 }])
    fetchMock.mockImplementation(async () => json(201, {}))
    await sendDraft('s')
    expect(JSON.parse(String(fetchMock.mock.calls[1]![1]!.body))).toEqual({ menu_item_id: 'a', size: 'Groß', quantity: 1 })
  })
  it('keeps a note on its own line and sends it trimmed', async () => {
    addToDraft('s', item('a'))
    editDraft('s', (lines) => lines.map((line) => ({ ...line, note: ' no onions ' })))
    addToDraft('s', item('a'))
    addToDraft('s', item('a'))
    expect(draftState('s').lines).toMatchObject([{ quantity: 1, note: ' no onions ' }, { quantity: 2 }])
    fetchMock.mockImplementation(async () => json(201, {}))
    await sendDraft('s')
    expect(fetchMock.mock.calls.map(([, init]) => JSON.parse(String(init!.body)))).toEqual([
      { menu_item_id: 'a', quantity: 1, note: 'no onions' }, { menu_item_id: 'a', quantity: 2 },
    ])
  })
  it('never silently resends a line interrupted by a reload or lost response', async () => {
    addToDraft('s', item('a'))
    fetchMock.mockReturnValueOnce(new Promise(() => {}))
    void sendDraft('s')
    expect(await sendDraft('s')).toEqual({ sent: 0 })
    addToDraft('s', item('a'))
    forgetMemory()
    expect(draftState('s').lines).toMatchObject([{ id: 'a', quantity: 1, unsure: true }])
    expect(await sendDraft('s')).toEqual({ sent: 0 })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})
