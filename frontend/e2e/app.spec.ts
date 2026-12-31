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

/** Text and controls that cover each other or stick out of their page. Floating bars are meant to cover. */
const collisions = (page: Page) => page.evaluate(() => {
  const floats = (node: Element | null): boolean =>
    !!node && (['sticky', 'fixed'].includes(getComputedStyle(node).position) || floats(node.parentElement))
  const scrolls = (node: Element | null): boolean =>
    !!node && node !== document.body && (/auto|scroll/.test(getComputedStyle(node).overflowX) || scrolls(node.parentElement))
  const nodes = [...document.querySelectorAll('#root :is(button, a, input, select, label, h1, h2, h3, strong, small, dt, dd, th, td, p, span)')]
    .filter((node) => node.checkVisibility({ visibilityProperty: true }) && node.getClientRects().length && !floats(node))
  const boxes = nodes.map((node) => ({ node, box: node.getBoundingClientRect(), text: `${node.tagName} ${(node.textContent || (node as HTMLInputElement).type || '').trim().slice(0, 30)}` }))
  const found: string[] = []
  // Words that stick out of their own card or row, even where the page itself still fits.
  for (const node of document.querySelectorAll('.page :is(button, a, li)')) {
    if (!scrolls(node) && node.clientWidth && node.scrollWidth > node.clientWidth + 1) found.push(`${node.tagName} ${(node.textContent || '').slice(0, 30)} is wider than its box`)
  }
  for (const [index, one] of boxes.entries()) {
    if (!scrolls(one.node) && (one.box.right > innerWidth + 1 || one.box.left < -1)) found.push(`${one.text} leaves the screen`)
    for (const other of boxes.slice(index + 1)) {
      if (one.node.contains(other.node) || other.node.contains(one.node)) continue
      const width = Math.min(one.box.right, other.box.right) - Math.max(one.box.left, other.box.left)
      const height = Math.min(one.box.bottom, other.box.bottom) - Math.max(one.box.top, other.box.top)
      if (width > 2 && height > 3 && !scrolls(one.node) && !scrolls(other.node)) found.push(`${one.text} | ${other.text}`)
    }
  }
  return found
})
// Small phone, iPhone 15 Pro Max upright, zoomed to 150 % and sideways, tablet, desktop.
const screens = [[320, 640], [430, 932], [287, 621], [932, 430], [744, 1133], [1280, 720]] as const
async function layoutHolds(page: Page, name: string) {
  for (const [width, height] of screens) {
    await page.setViewportSize({ width, height })
    await noOverflow(page)
    expect.soft(await collisions(page), `${name} at ${width}×${height}`).toEqual([])
    // Scrolled to the end, nothing stays hidden behind the tab bar.
    expect.soft(await page.evaluate(() => {
      scrollTo(0, document.documentElement.scrollHeight)
      const bar = document.querySelector('.topbar nav')!
      const last = document.querySelector('.page')!.lastElementChild!.getBoundingClientRect().bottom
      const hidden = getComputedStyle(bar).position === 'fixed' && last > bar.getBoundingClientRect().top
      scrollTo(0, 0)
      return hidden
    }), `${name} ends behind the tab bar at ${width}×${height}`).toBe(false)
    if (width === 430 || width === 932) await shot(page, `${name}-${width}`)
  }
}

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
  await expect(waiter.getByRole('heading', { name: 'Table 2', exact: false, level: 1 })).toHaveText('Table 2')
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

