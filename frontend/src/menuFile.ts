import { parseMoney } from './format'
import type { Category, MenuItem, Size } from './types'

export const EXAMPLE = `{
  "categories": [
    { "name": "Vorspeisen", "items": [
      { "number": "1", "name": "Frühlingsrollen", "price": 5.50 }
    ] },
    { "name": "Hauptspeisen", "items": [
      { "number": "15", "name": "Bún bò Huế", "sizes": [
        { "name": "Klein", "price": 9.50 },
        { "name": "Groß", "price": 12.50 }
      ] }
    ] },
    { "name": "Nachtisch", "items": [
      { "number": "90", "name": "Mochi", "price": 4 }
    ] }
  ]
}`

type NewItem = { menu_number: string; name: string; price_cents?: number; sizes?: Size[] }
export type MenuFile = {
  errors: string[]
  body: { categories: { name: string; items: NewItem[] }[] }
  newCategories: string[]
  created: number
  updated: string[]
  unchanged: number
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)
const text = (value: unknown, max: number) => {
  const name = typeof value === 'string' ? value.trim() : ''
  return name && [...name].length <= max && !/\p{Cc}/u.test(name) ? name : null
}
// 12.5 and "12,50" are both fine; String() of a JSON number never adds digits.
const cents = (value: unknown) => (typeof value === 'number' || typeof value === 'string' ? parseMoney(String(value)) : null)

/** Checks a menu file and compares it with the current menu. The server checks everything again. */
export function readMenuFile(source: string, categories: Category[], items: MenuItem[]): MenuFile {
  const file: MenuFile = { errors: [], body: { categories: [] }, newCategories: [], created: 0, updated: [], unchanged: 0 }
  const fail = (message: string) => void file.errors.push(message)
  const onlyKeys = (value: Record<string, unknown>, allowed: string[], where: string) => {
    for (const key of Object.keys(value)) if (!allowed.includes(key)) fail(`${where}: unknown field “${key}”. Allowed: ${allowed.join(', ')}.`)
  }
  let data: unknown
  try {
    data = JSON.parse(source.replace(/^\uFEFF/, ''))
  } catch (error) {
    fail(`This is not valid JSON. ${error instanceof Error ? error.message : ''}`)
    return file
  }
  if (!isObject(data) || !Array.isArray(data.categories)) {
    fail('The file must contain a list named “categories”. See the example.')
    return file
  }
  onlyKeys(data, ['categories'], 'File')
  const active = categories.toSorted((a, b) => Number(b.active) - Number(a.active))
  const known = new Map(items.map((item) => [item.menu_number, item]))
  const seen = new Set<string>()
  for (const [index, group] of data.categories.entries()) {
    const name = isObject(group) ? text(group.name, 120) : null
    if (!isObject(group) || !name || !Array.isArray(group.items)) {
      fail(`Category ${index + 1}: needs a “name” (up to 120 characters) and a list named “items”.`)
      continue
    }
    onlyKeys(group, ['name', 'items'], name)
    const same = (other: string) => other.toLowerCase() === name.toLowerCase()
    const category = active.find((other) => same(other.name))
    if (category && !category.active) fail(`${name}: this category is not in use. Turn it on first.`)
    if (!category && !file.newCategories.some(same)) file.newCategories.push(name)
    const entries: NewItem[] = []
    for (const [place, raw] of group.items.entries()) {
      const at = `${name}, item ${place + 1}`
      if (!isObject(raw)) {
        fail(`${at}: must be an object with number, name and price.`)
        continue
      }
      onlyKeys(raw, ['number', 'name', 'price', 'sizes'], at)
      const number = String(raw.number ?? '').toUpperCase()
      const where = /^[A-Z0-9]{1,12}$/.test(number) ? `Item ${number}` : at
      if (where === at) fail(`${at}: “number” must be 1–12 letters or digits.`)
      else if (seen.has(number)) fail(`${where}: this number is in the file twice.`)
      seen.add(number)
      const itemName = text(raw.name, 120)
      if (!itemName) fail(`${where}: “name” is missing or longer than 120 characters.`)
      const entry: NewItem = { menu_number: number, name: itemName ?? '' }
      if ((raw.price === undefined) === (raw.sizes === undefined)) fail(`${where}: give either “price” or “sizes”.`)
      else if (raw.sizes === undefined) {
        const price = cents(raw.price)
        if (price === null) fail(`${where}: the price is not valid. Example: 12.50`)
        else entry.price_cents = price
      } else if (!Array.isArray(raw.sizes) || raw.sizes.length < 1 || raw.sizes.length > 10) fail(`${where}: “sizes” must list 1–10 sizes.`)
      else {
        entry.sizes = []
        for (const size of raw.sizes as unknown[]) {
          const label = isObject(size) ? text(size.name, 30) : null
          const price = isObject(size) ? cents(size.price) : null
          if (!isObject(size) || !label || price === null) {
            fail(`${where}: every size needs a “name” (up to 30 characters) and a valid “price”.`)
            continue
          }
          onlyKeys(size, ['name', 'price'], where)
          if (entry.sizes.some((other) => other.name.toLowerCase() === label.toLowerCase())) fail(`${where}: size “${label}” is listed twice.`)
          entry.sizes.push({ name: label, price_cents: price })
        }
      }
      entries.push(entry)
      const current = known.get(number)
      const sizes = entry.sizes ?? []
      if (!current) file.created++
      else if (current.category.id === category?.id && current.name === entry.name && current.sizes.length === sizes.length &&
        (sizes.length ? sizes.every((size, i) => size.name === current.sizes[i]!.name && size.price_cents === current.sizes[i]!.price_cents)
          : current.price_cents === entry.price_cents)) file.unchanged++
      else file.updated.push(`${number} ${current.name}`)
    }
    file.body.categories.push({ name, items: entries })
  }
  if (!file.errors.length && seen.size === 0) fail('The file has no items.')
  if (seen.size > 1000) fail('A file can have at most 1000 items. Split it into several files.')
  return file
}
