import { server } from '../src/connections/fixtures'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect, test } from './guarded-test'

test.beforeEach(async ({ page, guard }) => {
  guard.expectHttpError('/api/v1/me', 401)
  await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (route) => {
    const capability = configurationFixture(route, 'administrator')
    if (capability) return capability

    if (new URL(route.request().url()).pathname.endsWith('/audit-settings'))
      return route.fulfill({ json: auditSettings })

    const request = route.request(),
      path = new URL(request.url()).pathname
    if (path.endsWith('/me'))
      return route.fulfill({
        status: request.headers().authorization ? 200 : 401,
        json: { name: 'Admin', role: 'admin', via: 'bootstrap-token' },
      })
    if (path.endsWith('/agent-keys') && request.method() === 'POST') {
      return route.fulfill({ json: { slug: 'test', key: 'one-time-secret' } })
    }
    return route.fulfill({ json: { items: [] } })
  })
  await page.goto('/')
  await page.getByRole('textbox').fill('admin-test')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
})

test('new upstream opens a full page and Cancel returns to the list', async ({ page }) => {
  await page.getByRole('link', { name: 'Upstreams', exact: true }).click()
  await page.getByRole('button', { name: 'Add upstream', exact: true }).click()
  await page.getByRole('link', { name: 'MCP server', exact: true }).click()
  await expect(page).toHaveURL(/upstreams\/new\?kind=mcp$/)
  await expect(page.getByRole('heading', { name: 'New upstream', exact: true })).toBeVisible()
  await expect(page.getByLabel('Name', { exact: true })).toBeEnabled()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: 'Cancel', exact: true }).click()
  await expect(page).toHaveURL(/upstreams$/)
})

