import { chooseFile } from './file-actions'
import { expect, test } from './guarded-test'
import { configurationFixture } from './configuration-fixtures'
import { upstream } from '../src/connections/fixtures'

test('upload a package, bind its tool, save and request publication', async ({ guard, page }) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('POST', '/api/v1/plugins')
  guard.expectRequest('POST', '/api/v1/composite-upstreams')
  guard.expectRequest('PATCH', '/api/v1/upstreams/summary')
  const settings = {
    memoryMiB: 64,
    calls: 4,
    parallel: 2,
    timeoutMs: 2000,
    bytes: 1024,
    pool: { retainMiB: 0, idleSeconds: 60, lifetimeSeconds: 1800, uses: 10000 },
  }
  const plugin = {
    id: 'package-id',
    uploadedBy: { id: 'admin' },
    uploadedAt: '2026-01-01',
    revision: 1,
    settingsRevision: 1,
    repository: 'https://git.example/team/repo',
    abi: 'c1',
    bindingEligible: true,
    name: 'accounts',
    version: '1.0',
    sha256: '1'.repeat(64),
    enabled: true,
    settings,
    tools: [{ name: 'lookup', dependencies: ['customer'], inputSchema: {}, outputSchema: {} }],
  }
  let uploaded = false,
    enabled = false
  let definition: unknown
  await page.route('**/auth/config', (route) => route.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (route) => {
    const capability = configurationFixture(route, 'administrator')
    if (capability) return capability
    const req = route.request(),
      url = new URL(req.url()),
      path = url.pathname.slice('/api/v1'.length)
    const json = (value: unknown, status = 200) => route.fulfill({ status, json: value })
    if (path === '/me')
      return json({ role: 'admin', name: 'Admin' }, req.headers().authorization ? 200 : 401)
    if (path === '/plugins') {
      if (req.method() === 'POST') {
        expect(req.headers()['content-type']).toContain('multipart/form-data; boundary=')
        expect(req.headers()['x-vmcp-csrf']).toBe('1')
        expect(req.postDataBuffer()?.toString()).toContain('https://git.example/team/repo')
        expect(req.postDataBuffer()?.toString()).toContain('"minIdle":2')
        expect(req.postDataBuffer()?.toString()).toContain('filename="example.vmcp"')
        uploaded = true
        return json(plugin, 201)
      }
      return json({ items: uploaded ? [plugin] : [], defaults: settings, uses: [] })
    }
    if (path === '/composite-options') {
      expect(url.searchParams.get('targets')).toBe('true')
      return json({ items: [plugin], targets: [{ upstream: 'source', operations: ['find'] }] })
    }
    if (path === '/composite-upstreams' || path === '/composite-upstreams/summary') {
      if (req.method() === 'POST') {
        definition = req.postDataJSON()
        expect(definition).toMatchObject({
          slug: 'summary',
          pluginId: plugin.id,
          tools: [
            {
              name: 'lookup',
              bindings: [{ dependency: 'customer', upstream: 'source', operation: 'find' }],
            },
          ],
        })
      }
      return json(
        {
          definition,
          version: enabled ? 2 : 1,
          enabled,
          sha256: plugin.sha256,
          needsReview: false,
        },
        req.method() === 'POST' ? 201 : 200,
      )
    }
    if (path === '/upstreams/summary') {
      if (req.method() === 'PATCH') {
        expect(req.headers()['if-match']).toBe('"1"')
        expect(req.postDataJSON()).toEqual({ enabled: true })
        enabled = true
      }
      return json({
        ...upstream,
        slug: 'summary',
        name: 'Summary',
        kind: 'composite_rest',
        transport: 'none',
        enabled,
        version: enabled ? 2 : 1,
      })
    }
    return json({ items: [] })
  })
  await page.goto('/upstreams')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByRole('link', { name: 'Manage plugins' }).click()
  await page.getByRole('link', { name: 'Upload plugin' }).click()
  await page.getByLabel('Repository URL').fill('https://git.example/team/repo')
  await page.getByText(/Execution limits and instance pool/).click()
  await page.getByLabel('Use the gateway minimum idle setting').uncheck()
  await page.getByLabel('Minimum idle instances').fill('2')
  await expect(page.getByText(/Warm target: 128 MiB/)).toBeVisible()
  const picker = page.getByLabel(/CLI package/)
  await chooseFile(picker, {
    name: 'empty.vmcp',
    mimeType: 'application/octet-stream',
    buffer: Buffer.alloc(0),
  })
  await page.getByRole('button', { name: 'Upload package' }).click()
  await expect(page.getByText('Select a non-empty CLI package up to 16 MiB.')).toBeVisible()
  await chooseFile(picker, {
    name: 'example.vmcp',
    mimeType: 'application/octet-stream',
    buffer: Buffer.from('test fixture'),
  })
  await page.getByRole('button', { name: 'Upload package' }).click()
  await expect(page.getByRole('heading', { name: 'accounts · 1.0' })).toBeVisible()
  await expect(page).toHaveURL(/plugins\/versions\/package-id$/)
  await page.getByRole('link', { name: 'Edit settings' }).click()
  await expect(page).toHaveURL(/package-id\/edit$/)
  await page.getByLabel('Memory (MiB)', { exact: true }).fill('128')
  await page.getByRole('button', { name: 'Cancel', exact: true }).click()
  await page.getByRole('button', { name: 'Keep editing' }).click()
  await expect(page.getByLabel('Memory (MiB)', { exact: true })).toHaveValue('128')
  await page.getByRole('link', { name: 'Back to version' }).click()
  await page.getByRole('button', { name: 'Discard changes' }).click()
  await page.getByRole('link', { name: 'All plugin versions' }).click()
  await page.getByRole('link', { name: 'Back to upstreams' }).click()
  await page.getByRole('button', { name: 'Add upstream', exact: true }).click()
  await page.getByRole('link', { name: 'Composite REST', exact: true }).click()
  await page.getByLabel('Name', { exact: true }).fill('Summary API')
  await expect(page.getByLabel('Identifier', { exact: true })).toHaveValue('summary-api')
  await page.getByLabel('Identifier', { exact: true }).fill('summary')
  await page.getByLabel('Name', { exact: true }).fill('Summary')
  await expect(page.getByLabel('Identifier', { exact: true })).toHaveValue('summary')
  await page.getByRole('combobox', { name: 'Plugin version' }).selectOption(plugin.id)
  await page.getByRole('checkbox', { name: 'lookup' }).check()
  await page.getByLabel('REST upstream for customer').selectOption('source')
  await page.getByLabel('Operation for customer').selectOption('find')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page.getByRole('button', { name: 'Edit upstream' }).click()
  await page.getByRole('switch', { name: 'Enabled' }).check()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Enable upstream', exact: true })).toBeVisible()
  expect(enabled).toBe(false)
  await page.getByRole('button', { name: 'Enable upstream', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Edit upstream' })).toBeVisible()
  expect(enabled).toBe(true)
})
