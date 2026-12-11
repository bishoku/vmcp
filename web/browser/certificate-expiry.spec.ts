import { expect, test } from '@playwright/test'
import { configurationFixture } from './configuration-fixtures'

test('OIDC admin sees the certificate expiry summary only on the login return', async ({
  page,
}) => {
  let summaryReads = 0
  await page.route('**/api/v1/**', async (route) => {
    const access = configurationFixture(route, 'administrator')
    if (access) return access
    switch (new URL(route.request().url()).pathname) {
      case '/api/v1/me':
        return route.fulfill({
          json: { id: 'admin', name: 'Administrator', role: 'admin', via: 'oidc' },
        })
      case '/api/v1/certificates/expiry':
        summaryReads++
        return route.fulfill({ json: { enabled: true, expired: 1, expiring: 2 } })
      case '/api/v1/certificates':
        return route.fulfill({ json: { enabled: true, items: [] } })
      default:
        return route.fulfill({ json: { items: [] } })
    }
  })
  await page.goto('/settings/certificates?signed-in=1')
  const notice = page.getByRole('dialog', { name: 'Certificate expiry' })
  await expect(notice).toContainText('1 expired · 2 expiring in the next 30 days')
  await notice.getByRole('link', { name: 'View certificates' }).click()
  await expect(page).toHaveURL(/\/settings\/certificates$/)
  await page.reload()
  await expect(page.getByRole('button', { name: 'Add certificate' })).toBeVisible()
  await expect(notice).toHaveCount(0)
  expect(summaryReads).toBe(1)
})
