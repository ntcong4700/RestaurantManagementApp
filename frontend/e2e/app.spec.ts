import { expect, test, type Page } from '@playwright/test'

const owner = { username: process.env.E2E_USERNAME!, password: process.env.E2E_PASSWORD! }
const shots = process.env.E2E_SCREENSHOTS
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: `${shots}/${name}.png`, fullPage: true })
}
async function login(page: Page, username: string, password: string) {
  await page.goto('/')
  await page.getByLabel('Tên đăng nhập').fill(username)
  await page.getByLabel('Mật khẩu').fill(password)
  await page.getByRole('button', { name: 'Đăng nhập' }).click()
}
const nav = (page: Page, name: string) => page.getByRole('navigation').getByRole('link', { name, exact: true }).click()
const noOverflow = async (page: Page) =>
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)

test('one evening: setup, order, split, lost response, cancel, close, refund, report', async ({ page, browser }) => {
  const problems: string[] = []
  page.on('pageerror', (error) => problems.push(error.message))

  await login(page, owner.username, 'definitely wrong password')
  await expect(page.getByRole('alert')).toContainText('Sai tên đăng nhập')
  await shot(page, '01-login')
  await login(page, owner.username, owner.password)
  await expect(page.getByText('Chưa có bàn nào.')).toBeVisible()

  // Setup by root
  await nav(page, 'Thực đơn')
  await page.getByRole('button', { name: 'Thêm danh mục' }).click()
  await page.getByLabel('Tên danh mục').fill('Món chính')
  await page.getByRole('dialog').getByRole('button', { name: 'Thêm danh mục' }).click()
  for (const [number, name, price] of [['12', 'Phở bò', '12,99'], ['D1', 'Trà đá', '2.5'], ['99', 'Bánh tặng', '0']] as const) {
    await page.getByRole('button', { name: 'Thêm món' }).click()
    await page.getByLabel('Số món', { exact: true }).fill(number)
    await page.getByLabel('Tên món').fill(name)
    await page.getByLabel('Giá (€)').fill(price)
    await page.getByRole('dialog').getByRole('button', { name: 'Thêm món' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }
  await expect(page.getByText('12,99 €')).toBeVisible()
  await shot(page, '02-menu-admin')
  await nav(page, 'Quản lý bàn')
  for (const number of ['Bàn 10', 'Bàn 2']) {
    await page.getByRole('button', { name: 'Thêm bàn' }).click()
    await page.getByLabel('Tên hoặc số bàn').fill(number)
    await page.getByRole('dialog').getByRole('button', { name: 'Thêm bàn' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }
  await nav(page, 'Nhân viên')
  await page.getByRole('button', { name: 'Thêm nhân viên' }).click()
  await page.getByLabel('Tên đăng nhập').fill('waiter.one')
  const temporary = await page.getByLabel('Mật khẩu tạm').inputValue()
  await page.getByRole('dialog').getByRole('button', { name: 'Thêm nhân viên' }).click()
  await page.getByRole('button', { name: 'Đã ghi lại' }).click()

  // Waiter on a phone: forced password change, no admin links
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, baseURL: process.env.E2E_BASE_URL })
  const waiter = await phone.newPage()
  waiter.on('pageerror', (error) => problems.push(error.message))
  const permanent = `new-${temporary}`
  await login(waiter, 'waiter.one', temporary)
  await waiter.getByLabel('Mật khẩu tạm').fill(temporary)
  await waiter.getByLabel('Mật khẩu mới', { exact: true }).fill(permanent)
  await waiter.getByLabel('Nhập lại mật khẩu mới').fill(permanent)
  await waiter.getByRole('button', { name: 'Đổi mật khẩu' }).click()
  await expect(waiter.getByRole('heading', { name: 'Đăng nhập' })).toBeVisible()
  await login(waiter, 'waiter.one', permanent)
  await expect(waiter.getByRole('button', { name: 'Bàn 2 Trống' })).toBeVisible()
  await expect(waiter.getByRole('link', { name: 'Doanh thu' })).toHaveCount(0)
  await waiter.goto('/admin/reports')
  await expect(waiter.getByRole('heading', { name: 'Bàn', exact: true })).toBeVisible()
  await expect(waiter.locator('.table-tile strong')).toHaveText(['Bàn 2', 'Bàn 10'])
  await noOverflow(waiter)
  await shot(waiter, '03-phone-tables')

  // Order by number and by unaccented name; the draft survives a reload
  await waiter.getByRole('button', { name: 'Bàn 2 Trống' }).click()
  await waiter.getByRole('dialog').getByRole('button', { name: 'Mở bàn' }).click()
  const search = waiter.getByRole('searchbox')
  await search.fill('12')
  await search.press('Enter')
  await search.fill('tra da')
  await search.press('Enter')
  await waiter.getByRole('button', { name: 'Thêm Phở bò' }).click()
  await waiter.reload()
  await shot(waiter, '04-phone-order')
  await expect(waiter.getByRole('heading', { name: 'Bàn 2', exact: false, level: 1 })).toHaveText('← Bàn 2')
  await waiter.getByRole('button', { name: 'Gửi 3 món' }).click()
  await expect(waiter.getByText('Chưa gửi')).toHaveCount(0)
  await waiter.getByRole('button', { name: /^Hóa đơn/ }).click()
  await expect(waiter.locator('.due')).toContainText('28,48 €')
  await expect(waiter.getByRole('button', { name: /^Hủy món/ })).toHaveCount(0)
  await noOverflow(waiter)

  // Split: one Phở in cash. The server commits but the response is lost.
  await waiter.getByRole('button', { name: 'Thu tiền' }).click()
  await waiter.getByRole('button', { name: 'Bỏ chọn' }).click()
  await waiter.getByRole('dialog').getByRole('button', { name: 'Thêm Phở bò' }).click()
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
  await waiter.getByRole('button', { name: 'Thu 12,99 €' }).click()
  await expect(waiter.getByText('Chưa rõ kết quả thu 12,99 €.')).toBeVisible()
  await waiter.reload()
  await waiter.getByRole('button', { name: /^Hóa đơn/ }).click()
  await shot(waiter, '06-phone-unresolved')
  await waiter.getByRole('button', { name: 'Kiểm tra lại' }).click()
  await expect(waiter.getByText('Chưa rõ kết quả')).toHaveCount(0)
  await expect(waiter.locator('.payments li')).toHaveCount(1)
  await expect(waiter.locator('.due')).toContainText('15,49 €')
  expect(keys).toHaveLength(2)
  expect(keys[0]).toBe(keys[1])

  // Root cancels the tea, takes the rest by card and closes
  await nav(page, 'Bàn')
  await page.getByRole('link', { name: 'Bàn 2 Đang phục vụ' }).click()
  await page.getByRole('button', { name: 'Hủy món Trà đá' }).click()
  await page.getByLabel('Lý do').fill('Khách đổi ý')
  await page.getByRole('button', { name: 'Hủy 1 món' }).click()
  await expect(page.locator('.due')).toContainText('12,99 €')
  await expect(page.getByRole('button', { name: 'Đóng bàn' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Phở bò', exact: false }).first().click()
  await expect(page.getByText('Còn 1 món chưa gửi')).toBeVisible()
  await shot(page, '07-desktop-session')
  await page.getByRole('button', { name: 'Bớt Phở bò' }).click()
  await page.getByRole('button', { name: 'Thu tiền' }).click()
  await page.getByRole('button', { name: 'Thẻ', exact: true }).click()
  await page.getByRole('button', { name: 'Thu 12,99 €' }).click()
  await expect(page.locator('.due')).toContainText('0,00 €')
  await page.getByRole('button', { name: 'Đóng bàn' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Đóng bàn' }).click()
  await expect(page.getByRole('button', { name: 'Bàn 2 Trống' })).toBeVisible()

  // Refund after closing, then the report
  await nav(page, 'Phiên đã đóng')
  await page.getByRole('link', { name: /Bàn 2/ }).click()
  await page.getByRole('button', { name: 'Hoàn tiền 12,99 €' }).first().click()
  await page.getByRole('button', { name: 'Thêm Phở bò' }).click()
  await page.getByRole('button', { name: 'Hoàn 12,99 €' }).click()
  await expect(page.getByRole('alert')).toContainText('Hãy ghi lý do')
  await page.getByLabel('Lý do').fill('Món bị nguội')
  await page.getByRole('button', { name: 'Hoàn 12,99 €' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: 'Hoàn tiền 12,99 €' }).first().click()
  await expect(page.getByText('Khoản này đã được hoàn hết.')).toBeVisible()
  await page.keyboard.press('Escape')
  await nav(page, 'Doanh thu')
  await expect(page.locator('.summary dd')).toHaveText(['12,99 €', '25,98 €', '12,99 €'])
  await expect(page.getByRole('rowheader', { name: 'waiter.one' })).toBeVisible()
  await shot(page, '08-report')

  // Disabling staff ends their session at once
  await nav(page, 'Nhân viên')
  await page.getByRole('button', { name: 'Khóa waiter.one', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Khóa', exact: true }).click()
  await expect(page.getByText('Đã khóa', { exact: true })).toBeVisible()
  await waiter.reload()
  await expect(waiter.getByRole('heading', { name: 'Đăng nhập' })).toBeVisible()
  await phone.close()

  // An expired access token refreshes silently
  await page.evaluate(() => {
    const saved = JSON.parse(sessionStorage.getItem('rma.session')!)
    sessionStorage.setItem('rma.session', JSON.stringify({ ...saved, access_token: 'expired' }))
  })
  await page.goto('/')
  await expect(page.getByRole('button', { name: 'Bàn 2 Trống' })).toBeVisible()
  for (const path of ['/', '/admin/menu', '/admin/staff', '/admin/reports']) {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(path)
    await expect(page.locator('h1')).toBeVisible()
    await noOverflow(page)
  }
  await page.getByRole('button', { name: 'Đăng xuất' }).click()
  await expect(page.getByRole('heading', { name: 'Đăng nhập' })).toBeVisible()
  expect(problems).toEqual([])
})
