import { chooseFile, downloadJson } from './file-actions'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect } from '@playwright/test'
import { test } from './guarded-test'
import { upstream } from '../src/connections/fixtures'
const definition = 'openapi: 3.1.0\ninfo: {title: Orders}\npaths: {}'
for (const width of [1280, 390])
  test(`REST imports stay in draft and preserve security at ${width}px`, async ({
    page,
    guard,
  }) => {
    await page.setViewportSize({ width, height: 900 })
    const writes: Record<string, unknown>[] = []
    let analyzed = 0
    const existing = {
      name: 'lookup',
      description: 'Existing tool',
      method: 'GET',
      path: '/existing',
      enabled: true,
      readOnly: true,
      parameters: [],
    }
    const imported = {
      name: 'lookup',
      description: 'Imported orders',
      method: 'GET',
      path: '/orders',
      enabled: true,
      readOnly: false,
      parameters: [],
      responseSchema: { type: 'object' },
    }
    let saved = {
      ...upstream,
      kind: 'rest',
      headerNames: ['X-API-Key'],
      rest: {
        auth: { type: 'basic', username: 'service', hasPassword: true },
        forwardIdentity: true,
        requireIdentity: true,
        allowInsecureHttp: false,
        timeoutSeconds: 30,
        operations: [{ ...existing, headers: { 'X-Local': 'synthetic-private-value' } }],
      },
    }
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
    await page.route('**/api/v1/**', (r) => {
      const capability = configurationFixture(r, 'administrator')
      if (capability) return capability

      if (new URL(r.request().url()).pathname.endsWith('/audit-settings'))
        return r.fulfill({ json: auditSettings })

      const request = r.request(),
        path = new URL(request.url()).pathname
      if (path.endsWith('/me'))
        return r.fulfill({
          status: request.headers().authorization ? 200 : 401,
          json: { role: 'admin', name: 'Tester' },
        })
      if (path.endsWith('/rest-imports')) {
        expect(request.postDataJSON()).toEqual({ document: definition })
        analyzed++
        return r.fulfill({
          json: {
            title: 'Orders',
            version: '3.1.0',
            servers: ['https://orders.example'],
            warnings: ['Authentication and headers are preserved.'],
            operations: [
              {
                id: 'GET /orders',
                method: 'GET',
                path: '/orders',
                summary: 'List orders',
                tags: ['orders'],
                operation: imported,
                warnings: [],
                errors: [],
              },
              {
                id: 'POST /upload',
                method: 'POST',
                path: '/upload',
                summary: 'Upload files',
                tags: [],
                warnings: [],
                errors: ['Multipart is unsupported'],
              },
            ],
          },
        })
      }
      if (request.method() === 'PATCH') {
        expect(request.headers()['if-match']).toBe(JSON.stringify(String(saved.version)))
        writes.push(request.postDataJSON())
        saved = { ...saved, ...request.postDataJSON(), version: 3 }
        return r.fulfill({ json: saved })
      }
      if (path === '/api/v1/upstreams/' + saved.slug) return r.fulfill({ json: saved })
      if (path.endsWith('/upstreams')) return r.fulfill({ json: { items: [saved] } })
      if (path.endsWith('/catalog'))
        return r.fulfill({
          json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
        })
      return r.fulfill({ json: { items: [] } })
    })
    guard.expectHttpError('/api/v1/me', 401)
    await page.goto(`/upstreams/${upstream.slug}`)
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await page.getByRole('button', { name: 'Edit upstream', exact: true }).click()
    await page.locator('summary').filter({ hasText: 'REST operations' }).click()
    const menu = page.getByRole('button', { name: 'Import / export' })
    const trigger = page.getByRole('button', { name: 'Import operations file' })
    const review = page.getByRole('dialog', { name: 'Review operation changes' })
    await menu.click()
    const exported = await downloadJson(
      page.getByRole('button', { name: 'Export operations' }),
      'rest-operations.json',
    )
    expect(exported).toEqual({ format: 'vmcp.rest-operations.v1', operations: [existing] })
    const operationsFile = {
      name: 'operations.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify(exported)),
    }
    await menu.click()
    await chooseFile(trigger, null)
    await expect(review).toBeHidden()
    await menu.click()
    await chooseFile(trigger, { ...operationsFile, buffer: Buffer.from('{}') })
    await expect(page.getByText(/Choose a v1 vMCP REST operations file/)).toBeVisible()
    await menu.click()
    await chooseFile(trigger, operationsFile)
    await expect(review.getByText('No matching changes.')).toBeVisible()
    await page.keyboard.press('Escape')
    const update = {
      ...operationsFile,
      buffer: Buffer.from(JSON.stringify({ ...exported, operations: [imported] })),
    }
    for (let attempt = 0; attempt < 2; attempt++) {
      await menu.click()
      await chooseFile(trigger, update)
      await expect(review.getByText('Update lookup')).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(review).toBeHidden()
    }
    await menu.click()
    await page.getByRole('button', { name: 'Import OpenAPI / Swagger', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Import OpenAPI / Swagger', exact: true })
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    const definitionFile = dialog.getByLabel('Definition file', { exact: true })
    await chooseFile(definitionFile, operationsFile)
    await expect(dialog.getByLabel('OpenAPI / Swagger definition', { exact: true })).toHaveValue(
      operationsFile.buffer.toString(),
    )
    await dialog.getByRole('button', { name: 'Analyze definition', exact: true }).click()
    await expect(
      dialog.getByText('Choose Import operations file for a vMCP operations file.'),
    ).toBeVisible()
    await chooseFile(definitionFile, {
      name: 'orders.yaml',
      mimeType: 'application/yaml',
      buffer: Buffer.from(definition),
    })
    await expect(dialog.getByLabel('OpenAPI / Swagger definition', { exact: true })).toHaveValue(
      definition,
    )
    expect(analyzed).toBe(0)
    guard.expectRequest('POST', '/api/v1/rest-imports')
    await dialog.getByRole('button', { name: 'Analyze definition', exact: true }).click()
    await expect(dialog.getByRole('checkbox', { name: 'POST /upload', exact: true })).toBeDisabled()
    await expect(
      dialog.getByText('Cannot select: Multipart is unsupported', { exact: true }),
    ).toBeVisible()
    await dialog.getByLabel('Filter import availability', { exact: true }).selectOption('blocked')
    await expect(dialog.getByRole('checkbox', { name: 'GET /orders', exact: true })).toHaveCount(0)
    await dialog.getByLabel('Filter import availability', { exact: true }).selectOption('all')
    await expect(
      dialog.getByRole('checkbox', { name: 'GET /orders', exact: true }),
    ).not.toBeChecked()
    await dialog.getByRole('checkbox', { name: 'GET /orders', exact: true }).check()
    await expect(dialog.getByText('Tool: lookup_2', { exact: false })).toBeVisible()
    expect(writes).toHaveLength(0)
    await page.screenshot({ path: `/tmp/vmcp-import-${width}.png`, fullPage: true })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await dialog.getByRole('button', { name: 'Add 1 to draft', exact: true }).click()
    await expect(dialog).not.toBeVisible()
    await page.getByRole('button', { name: 'Edit operation lookup_2', exact: true }).click()
    const editor = page.getByRole('dialog', { name: 'Edit REST operation', exact: true })
    await editor.getByLabel('Tool name', { exact: true }).fill('imported_orders')
    await expect(editor.getByLabel('MCP tool definition')).toContainText('imported_orders')
    await editor
      .getByRole('button', { name: 'Apply operation to upstream draft', exact: true })
      .click()
    await expect(editor).not.toBeVisible()
    expect(writes).toHaveLength(0)
    guard.expectRequest('PATCH', '/api/v1/upstreams/' + upstream.slug)
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect.poll(() => writes.length).toBe(1)
    expect(writes[0]).toMatchObject({
      rest: {
        auth: { type: 'basic', username: 'service', hasPassword: true },
        forwardIdentity: true,
        requireIdentity: true,
        allowInsecureHttp: false,
        operations: [existing, { ...imported, name: 'imported_orders' }],
      },
    })
    expect(writes[0]).not.toHaveProperty('headers')
    await expect(page.getByRole('button', { name: 'Edit upstream', exact: true })).toBeVisible()

    guard.expectHttpError('/api/v1/me', 401)
    await page.reload()
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await page.getByRole('button', { name: 'Edit upstream', exact: true }).click()
    await page.locator('summary').filter({ hasText: 'REST operations' }).click()
    await expect(page.getByRole('button', { name: /^Edit operation / })).toHaveCount(2)
    await expect(
      page.getByRole('button', { name: 'Edit operation lookup', exact: true }),
    ).toBeVisible()
    await page.getByRole('button', { name: 'Edit operation imported_orders', exact: true }).click()
    await expect(editor.getByLabel('Tool name', { exact: true })).toHaveValue('imported_orders')
    await expect(editor.getByLabel('MCP tool definition')).toContainText('Imported orders')
    await page.keyboard.press('Escape')
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    expect(writes).toHaveLength(1)
  })
