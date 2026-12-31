import { chooseFile, downloadJson } from './file-actions'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { withConfirmation } from './confirmation'
import { expect, test, type Page } from './guarded-test'
import type { AdminToken } from '../src/api'

const token: AdminToken = {
  slug: 'deploy-bot',
  version: 3,
  description: 'Deployment automation',
  scope: 'read',
  tokenPrefix: 'vmcp_admin_',
  expiresAt: '2027-05-01T00:00:00Z',
  revokedAt: null,
  lastUsedAt: '2026-10-15T09:00:00Z',
  status: 'active',
  createdAt: '2026-01-01T00:00:00Z',
}
const document = { apiVersion: 'vmcp/v1', upstreams: [], virtualServers: [] }
async function login(page: Page, role: 'admin' | 'editor' | 'viewer' = 'admin') {
  let tokens: AdminToken[] = [
    token,
    {
      ...token,
      slug: 'expired-admin',
      scope: 'admin',
      expiresAt: '2020-01-01T00:00:00Z',
      lastUsedAt: null,
    },
  ]
  await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (route) => {
    const capability = configurationFixture(
      route,
      role === 'viewer' ? 'reader' : role === 'admin' ? 'administrator' : 'operator',
    )
    if (capability) return capability

    if (new URL(route.request().url()).pathname.endsWith('/admission-settings'))
      return route.fulfill({ json: { revision: 1, total: 1024, perServer: 128, perPrincipal: 16 } })
    if (new URL(route.request().url()).pathname.endsWith('/audit-settings'))
      return route.fulfill({ json: auditSettings })

    const request = route.request(),
      url = new URL(request.url()),
      path = url.pathname
    if (path.endsWith('/roles') || path.endsWith('/permissions') || path.endsWith('/assignments'))
      return route.fulfill({ json: { items: [] } })
    if (path.endsWith('/me'))
      return route.fulfill({
        status: request.headers().authorization ? 200 : 401,
        json: { name: 'Tester', role },
      })
    if (path.endsWith('/info'))
      return route.fulfill({
        json: { version: 'dev-test', configRevision: 17, tenantId: 'demo-tenant' },
      })
    if (path.endsWith('/admin-tokens') && request.method() === 'POST') {
      expect(role).toBe('admin')
      const body = request.postDataJSON()
      expect(body.scope).toBe('read')
      const created = { ...token, ...body, version: 1, tokenPrefix: 'vmcp_new_' }
      tokens = [...tokens, created]
      return route.fulfill({ json: { ...created, token: 'created-admin-test-secret' } })
    }
    if (path.endsWith('/rotate')) {
      expect(role).toBe('admin')
      const slug = path.split('/').at(-2)!,
        old = tokens.find((t) => t.slug === slug)!
      expect(request.headers()['if-match']).toBe(`"${old.version}"`)
      const rotated = { ...old, version: old.version + 1 }
      tokens = tokens.map((t) => (t.slug === slug ? rotated : t))
      return route.fulfill({ json: { ...rotated, token: 'rotated-admin-test-secret' } })
    }
    if (path.endsWith('/revoke')) {
      expect(role).toBe('admin')
      const slug = path.split('/').at(-2)!,
        old = tokens.find((t) => t.slug === slug)!
      expect(request.headers()['if-match']).toBe(`"${old.version}"`)
      const revoked = {
        ...old,
        status: 'revoked' as const,
        revokedAt: '2026-10-15T10:00:00Z',
        version: old.version + 1,
      }
      tokens = tokens.map((t) => (t.slug === slug ? revoked : t))
      return route.fulfill({ json: revoked })
    }
    if (path.endsWith('/admin-tokens')) return route.fulfill({ json: { items: tokens } })
    if (path.endsWith('/export')) return route.fulfill({ json: document })
    if (path.endsWith('/apply')) {
      expect(role).not.toBe('viewer')
      expect(request.headers()['if-match']).toBe('"17"')
      expect(url.searchParams.get('prune')).toBe('true')
      return route.fulfill({
        json: {
          changes: [{ kind: 'upstream', slug: 'alpha', action: 'delete' }],
          configRevision: 17,
        },
      })
    }
    if (path.endsWith('/openapi.json')) return route.fulfill({ json: { openapi: '3.1.0' } })
    return route.fulfill({ json: { items: [] } })
  })
  await page.goto('/settings')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await expect(page.getByRole('navigation', { name: 'Settings sections' })).toBeVisible()
}

