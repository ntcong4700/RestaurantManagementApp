const euro = new Intl.NumberFormat('de-DE', { style: 'currency', currency: 'EUR' })
export const money = (cents: number) => euro.format(cents / 100)

/** Parses "12", "12,5" or "12.50" to cents without floating point. Null if invalid. */
export function parseMoney(input: string): number | null {
  const match = /^(\d{1,7})(?:[.,](\d{1,2}))?$/.exec(input.trim())
  if (!match) return null
  return Number(match[1]) * 100 + Number((match[2] ?? '').padEnd(2, '0'))
}
export const moneyInput = (cents: number) =>
  `${Math.floor(cents / 100)},${String(cents % 100).padStart(2, '0')}`

const zone = 'Europe/Berlin' // business timezone of the backend reports
const timeFormat = new Intl.DateTimeFormat('vi-VN', { timeZone: zone, hour: '2-digit', minute: '2-digit' })
const dateTimeFormat = new Intl.DateTimeFormat('vi-VN', {
  timeZone: zone, day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit',
})
export const time = (iso: string) => timeFormat.format(new Date(iso))
export const dateTime = (iso: string) => dateTimeFormat.format(new Date(iso))

/** YYYY-MM-DD in Berlin. */
export const businessDate = (now = new Date()) =>
  new Intl.DateTimeFormat('en-CA', { timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit' }).format(now)
export function addDays(date: string, days: number) {
  const value = new Date(`${date}T00:00:00Z`)
  value.setUTCDate(value.getUTCDate() + days)
  return value.toISOString().slice(0, 10)
}
export const daysInclusive = (from: string, to: string) =>
  Math.round((Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / 86_400_000) + 1
export const shortDate = (date: string) => `${date.slice(8, 10)}.${date.slice(5, 7)}.`

/** Search text without case or Vietnamese diacritics: "Phở Đặc" -> "pho dac". */
export const fold = (text: string) =>
  text.toLowerCase().normalize('NFD').replace(/\p{M}/gu, '').replaceAll('đ', 'd')

/** Tables may already be named "Bàn 2"; do not say "Bàn Bàn 2". */
export const tableName = (number: string) => (/^ban(\s|\d|$)/.test(fold(number)) ? number : `Bàn ${number}`)

const ALPHABET = 'abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ23456789'
// crypto.randomUUID only exists on HTTPS/localhost; tablets on a LAN need this.
export function randomText(length: number) {
  let out = ''
  while (out.length < length) {
    for (const byte of crypto.getRandomValues(new Uint8Array(length * 2))) {
      if (byte < 256 - (256 % ALPHABET.length) && out.length < length) out += ALPHABET[byte % ALPHABET.length]
    }
  }
  return out
}
export const passwordOk = (password: string) => {
  const bytes = new TextEncoder().encode(password).length
  return bytes >= 12 && bytes <= 128
}
