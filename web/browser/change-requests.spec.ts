import { expect, test } from './guarded-test'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
for (const width of [390, 1440]) {
  test('Submit and review an upstream change at ' + width + 'px', async ({ guard, page }) => {
    guard.expectHttpError('/api/v1/me', 401)
    guard.expectRequest('POST', '/api/v1/upstreams')
    guard.expectRequest('POST', '/api/v1/upstreams')
    guard.expectHttpError('/api/v1/me', 401)
    await page.setViewportSize({ width, height: 860 })
    const item = {
      id: 'c7934830-1d08-4965-ad55-f943c82a01dd',
      slug: 'example',
      kind: 'upstream',
      operation: 'create',
      status: 'pending_approval',
      applyAt: '2020-01-01T00:00:00Z',
      canManage: true,
      canApprove: true,
      canCancel: true,
      requestedBy: 'Administrator',
      reason: 'Planlı geçiş',
      changes: { name: { new: 'Example' } },
    }
    let submitted = false,
      decision = ''
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
    await page.route('**/api/v1/**', (r) => {
      const capability = configurationFixture(r, 'administrator')
      if (capability) return capability
      const req = r.request(),
        path = new URL(req.url()).pathname
      if (path.endsWith('/me'))
        return r.fulfill({
          status: req.headers().authorization ? 200 : 401,
          json: {
            role: 'admin',
            name: 'Administrator',
            changeManagement: true,
            manageChanges: true,
          },
        })
      if (path.endsWith('/audit-settings')) return r.fulfill({ json: auditSettings })
      if (path.endsWith('/upstreams') && req.method() === 'POST') {
        if (req.headers()['x-vmcp-change-preview'] === 'true') return r.fulfill({ json: item })
        expect(Buffer.from(req.headers()['x-vmcp-change-reason'], 'base64').toString()).toBe(
          item.reason,
        )
        expect(req.headers()['x-vmcp-apply-at']).toMatch(/^2020-/)
        submitted = true
        return r.fulfill({ status: 202, json: item })
      }
      if (path.endsWith('/change-requests')) return r.fulfill({ json: { items: [item] } })
      if (path.endsWith('/' + item.id)) return r.fulfill({ json: item })
      if (path.endsWith('/decision')) {
        const data = req.postDataJSON()
        expect(data.confirmImmediate).toBe(true)
        decision = data.action
        item.status = 'applied'
        item.canApprove = false
        item.canCancel = false
        return r.fulfill({ json: { id: item.id } })
      }
      return r.fulfill({ json: { items: [] } })
    })
    await page.goto('/upstreams/new')
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await page.getByLabel('Slug', { exact: true }).fill(item.slug)
    await page.getByLabel('Name', { exact: true }).fill('Example')
    await page.getByLabel('URL', { exact: true }).fill('https://example.com/mcp')
    await page.getByRole('button', { name: 'Submit for approval' }).click()
    const dialog = page.getByRole('dialog')
    const submit = dialog.getByRole('button', { name: 'Submit for approval' })
    await expect(submit).toBeDisabled()
    await dialog.getByLabel('Reason for change').fill(item.reason)
    await expect(submit).toBeDisabled()
    await expect(dialog.locator('.panel-body').locator('..')).toHaveCSS(
      'background-color',
      'rgb(255, 255, 255)',
    )
    await dialog.getByRole('button', { name: 'Choose apply at date and time' }).click()
    const picker = page.getByRole('dialog', { name: 'Apply at date and time' })
    await picker.locator('[data-day]').first().click()
    await page.locator('dialog').evaluate((node) => {
      node.addEventListener('animationstart', (event) => {
        if (event.animationName.startsWith('motion-backdrop'))
          node.dataset.backdropRestarted = 'true'
      })
    })
    await picker.getByRole('button', { name: 'Apply', exact: true }).click()
    await expect(picker).toHaveCount(0)
    await expect(dialog).not.toHaveAttribute('data-backdrop-restarted', 'true')
    await expect(dialog.getByLabel('Reason for change')).toHaveValue(item.reason)
    await expect(submit).toBeEnabled()
    await dialog.locator('summary').click()
    await expect(dialog.getByText('Example', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Before', { exact: true })).toHaveCount(0)
    await dialog.locator('input[type=datetime-local]').fill('2020-01-02T12:30')
    await submit.click()
    await expect(dialog.getByRole('link')).toHaveAttribute('href', '/change-requests/' + item.id)
    expect(submitted).toBe(true)
    await dialog.getByRole('button', { name: 'Done' }).click()
    await expect(page).toHaveURL(/\/upstreams$/)
    await expect(dialog).toHaveCount(0)
    await page.goto('/change-requests')
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await page.getByRole('button', { name: 'All', exact: true }).click()
    await page.locator('a[href="/change-requests/' + item.id + '"]').click()
    await page.getByRole('button', { name: 'Approve', exact: true }).click()
    guard.expectRequest('POST', '/api/v1/change-requests/' + item.id + '/decision')
    await dialog.getByRole('button', { name: 'Approve and apply now' }).click()
    await expect(page.getByText('applied', { exact: true })).toBeVisible()
    expect(decision).toBe('approve')
    await page.getByRole('button', { name: 'Back to requests' }).click()
    await expect(page.getByRole('button', { name: 'All', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true',
    )
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      width,
    )
  })
}
