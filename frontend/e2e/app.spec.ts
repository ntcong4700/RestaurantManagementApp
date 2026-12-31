import { expect, test, type Page } from '@playwright/test'

const owner = { username: process.env.E2E_USERNAME!, password: process.env.E2E_PASSWORD! }
const shots = process.env.E2E_SCREENSHOTS
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: `${shots}/${name}.png`, fullPage: true })
}
async function login(page: Page, username: string, password: string) {
  await page.goto('/')
  await page.getByLabel('Username').fill(username)
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
}
const nav = (page: Page, name: string) => page.getByRole('navigation').getByRole('link', { name, exact: true }).click()
const noOverflow = async (page: Page) =>
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)

test('one evening: setup, order, split, lost response, cancel, close, refund, report', async ({ page, browser }) => {
  const problems: string[] = []
  page.on('pageerror', (error) => problems.push(error.message))
  page.on('console', (message) => {
    if (message.text().includes('Content Security Policy')) problems.push(message.text())
  })

  await login(page, owner.username, 'definitely wrong password')
  await expect(page.getByRole('alert')).toContainText('Wrong username')
  await shot(page, '01-login')
  await login(page, owner.username, owner.password)
  await expect(page.getByText('There are no tables yet.')).toBeVisible()

  // Setup by root
  await nav(page, 'Menu')
  await page.getByRole('button', { name: 'Add category' }).click()
  await page.getByLabel('Category name').fill('Main courses')
  await page.getByRole('dialog').getByRole('button', { name: 'Add category' }).click()
  for (const [number, name, price] of [['12', 'Phở bò', '12,99'], ['D1', 'Trà đá', '2.5'], ['99', 'Free bread', '0']] as const) {
    await page.getByRole('button', { name: 'Add item' }).click()
    await page.getByLabel('Item number', { exact: true }).fill(number)
    await page.getByLabel('Item name').fill(name)
    await page.getByLabel('Price (€)').fill(price)
    await page.getByRole('dialog').getByRole('button', { name: 'Add item' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }
  await expect(page.getByText('€12.99')).toBeVisible()
  await shot(page, '02-menu-admin')
  await nav(page, 'Manage tables')
  for (const number of ['Table 10', 'Table 2']) {
    await page.getByRole('button', { name: 'Add table' }).click()
    await page.getByLabel('Table name or number').fill(number)
    await page.getByRole('dialog').getByRole('button', { name: 'Add table' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }
  await nav(page, 'Staff')
  await page.getByRole('button', { name: 'Add staff' }).click()
  await page.getByLabel('Username').fill('waiter.one')
  const temporary = await page.getByLabel('Temporary password').inputValue()
  await page.getByRole('dialog').getByRole('button', { name: 'Add staff' }).click()
  await page.getByRole('button', { name: 'I have noted it' }).click()

  // Waiter on a phone: forced password change, no admin links
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, baseURL: process.env.E2E_BASE_URL, ignoreHTTPSErrors: process.env.E2E_SELF_SIGNED === '1' })
  const waiter = await phone.newPage()
  waiter.on('pageerror', (error) => problems.push(error.message))
  const permanent = `new-${temporary}`
  await login(waiter, 'waiter.one', temporary)
  await waiter.getByLabel('Temporary password').fill(temporary)
  await waiter.getByLabel('New password', { exact: true }).fill(permanent)
  await waiter.getByLabel('Repeat new password').fill(permanent)
  await waiter.getByRole('button', { name: 'Change password' }).click()
  await expect(waiter.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  await login(waiter, 'waiter.one', permanent)
  await expect(waiter.getByRole('button', { name: 'Table 2 Free' })).toBeVisible()
  await expect(waiter.getByRole('link', { name: 'Revenue' })).toHaveCount(0)
  await waiter.goto('/admin/reports')
  await expect(waiter.getByRole('heading', { name: 'Tables', exact: true })).toBeVisible()
  await expect(waiter.locator('.table-tile strong')).toHaveText(['Table 2', 'Table 10'])
  await noOverflow(waiter)
  await shot(waiter, '03-phone-tables')

  // Order by number and by unaccented name; the draft survives a reload
  // Slow menu: entries typed before it arrives must not be lost.
  await waiter.route('**/api/v1/menu/items*', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 1500))
    await route.continue()
  })
  await waiter.getByRole('button', { name: 'Table 2 Free' }).click()
  await waiter.getByRole('dialog').getByRole('button', { name: 'Open table' }).click()
  const search = waiter.getByRole('searchbox')
  await search.fill('12')
  await search.press('Enter')
  await expect(search).toHaveValue('')
  await search.fill('tra da')
  await search.press('Enter')
  await expect(waiter.getByText('Loading menu…')).toBeVisible()
  await waiter.getByRole('button', { name: 'Add one Phở bò' }).click()
  await waiter.reload()
  await shot(waiter, '04-phone-order')
  await expect(waiter.getByRole('heading', { name: 'Table 2', exact: false, level: 1 })).toHaveText('← Table 2')
  await waiter.getByRole('button', { name: 'Send 3 items' }).click()
  await expect(waiter.getByText('Not sent yet')).toHaveCount(0)
  await waiter.getByRole('button', { name: /^Bill/ }).click()
  await expect(waiter.locator('.due')).toContainText('€28.48')
  await expect(waiter.getByRole('button', { name: /^Cancel item/ })).toHaveCount(0)
  await noOverflow(waiter)

  // Split: one Phở in cash. The server commits but the response is lost.
  await waiter.getByRole('button', { name: 'Take payment' }).click()
  await waiter.getByRole('button', { name: 'Clear' }).click()
  await waiter.getByRole('dialog').getByRole('button', { name: 'Add one Phở bò' }).click()
  await shot(waiter, '05-phone-pay')
  const keys: (string | undefined)[] = []
  let drop = true
  await waiter.route('**/api/v1/sessions/*/payments', async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    keys.push(route.request().headers()['idempotency-key'])
    if (!drop) return route.continue()
    drop = false
    await route.fetch()
    await route.abort('connectionreset')
  })
  await waiter.getByRole('button', { name: 'Take €12.99' }).click()
  await expect(waiter.getByText('It is unclear whether the payment of €12.99 went through.')).toBeVisible()
  await waiter.reload()
  await waiter.getByRole('button', { name: /^Bill/ }).click()
  await shot(waiter, '06-phone-unresolved')
  await waiter.getByRole('button', { name: 'Check again' }).click()
  await expect(waiter.getByText('It is unclear')).toHaveCount(0)
  await expect(waiter.locator('.payments li')).toHaveCount(1)
  await expect(waiter.locator('.due')).toContainText('€15.49')
  expect(keys).toHaveLength(2)
  expect(keys[0]).toBe(keys[1])

  // Root cancels the tea, takes the rest by card and closes
  await nav(page, 'Tables')
  await page.getByRole('link', { name: 'Table 2 Occupied' }).click()
  await page.getByRole('button', { name: 'Cancel item Trà đá' }).click()
  await page.getByLabel('Reason').fill('Guest changed their mind')
  await page.getByRole('button', { name: 'Cancel 1 item' }).click()
  await expect(page.locator('.due')).toContainText('€12.99')
  await expect(page.getByRole('button', { name: 'Close table' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Phở bò', exact: false }).first().click()
  await expect(page.getByText('1 item not sent yet')).toBeVisible()
  await shot(page, '07-desktop-session')
  await page.getByRole('button', { name: 'Remove one Phở bò' }).click()
  await page.getByRole('button', { name: 'Take payment' }).click()
  await page.getByRole('button', { name: 'Card', exact: true }).click()
  await page.getByRole('button', { name: 'Take €12.99' }).click()
  await expect(page.locator('.due')).toContainText('€0.00')
  await page.getByRole('button', { name: 'Close table' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Close table' }).click()
  await expect(page.getByRole('button', { name: 'Table 2 Free' })).toBeVisible()

  // Refund after closing, then the report
  await nav(page, 'Closed bills')
  await page.getByRole('link', { name: /Table 2/ }).click()
  await page.getByRole('button', { name: 'Refund €12.99' }).first().click()
  await page.getByRole('button', { name: 'Add one Phở bò' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Refund €12.99' }).click()
  await expect(page.getByRole('alert')).toContainText('Enter a reason')
  await page.getByLabel('Reason').fill('Food was cold')
  await page.getByRole('dialog').getByRole('button', { name: 'Refund €12.99' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: 'Refund €12.99' }).first().click()
  await expect(page.getByText('This payment has been fully refunded.')).toBeVisible()
  await page.keyboard.press('Escape')
  await nav(page, 'Revenue')
  await expect(page.locator('.summary dd')).toHaveText(['€12.99', '€25.98', '€12.99'])
  await expect(page.getByRole('rowheader', { name: 'waiter.one' })).toBeVisible()
  await shot(page, '08-report')

  // Disabling staff ends their session at once
  await nav(page, 'Staff')
  await page.getByRole('button', { name: 'Disable waiter.one', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Disable', exact: true }).click()
  await expect(page.getByText('Disabled', { exact: true })).toBeVisible()
  await waiter.reload()
  await expect(waiter.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  await phone.close()

  // An expired access token refreshes silently
  await page.evaluate(() => {
    const saved = JSON.parse(sessionStorage.getItem('rma.session')!)
    sessionStorage.setItem('rma.session', JSON.stringify({ ...saved, access_token: 'expired' }))
  })
  await page.goto('/')
  await expect(page.getByRole('button', { name: 'Table 2 Free' })).toBeVisible()
  for (const path of ['/', '/admin/menu', '/admin/staff', '/admin/reports']) {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(path)
    await expect(page.locator('h1')).toBeVisible()
    await noOverflow(page)
  }
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  expect(problems).toEqual([])
})