test('menu: import JSON, order categories, choose a size', async ({ page }) => {
  await login(page, owner.username, owner.password)
  await nav(page, 'Menu')
  await page.getByRole('button', { name: 'Import JSON' }).click()
  const paste = page.getByLabel('Or paste the JSON here')
  await paste.fill('{"categories":[{"name":"Vorspeisen","items":[{"number":"1","name":"Rolls"}]}]}')
  await expect(page.getByRole('alert')).toContainText('Item 1: give either “price” or “sizes”.')
  await expect(page.getByRole('button', { name: 'Import', exact: true })).toBeDisabled()
  await page.getByLabel('JSON file').setInputFiles({ name: 'menu.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify({
    categories: [
      { name: 'Nachtisch', items: [{ number: '90', name: 'Mochi', price: 4 }] },
      { name: 'Vorspeisen', items: [{ number: '10', name: 'Sommerrollen', price: '6,50' }, { number: '2', name: 'Frühlingsrollen', price: 5.5 }] },
      { name: 'Main courses', items: [
        { number: '12', name: 'Phở bò', price: 12.99 },
        { number: '15', name: 'Bún bò Huế', sizes: [{ name: 'Klein', price: 9.5 }, { name: 'Groß', price: 12.5 }] },
        // As on the real menu: many sizes with long names
        { number: '39', name: 'Süß-Sauer', sizes: ['Mit Tofu', 'Mit Hähnchenfleisch', 'Mit knusprigem Hähnchenfleisch', 'Mit Rindfleisch', 'Mit Ente', 'Mit Garnelen', 'Mit Fisch'].map((name, index) => ({ name, price: 11 + index })) },
      ] },
    ],
  })) })
  await expect(page.getByText('5 new, 0 changed, 1 unchanged.')).toBeVisible()
  await shot(page, '09-import')
  await page.getByRole('button', { name: 'Import', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: 'Move Vorspeisen up' }).click()
  await expect(page.locator('h2')).toHaveText(['Main courses', 'Vorspeisen', 'Nachtisch'])
  await page.getByRole('button', { name: 'Move Vorspeisen up' }).click()
  await expect(page.locator('h2')).toHaveText(['Vorspeisen', 'Main courses', 'Nachtisch'])

  // Sizes can also be typed in by hand
  await page.getByRole('button', { name: 'Edit item Mochi' }).click()
  await page.getByRole('button', { name: 'Different sizes and prices' }).click()
  for (const [index, name, price] of [[1, '2 Stück', '4'], [2, '4 Stück', '7,50']] as const) {
    await page.getByLabel(`Size ${index}`, { exact: true }).fill(name)
    await page.getByLabel(`Price ${index} (€)`).fill(price)
  }
  await shot(page, '10-item-sizes')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('2 Stück €4.00 · 4 Stück €7.50')).toBeVisible()
  await shot(page, '11-menu-admin')

  await page.setViewportSize({ width: 390, height: 844 })
  await nav(page, 'Tables')
  await page.getByRole('button', { name: 'Table 10 Free' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Open table' }).click()
  await expect(page.locator('.order-entry h2')).toHaveText(['Vorspeisen', 'Main courses', 'Nachtisch'])
  await expect(page.locator('.menu-grid .num')).toHaveText(['2', '10', '12', '15', '39', '99', 'D1', '90'])
  await noOverflow(page)
  const search = page.getByRole('searchbox')
  await expect(page.getByText('from €11.00 · 7 choices')).toBeVisible()
  await search.fill('39')
  await search.press('Enter')
  await expect(page.getByRole('button', { name: 'Mit knusprigem Hähnchenfleisch €13.00' })).toBeInViewport({ ratio: 0.95 })
  await page.waitForTimeout(400) // let the sheet arrive before the picture
  await shot(page, '12-choose-size')
  await page.getByRole('button', { name: 'Close dialog' }).click()
  await search.fill('15')
  await search.press('Enter')
  await page.getByRole('button', { name: 'Groß €12.50', exact: true }).click()
  await search.fill('15')
  await search.press('Enter')
  await expect(page.getByRole('button', { name: 'Klein €9.50', exact: true })).toBeFocused()
  await page.keyboard.press('Enter')
  // A wish for one of the two bowls
  await page.getByRole('button', { name: 'Add a note to Bún bò Huế (Klein)' }).click()
  const note = page.getByLabel('Note for Bún bò Huế (Klein)')
  await expect(note).toBeFocused()
  await note.fill('không hành, ít cay')
  await note.press('Enter')
  await page.getByRole('button', { name: 'Add a note to Bún bò Huế (Groß)' }).click()
  await page.getByLabel('Note for Bún bò Huế (Groß)').press('Enter')
  await expect(page.getByLabel('Note for Bún bò Huế (Groß)')).toHaveCount(0)
  await noOverflow(page)
  const send = await page.getByRole('button', { name: 'Send 2 items' }).boundingBox()
  const tabs = await page.getByRole('navigation').boundingBox()
  expect(send!.y + send!.height).toBeLessThanOrEqual(tabs!.y)
  await shot(page, '13-phone-sizes')
  await page.getByRole('button', { name: 'Send 2 items' }).click()
  await expect(page.getByText('Not sent yet')).toHaveCount(0)
  await page.getByRole('button', { name: /^Bill/ }).click()
  await expect(page.locator('.lines strong')).toHaveText(['Bún bò Huế (Groß)', 'Bún bò Huế (Klein)'])
  await expect(page.locator('.lines .wish')).toHaveText(['không hành, ít cay'])
  await expect(page.locator('.due')).toContainText('€22.00')

  // Every page keeps its shape on every screen
  await layoutHolds(page, '20-bill')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole('button', { name: 'Order', exact: true }).click()
  await layoutHolds(page, '21-order')
  for (const [name, link, ready] of [['22-tables', 'Tables', 'Table 10'], ['23-history', 'Closed bills', 'No bills have been closed'], ['24-menu', 'Menu', 'Mochi'],
    ['25-manage', 'Manage tables', 'Add table'], ['26-staff', 'Staff', 'waiter.one'], ['27-revenue', 'Revenue', 'By collector']] as const) {
    await nav(page, link)
    await expect(page.getByText(ready).first()).toBeVisible()
    await layoutHolds(page, name)
    await page.setViewportSize({ width: 390, height: 844 })
    await expect(page.getByRole('navigation').getByRole('link', { name: link, exact: true })).toBeInViewport({ ratio: 0.95 })
  }
  await page.setViewportSize({ width: 390, height: 844 })

  // Deleting an ordered item: gone from the menu, still on the bill
  await nav(page, 'Menu')
  await page.getByRole('button', { name: 'Edit item Bún bò Huế' }).click()
  await page.getByRole('button', { name: 'Delete…' }).click()
  await shot(page, '14-delete-item')
  await page.getByRole('button', { name: 'Back' }).click()
  await page.getByRole('button', { name: 'Delete…' }).click()
  await page.getByRole('button', { name: 'Delete item' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Edit item Bún bò Huế' })).toHaveCount(0)
  await nav(page, 'Tables')
  await page.getByRole('link', { name: 'Table 10 Occupied' }).click()
  await expect(page.locator('.menu-grid .num')).toHaveText(['2', '10', '12', '39', '99', 'D1', '90'])
  await page.getByRole('button', { name: /^Bill/ }).click()
  await expect(page.locator('.due')).toContainText('€22.00')

  // The guests change tables: the bill goes with them, the old table is free
  await page.getByRole('button', { name: 'Move to another table' }).click()
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Table 10' })).toHaveCount(0)
  await page.getByRole('dialog').getByRole('button', { name: 'Table 2', exact: true }).click()
  await page.waitForTimeout(400)
  await shot(page, '17-move')
  await page.getByRole('button', { name: 'Move to Table 2' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Table 2')
  await expect(page.locator('.due')).toContainText('€22.00')
  await nav(page, 'Tables')
  await expect(page.getByRole('button', { name: 'Table 10 Free' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Table 2 Occupied' })).toBeVisible()

  // Deleting a category takes its items along
  await nav(page, 'Menu')
  await page.getByRole('button', { name: 'Edit category Vorspeisen' }).click()
  await page.getByRole('button', { name: 'Delete…' }).click()
  await shot(page, '15-delete-category')
  await page.getByRole('button', { name: 'Delete category and 2 items' }).click()
  await expect(page.locator('h2')).toHaveText(['Main courses', 'Nachtisch'])
  await expect(page.getByText('Frühlingsrollen')).toHaveCount(0)
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page.getByRole('heading', { name: 'Xin chào Restaurant' })).toBeVisible()
  await noOverflow(page)
  await shot(page, '16-phone-login')
})