test('settings token filters details and creation share responsive management panels', async ({
  guard,
  page,
}) => {
  // Navigation unmounts permission checks that may still be in flight.
  guard.allowAbort('/api/v1/configuration-access')
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('POST', '/api/v1/admin-tokens')
  guard.expectRequest('POST', '/api/v1/admin-tokens/release-agent/revoke')
  await login(page)
  await page.getByRole('link', { name: 'Gateway and API' }).click()
  await expect(
    page
      .getByRole('region', { name: 'Gateway information' })
      .getByText('demo-tenant', { exact: true }),
  ).toBeVisible()
  await page.goBack()
  await page.getByRole('heading', { name: 'Settings', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('settings-overview.png'),
    animations: 'disabled',
  })
  await page.getByRole('link', { name: 'Admin API tokens', exact: true }).click()
  await page.getByLabel('Admin token scope').selectOption('admin')
  await page.getByLabel('Admin token status').selectOption('expired')
  await expect(page.getByRole('button', { name: 'expired-admin', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'deploy-bot', exact: true })).toHaveCount(0)
  await page.getByLabel('Admin token scope').selectOption('')
  await page.getByLabel('Admin token status').selectOption('')
  await page
    .getByRole('region', { name: 'Stored tokens' })
    .evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await page.screenshot({
    path: test.info().outputPath('admin-tokens.png'),
    animations: 'disabled',
  })
  await page.getByRole('button', { name: 'deploy-bot', exact: true }).click()
  let detail = page.getByRole('dialog', { name: 'deploy-bot', exact: true })
  await expect(detail.getByRole('region', { name: 'Token metadata' })).toBeVisible()
  await page.screenshot({
    path: test.info().outputPath('admin-token-detail.png'),
    animations: 'disabled',
  })
  await detail.getByRole('button', { name: 'Close', exact: true }).click()
  await page.getByRole('button', { name: 'New token', exact: true }).click()
  const form = page.getByRole('dialog', { name: 'New admin token', exact: true })
  await expect(form.getByRole('combobox', { name: 'Access level', exact: true })).toHaveValue(
    'read',
  )
  const tokenName = form.getByLabel('Name', { exact: true })
  await tokenName.pressSequentially('ci-pipeline')
  await expect(tokenName).toHaveValue('ci-pipeline')
  await tokenName.clear()
  await tokenName.pressSequentially('release_agent')
  await expect(tokenName).toHaveValue('release-agent')
  await page.screenshot({
    path: test.info().outputPath('admin-token-create.png'),
    animations: 'disabled',
  })
  await page.setViewportSize({ width: 390, height: 844 })
  expect(
    await form
      .locator('section')
      .first()
      .evaluate((el) => el.scrollWidth <= el.clientWidth),
  ).toBe(true)
  await page.screenshot({
    path: test.info().outputPath('admin-token-create-mobile.png'),
    animations: 'disabled',
  })
  await withConfirmation(page, true, () =>
    form.getByRole('button', { name: 'Create', exact: true }).click(),
  )
  const secret = page.getByRole('dialog', { name: 'Admin token created', exact: true })
  await expect(secret.getByText('created-admin-test-secret', { exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(secret).toBeVisible()
  await secret.getByRole('button', { name: 'I have saved it', exact: true }).click()
  await expect(page.getByText('created-admin-test-secret', { exact: true })).toHaveCount(0)
  const row = page
    .getByRole('row')
    .filter({ has: page.getByRole('button', { name: 'release-agent', exact: true }) })
  await withConfirmation(page, true, () =>
    row.getByRole('button', { name: 'Revoke', exact: true }).click(),
  )
  await expect(row.getByText('revoked', { exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('rotation retains one-time acknowledgement and versioned token mutation', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('POST', '/api/v1/admin-tokens/deploy-bot/rotate')
  await login(page)
  await page.getByRole('link', { name: 'Admin API tokens', exact: true }).click()
  const row = page
    .getByRole('row')
    .filter({ has: page.getByRole('button', { name: 'deploy-bot', exact: true }) })
  await withConfirmation(page, true, () =>
    row.getByRole('button', { name: 'Rotate', exact: true }).click(),
  )
  const secret = page.getByRole('dialog', { name: 'Token rotated', exact: true })
  await expect(secret.getByText('rotated-admin-test-secret', { exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(secret).toBeVisible()
  await secret.getByRole('button', { name: 'I have saved it', exact: true }).click()
  await expect(page.getByText('rotated-admin-test-secret', { exact: true })).toHaveCount(0)
})

for (const role of ['viewer', 'editor'] as const)
  test(`${role} keeps token management restricted while configuration controls match its role`, async ({
    guard,
    page,
  }) => {
    guard.expectHttpError('/api/v1/me', 401)
    await login(page, role)
    await page.getByRole('link', { name: 'Admin API tokens', exact: true }).click()
    await expect(page.getByRole('button', { name: 'New token', exact: true })).toHaveCount(0)
    for (const button of await page.getByRole('button', { name: 'Rotate', exact: true }).all())
      await expect(button).toBeDisabled()
    await page.getByRole('button', { name: 'deploy-bot', exact: true }).click()
    const detail = page.getByRole('dialog', { name: 'deploy-bot', exact: true })
    await expect(detail.getByRole('region', { name: 'Token metadata' })).toBeVisible()
    await detail.getByRole('button', { name: 'Close', exact: true }).click()
    await page.goBack()
    await page.getByRole('link', { name: 'Configuration as code' }).click()
    if (role === 'viewer') {
      await expect(page.getByRole('button', { name: 'Preview changes', exact: true })).toHaveCount(
        0,
      )
      await page.getByRole('button', { name: 'Export configuration', exact: true }).click()
      await expect(page.getByLabel('Import configuration')).toHaveCount(0)
      const copy = page.getByRole('button', { name: 'Copy exported configuration', exact: true })
      await page.evaluate(() => {
        const clipboard = navigator.clipboard
        Object.defineProperty(clipboard, 'writeText', {
          configurable: true,
          value: async () => {
            Reflect.deleteProperty(clipboard, 'writeText')
            throw new DOMException('Denied', 'NotAllowedError')
          },
        })
      })
      await copy.click()
      await expect(
        page.getByText('Copy failed. Select the text and copy it manually.'),
      ).toBeVisible()
      await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
      await copy.click()
      await expect
        .poll(() => page.evaluate(() => navigator.clipboard.readText()))
        .toBe(JSON.stringify(document, null, 2))
      await page.goBack()
      await page.getByRole('link', { name: 'Gateway and API' }).click()
      const schema = await downloadJson(
        page.getByRole('button', { name: 'Download OpenAPI JSON', exact: true }),
        'vmcp-openapi.json',
      )
      expect(schema).toEqual({ openapi: '3.1.0' })
    } else {
      await page.getByRole('button', { name: 'Preview changes', exact: true }).click()
      await expect(page.getByRole('alert')).toContainText('Configuration document is required.')
    }
    await page.setViewportSize({ width: 390, height: 844 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  })

test('configuration preview preserves revision guards and invalidates on edits', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('POST', '/api/v1/apply')
  guard.expectRequest('POST', '/api/v1/apply')
  guard.expectRequest('POST', '/api/v1/apply')
  await login(page)
  await page.getByRole('link', { name: 'Configuration as code' }).click()
  const source = page.getByRole('textbox', { name: 'Configuration document', exact: true })
  await source.fill(JSON.stringify(document, null, 2))
  await page.getByRole('checkbox', { name: 'Prune configuration absent from document' }).check()
  await page.getByRole('button', { name: 'Preview changes', exact: true }).click()
  await expect(
    page
      .getByRole('table', { name: 'Proposed configuration changes' })
      .getByText('alpha', { exact: true }),
  ).toBeVisible()
  await page
    .getByRole('region', { name: 'Configuration as code' })
    .evaluate((el) => el.scrollIntoView({ block: 'start' }))
  await page.screenshot({
    path: test.info().outputPath('settings-configuration-preview.png'),
    animations: 'disabled',
  })
  const picker = page.getByLabel('Import configuration')
  const updated = JSON.stringify({ ...document, bindings: [] })
  const file = { name: 'config.json', mimeType: 'application/json', buffer: Buffer.from(updated) }
  await withConfirmation(page, false, () => chooseFile(picker, file))
  await expect(picker).toHaveValue('')
  await expect(source).toHaveValue(JSON.stringify(document, null, 2))
  await expect(page.getByRole('button', { name: 'Apply preview', exact: true })).toBeVisible()
  await withConfirmation(page, true, () => chooseFile(picker, file))
  await expect(source).toHaveValue(updated)
  await expect(page.getByRole('button', { name: 'Apply preview', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Preview changes', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Apply preview', exact: true })).toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({
    path: test.info().outputPath('settings-configuration-mobile.png'),
    animations: 'disabled',
  })
  await withConfirmation(page, true, () =>
    page.getByRole('button', { name: 'Apply preview', exact: true }).click(),
  )
  await expect(page.getByRole('button', { name: 'Apply preview', exact: true })).toHaveCount(0)
  await expect(source).toHaveValue(JSON.stringify(document, null, 2))
})

for (const width of [1280, 390])
  test(`runtime protection settings save at ${width}px`, async ({ guard, page }) => {
    guard.expectHttpError('/api/v1/me', 401)
    guard.expectRequest('PUT', '/api/v1/admission-settings')
    await page.setViewportSize({ width, height: 900 })
    await login(page)
    await page.route('**/api/v1/admission-settings', async (route) => {
      if (route.request().method() === 'PUT') {
        const body = route.request().postDataJSON()
        expect(body).toEqual({ revision: 1, total: 1024, perServer: 128, perPrincipal: 20 })
        return route.fulfill({ json: { ...body, revision: 2 } })
      }
      return route.fulfill({ json: { revision: 1, total: 1024, perServer: 128, perPrincipal: 16 } })
    })
    await page.getByRole('link', { name: 'Runtime protection' }).click()
    const panel = page.getByRole('region', { name: 'Concurrent request limits' })
    await panel.scrollIntoViewIfNeeded()
    const fields = panel.getByRole('spinbutton')
    await expect(fields).toHaveCount(3)
    const availableWidth = await panel.evaluate((el) => {
      const parent = el.parentElement!
      const style = getComputedStyle(parent)
      return parent.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)
    })
    expect(await panel.evaluate((el) => el.offsetWidth)).toBeCloseTo(availableWidth, 0)
    const positions = () =>
      fields.evaluateAll((nodes) => nodes.map((node) => node.getBoundingClientRect().top))
    if (width >= 768) {
      expect(new Set(await positions()).size).toBe(1)
      // Force the middle label onto multiple lines.
      const style = await page.addStyleTag({
        content: 'fieldset label:nth-child(2) > span { max-width: 7ch }',
      })
      expect(new Set(await positions()).size).toBe(1)
      await style.evaluate((el) => el.remove())
    } else {
      const [first, second, third] = await positions()
      expect(first).toBeLessThan(second)
      expect(second).toBeLessThan(third)
    }
    await panel.getByLabel('Per principal').fill('20')
    await panel.getByRole('button', { name: 'Save runtime protection' }).click()
    await expect(panel.getByRole('status')).toContainText('Runtime protection saved')
    await page.screenshot({
      path: test.info().outputPath('runtime-protection.png'),
      animations: 'disabled',
    })
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
    ).toBe(true)
  })

test('settings loads only the selected editor and guards navigation away from a draft', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  const reads: string[] = []
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname
    if (/\/(admin-tokens|audit-settings|admission-settings|export)$/.test(path)) reads.push(path)
  })
  await login(page)
  expect(reads).toEqual([])
  await page.getByRole('link', { name: 'Runtime protection' }).click()
  await expect(page).toHaveURL(/settings\/runtime$/)
  const field = page.getByLabel('Per principal')
  await field.fill('21')
  expect(reads).toEqual(['/api/v1/admission-settings'])
  const back = page
    .locator('a[href="/settings"]')
    .filter({ has: page.locator('.lucide-arrow-left') })
  await withConfirmation(page, false, () => back.click())
  await expect(field).toHaveValue('21')
  await withConfirmation(page, true, () => back.click())
  await expect(page.getByRole('navigation', { name: 'Settings sections' })).toBeVisible()
})

test('configuration import rejects invalid JSON before sending any requests to apply', async ({
  page,
  guard,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await login(page)
  await page.getByRole('link', { name: 'Configuration as code' }).click()
  await chooseFile(page.getByLabel('Import configuration'), {
    name: 'invalid.json',
    mimeType: 'application/json',
    buffer: Buffer.from('{'),
  })
  await expect(
    page.getByRole('textbox', { name: 'Configuration document', exact: true }),
  ).toHaveValue('{')
  await page.getByRole('button', { name: 'Preview changes', exact: true }).click()
  await expect(page.getByText(/Configuration is not valid JSON/).first()).toBeVisible()
  await expect(page.getByRole('button', { name: 'Apply preview', exact: true })).toHaveCount(0)
})

test('certificate file selection checks size locally then previews without saving', async ({
  page,
  guard,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await login(page)
  const pem = '-----BEGIN CERTIFICATE-----\nfixture\n-----END CERTIFICATE-----'
  await page.route('**/api/v1/certificates', (route) =>
    route.fulfill({ json: { items: [], enabled: true } }),
  )
  await page.route('**/api/v1/certificates/preview-chain', (route) => {
    expect(route.request().postDataJSON()).toEqual({ pem })
    return route.fulfill({
      json: {
        items: [
          {
            pem,
            subject: 'Fixture CA',
            issuer: 'Fixture CA',
            kind: 'CA',
            fingerprint: 'abc',
            notBefore: '2020-01-01T00:00:00Z',
            notAfter: '2099-01-01T00:00:00Z',
          },
        ],
      },
    })
  })
  await page.getByRole('link', { name: 'Certificates', exact: true }).click()
  await page.getByRole('button', { name: 'Add certificate' }).click()
  const dialog = page.getByRole('dialog', { name: 'Add certificate' })
  const trigger = dialog.getByText('Choose file', { exact: true })
  const file = { name: 'example.pem', mimeType: 'application/x-pem-file', buffer: Buffer.from(pem) }
  await chooseFile(trigger, { ...file, buffer: Buffer.alloc(512 * 1024 + 1) })
  await expect(dialog.getByText(/The file limit is 512 KiB/)).toBeVisible()
  guard.expectRequest('POST', '/api/v1/certificates/preview-chain')
  await chooseFile(trigger, file)
  await expect(dialog.getByLabel('Display name')).toHaveValue('Fixture CA')
  await expect(dialog.getByRole('button', { name: 'Save certificate' })).toBeEnabled()
})