test('agent form supports Escape, focus restoration and backdrop dismissal', async ({ page }) => {
  await page.getByRole('link', { name: 'Agent Keys', exact: true }).click()
  const trigger = page.getByRole('button', { name: 'New key', exact: true })
  await trigger.click()
  const dialog = page.getByRole('dialog', { name: 'New agent key', exact: true })
  await expect(dialog.getByRole('button', { name: 'Close', exact: true })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(trigger).toBeFocused()
  await trigger.click()
  // Outside the centered card, on the full-screen overlay.
  await dialog.click({ position: { x: 5, y: 5 } })
  await expect(dialog).toHaveCount(0)
  await expect(trigger).toBeFocused()
})

test('one-time secrets require explicit acknowledgement and cannot be lost to Escape/backdrop', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/agent-keys')
  await page.getByRole('link', { name: 'Agent Keys', exact: true }).click()
  await page.getByRole('button', { name: 'New key', exact: true }).click()
  await page.getByLabel('Name', { exact: true }).fill('test')
  await page.getByRole('button', { name: 'Create', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Agent key created', exact: true })
  await expect(dialog.getByText('one-time-secret', { exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dialog).toBeVisible()
  await dialog.click({ position: { x: 5, y: 5 } })
  await expect(dialog).toBeVisible()
  await dialog.getByRole('button', { name: 'I have saved it', exact: true }).click()
  await expect(dialog).toHaveCount(0)
})

for (const width of [390, 1440])
  test(`new key groups discovery with grants and keeps audit last at ${width}px`, async ({
    page,
  }) => {
    await page.route('**/api/v1/virtual-servers*', (route) =>
      route.fulfill({
        json: {
          items: ['Customers', 'Billing', 'Support'].map((name) => ({
            ...server,
            name,
            slug: name.toLowerCase(),
            enabled: true,
          })),
        },
      }),
    )
    await page.getByRole('link', { name: 'Agent Keys', exact: true }).click()
    await page.setViewportSize({ width, height: 950 })
    await page.getByRole('button', { name: 'New key', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'New agent key' })
    const audit = dialog.locator('details').filter({ hasText: 'Audit correlation' })
    const summary = audit.locator('summary')
    await expect(audit).toHaveJSProperty('open', false)
    const grants = dialog.getByRole('region', { name: 'Virtual servers', exact: true })
    const toggle = grants.getByRole('checkbox', { name: 'Tool catalog discovery only' })
    await expect(toggle).not.toBeChecked()
    await toggle.check()
    await expect(toggle).toBeChecked()
    const card = grants.locator('.choice-card').first()
    const bounds = (await card.boundingBox())!
    const panel = (await grants.boundingBox())!
    const search = (await grants.getByPlaceholder('Search virtual servers').boundingBox())!
    expect(bounds.x - panel.x).toBeGreaterThan(12)
    const name = (await dialog.getByLabel('Name', { exact: true }).boundingBox())!
    const description = (await dialog.getByLabel('Description', { exact: true }).boundingBox())!
    const first = (await grants.getByRole('checkbox', { name: 'Customers' }).boundingBox())!
    const second = (await grants.getByRole('checkbox', { name: 'Billing' }).boundingBox())!
    if (width === 1440) {
      expect(Math.abs(name.y - description.y)).toBeLessThan(5)
      expect(description.x).toBeGreaterThan(name.x + name.width)
      expect(search.x - bounds.x - bounds.width).toBeGreaterThan(8)
      expect(Math.abs(first.y - second.y)).toBeLessThan(3)
      expect(second.x).toBeGreaterThan(first.x)
    } else {
      expect(description.y).toBeGreaterThan(name.y + name.height)
      expect(Math.abs(bounds.x - search.x)).toBeLessThan(2)
      expect(search.y - bounds.y - bounds.height).toBeGreaterThan(8)
      expect(second.y).toBeGreaterThan(first.y)
    }
    const limits = dialog.locator('details').filter({ hasText: 'Restrictions & lifetime' })
    await expect(limits).toHaveJSProperty('open', false)
    const restrictions = (await limits.locator('summary').boundingBox())!
    expect(restrictions.y - panel.y - panel.height).toBeGreaterThan(12)
    const bottom = (await summary.boundingBox())!
    expect(
      bottom.y - Math.max(panel.y + panel.height, restrictions.y + restrictions.height),
    ).toBeGreaterThan(12)
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await card.scrollIntoViewIfNeeded()
    await page.screenshot({ path: test.info().outputPath('agent-key.png') })
    await limits.locator('summary').click()
    const rate = dialog.getByLabel('Rate limit', { exact: true })
    await rate.fill('45')
    await limits.locator('summary').click()
    await expect(rate).toBeHidden()
    await expect(limits.locator('summary')).toContainText('Rate limit')
    await summary.click()
    const path = dialog.getByLabel('Conversation ID path', { exact: true })
    await path.fill('/session')
    await summary.click()
    await expect(path).toBeHidden()
    await summary.click()
    await expect(path).toHaveValue('/session')
    await expect(toggle).toBeChecked()
  })

for (const width of [390, 1440]) {
  test(`binding details, grants and claim paths fit at ${width}px`, async ({ page }) => {
    await page.route('**/api/v1/virtual-servers*', (route) =>
      route.fulfill({
        json: {
          items: ['Customers', 'Billing'].map((name) => ({
            ...server,
            name,
            slug: name.toLowerCase(),
            enabled: true,
          })),
        },
      }),
    )
    await page.getByRole('link', { name: 'Identities', exact: true }).click()
    await page.setViewportSize({ width, height: 1100 })
    await page.getByRole('button', { name: 'New binding', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'New identity binding' })
    const field = (name: string) => dialog.getByLabel(name, { exact: true })
    const restrictions = dialog.locator('details').filter({ hasText: 'Access restrictions' })
    const audit = dialog.locator('details').filter({ hasText: 'Audit correlation' })
    await expect(restrictions).toHaveJSProperty('open', false)
    await expect(audit).toHaveJSProperty('open', false)
    const claim = field('Claim 1')
    await claim.fill('resource_access.billing.application.roles')
    await dialog.getByRole('button', { name: 'Add condition' }).click()
    await field('Claim 2').fill('realm_access.roles')
    await field('Operator 2').selectOption('exists')
    await expect(field('Value 2')).toBeDisabled()
    const operator2 = (await field('Operator 2').boundingBox())!
    const value2 = (await field('Value 2').boundingBox())!
    expect(Math.abs(operator2.y - value2.y)).toBeLessThan(4)
    const [name, description, first, second, path, op, value, remove, limits, correlation] =
      await Promise.all(
        [
          field('Name'),
          field('Description'),
          dialog.getByRole('checkbox', { name: 'Customers' }),
          dialog.getByRole('checkbox', { name: 'Billing' }),
          claim,
          field('Operator 1'),
          field('Value 1'),
          dialog.getByRole('button', { name: 'Remove condition 1' }),
          restrictions,
          audit,
        ].map(async (target) => (await target.boundingBox())!),
      )
    expect(first.y).toBeGreaterThan(description.y)
    expect(path.y).toBeGreaterThan(second.y)
    expect(limits.y).toBeGreaterThan(value.y)
    expect(correlation.y).toBeGreaterThan(limits.y + limits.height)
    if (width === 1440) {
      expect(Math.abs(name.y - description.y)).toBeLessThan(5)
      expect(Math.abs(first.y - second.y)).toBeLessThan(3)
      for (const control of [op, value, remove])
        expect(Math.abs(path.y - control.y)).toBeLessThan(5)
      expect(path.width).toBeGreaterThan(value.width)
      expect(await claim.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    } else {
      expect(description.y).toBeGreaterThan(name.y)
      expect(second.y).toBeGreaterThan(first.y)
      expect(op.y).toBeGreaterThan(path.y)
      expect(path.width).toBeGreaterThan(op.width)
    }
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await restrictions.scrollIntoViewIfNeeded()
    await page.screenshot({ path: test.info().outputPath('binding.png'), animations: 'disabled' })
    await dialog.getByRole('button', { name: 'Remove condition 2' }).click()
    await expect(field('Claim 2')).toHaveCount(0)
    await restrictions.locator('summary').click()
    await field('Rate limit').fill('60')
    await restrictions.locator('summary').click()
    await expect(restrictions.locator('summary')).toContainText('Rate limit')
  })
}
