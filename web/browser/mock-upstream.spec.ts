import { upstreamSection } from './editor-section'
import { configurationFixture } from './configuration-fixtures'
import { expect, test } from './guarded-test'
import { auditSettings } from './audit-fixtures'
import { upstream } from '../src/connections/fixtures'
for (const width of [390, 1440])
  test(`mock upstream creation, scoped publication and editing at ${width}px`, async ({
    guard,
    page,
  }) => {
    guard.expectHttpError('/api/v1/me', 401)
    guard.expectRequest('POST', '/api/v1/upstreams')
    guard.expectRequest('POST', '/api/v1/upstreams/orders-mock/mock/sync')
    guard.expectHttpError('/api/v1/me', 401)
    await page.setViewportSize({ width, height: 900 })
    let saved: Record<string, unknown> | null = null,
      active = false
    const writes: Record<string, unknown>[] = []
    const syncs: string[] = []
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
    await page.route('**/api/v1/**', (r) => {
      const capability = configurationFixture(r, 'administrator')
      if (capability) return capability

      const req = r.request(),
        path = new URL(req.url()).pathname
      if (path.endsWith('/audit-settings')) return r.fulfill({ json: auditSettings })
      if (path.endsWith('/me'))
        return r.fulfill({
          status: req.headers().authorization ? 200 : 401,
          json: { role: 'admin', name: 'Tester' },
        })
      if (path.endsWith('/mock-provider'))
        return r.fulfill({ json: { enabled: true, url: 'http://wiremock:8080' } })
      if (path.endsWith('/upstreams') && req.method() === 'POST') {
        const body = req.postDataJSON()
        writes.push(body)
        saved = {
          ...upstream,
          ...body,
          rest: { ...body.rest, mock: { namespace: 'a'.repeat(32) } },
          version: 1,
        }
        return r.fulfill({ status: 201, json: saved })
      }
      if (path.endsWith('/mock/sync')) {
        syncs.push(req.headers()['if-match'])
        active = true
        return r.fulfill({ json: { state: 'active', ruleCount: 2 } })
      }
      if (path.endsWith('/mock/status'))
        return r.fulfill({ json: { state: active ? 'active' : 'pending', ruleCount: 2 } })
      if (saved && path === '/api/v1/upstreams/' + saved.slug) return r.fulfill({ json: saved })
      if (path.endsWith('/upstreams')) return r.fulfill({ json: { items: saved ? [saved] : [] } })
      if (path.endsWith('/catalog'))
        return r.fulfill({
          json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
        })
      return r.fulfill({ json: { items: [] } })
    })
    await page.goto('/upstreams/new')
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await expect(
      page.getByLabel('Upstream type', { exact: true }).locator('option[value="mock"]'),
    ).toBeEnabled()
    await page.getByLabel('Upstream type', { exact: true }).selectOption('mock')
    await page.getByLabel('Slug', { exact: true }).fill('orders-mock')
    await page.getByLabel('Name', { exact: true }).fill('Orders mock')
    await expect(page.getByLabel('URL', { exact: true })).toHaveValue('http://wiremock:8080')
    await expect(page.getByLabel('URL', { exact: true })).toHaveAttribute('readonly', '')
    await upstreamSection(page, 'tools')
    await page.getByRole('button', { name: 'Quick mock operation', exact: true }).click()
    const quick = page.getByRole('dialog', { name: 'Quick mock operation', exact: true })
    await quick.getByLabel('Quick mock tool name').fill('sample')
    await quick.getByLabel('Quick mock method').selectOption('POST')
    await quick.getByLabel('Quick mock path').fill('/sample')
    await quick
      .getByLabel('Quick mock request example')
      .fill(JSON.stringify({ order: { items: [{ productId: 'SKU-42', quantity: 2 }] } }))
    await quick.getByRole('button', { name: 'Review operation', exact: true }).click()
    const operation = page.getByRole('dialog', {
      name: /^(Edit|Create) REST operation$/,
      exact: true,
    })
    await operation.getByLabel('Tool name', { exact: true }).fill('sample')
    await operation.getByLabel('Operation path', { exact: true }).fill('/sample')
    await operation.getByRole('tab', { name: 'Parameters (0)', exact: true }).click()
    await operation.getByRole('button', { name: 'Add query parameter', exact: true }).click()
    await operation.getByLabel('Parameter 1 name', { exact: true }).fill('name')
    await operation.getByRole('tab', { name: 'Mock responses', exact: true }).click()
    await operation.getByRole('button', { name: 'Add dynamic response', exact: true }).click()
    await operation.getByLabel('Response status', { exact: true }).fill('201')
    await operation.getByLabel('Response delay', { exact: true }).fill('25')
    await operation.getByRole('button', { name: 'Add response header', exact: true }).click()
    await expect(
      operation.getByRole('button', { name: 'Apply operation to upstream draft', exact: true }),
    ).toBeDisabled()
    await operation.getByLabel('Response header 1 name', { exact: true }).fill('X-Mock')
    await operation.getByLabel('Response header 1 value', { exact: true }).fill('yes')
    await operation.getByLabel('Condition source', { exact: true }).selectOption('bodyPatterns')
    await operation
      .getByLabel('Body schema field', { exact: true })
      .selectOption('$["order"]["items"][*]["productId"]')
    await operation.getByLabel('Condition operator', { exact: true }).selectOption('anyEqualTo')
    await operation.getByLabel('Condition value', { exact: true }).fill('SKU-42')
    await expect(
      operation.getByRole('button', { name: 'Apply operation to upstream draft', exact: true }),
    ).toBeDisabled()
    await operation.getByRole('button', { name: 'Add condition', exact: true }).click()
    await expect(
      operation.getByRole('button', { name: 'Apply operation to upstream draft', exact: true }),
    ).toBeEnabled()
    await operation.getByLabel('Response body', { exact: true }).fill('[')
    await expect(
      operation.getByRole('button', { name: 'WireMock JSON', exact: true }),
    ).toBeDisabled()
    await operation.getByLabel('Response body', { exact: true }).fill('{"id":42}')
    await page.screenshot({ path: test.info().outputPath(`mock-visual-${width}.png`) })
    expect(await operation.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await operation.getByRole('button', { name: 'WireMock JSON', exact: true }).click()
    const visual = JSON.parse(
      await operation.getByLabel('Mock response rules JSON', { exact: true }).inputValue(),
    )
    expect(visual[1].request.bodyPatterns).toEqual([
      { matchesJsonPath: '$["order"]["items"][?(@["productId"] == "SKU-42")]' },
    ])
    expect(visual[1].response).toMatchObject({
      status: 201,
      fixedDelayMilliseconds: 25,
      headers: { 'X-Mock': 'yes' },
      jsonBody: { id: 42 },
    })
    const rules = [
      {
        name: 'fallback',
        priority: 10,
        response: { status: 200, jsonBody: { message: 'No name' } },
      },
      {
        name: 'greeting',
        priority: 1,
        request: { queryParameters: { name: { matches: '.+' } } },
        response: {
          status: 200,
          jsonBody: { message: 'Hello {{request.query.name}}' },
          transformers: ['response-template'],
        },
      },
    ]
    await operation
      .getByLabel('Mock response rules JSON', { exact: true })
      .fill(JSON.stringify([{ ...rules[0], request: { urlPattern: '.*' } }]))
    await expect(
      operation.getByRole('button', { name: 'Apply operation to upstream draft', exact: true }),
    ).toBeDisabled()
    await operation
      .getByLabel('Mock response rules JSON', { exact: true })
      .fill(JSON.stringify(rules, null, 2))
    await page.screenshot({ path: test.info().outputPath(`mock-rules-${width}.png`) })
    expect(await operation.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    expect(writes).toHaveLength(0)
    await operation
      .getByRole('button', { name: 'Apply operation to upstream draft', exact: true })
      .click()
    await expect(operation).not.toBeVisible()
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect.poll(() => writes.length).toBe(1)
    const body = writes[0] as {
      kind: string
      url: string
      rest: { mock: unknown; operations: { mockRules: unknown[] }[] }
    }
    expect(body.kind).toBe('rest')
    expect(body.rest.mock).toEqual({})
    expect(body.rest.operations[0].mockRules).toEqual(rules)
    await page
      .getByRole('navigation', { name: 'Upstream views' })
      .getByRole('link', { name: 'Tools', exact: true })
      .click()
    const status = page.getByRole('region', { name: 'Mock upstream status', exact: true })
    await expect(status.getByRole('status')).toContainText('pending')
    await status.getByRole('button', { name: 'Apply mock definitions now', exact: true }).click()
    await expect(status.getByRole('status')).toContainText('active')
    expect(syncs).toEqual(['"1"'])
    guard.allowAbort('/api/v1/configuration-access')
    await page.reload()
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await page.getByRole('button', { name: 'Edit upstream', exact: true }).click()
    await expect(page.getByRole('region', { name: 'REST operations', exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Edit operation sample', exact: true }).click()
    await operation.getByRole('tab', { name: 'Mock responses', exact: true }).click()
    await operation.getByRole('button', { name: 'WireMock JSON', exact: true }).click()
    expect(
      JSON.parse(
        await operation.getByLabel('Mock response rules JSON', { exact: true }).inputValue(),
      ),
    ).toEqual(rules)
  })
test('mock integration stays optional and unavailable provider does not block REST creation', async ({
  page,
}) => {
  await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (r) => {
    const capability = configurationFixture(r, 'administrator')
    if (capability) return capability
    const path = new URL(r.request().url()).pathname
    if (path.endsWith('/me')) return r.fulfill({ json: { role: 'admin', name: 'Tester' } })
    if (path.endsWith('/audit-settings')) return r.fulfill({ json: auditSettings })
    if (path.endsWith('/mock-provider')) return r.fulfill({ json: { enabled: false, url: '' } })
    return r.fulfill({ json: { items: [] } })
  })
  await page.goto('/upstreams/new')
  await expect(
    page.getByLabel('Upstream type', { exact: true }).locator('option[value="mock"]'),
  ).toBeDisabled()
  await page.getByLabel('Upstream type', { exact: true }).selectOption('rest')
  await upstreamSection(page, 'tools')
  await expect(page.getByRole('button', { name: 'Add operation', exact: true })).toBeEnabled()
})

test('type picker and section navigation retain separate mock and REST drafts', async ({
  page,
}) => {
  await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: true } }))
  await page.route('**/api/v1/**', (r) => {
    const capability = configurationFixture(r, 'administrator')
    if (capability) return capability
    const path = new URL(r.request().url()).pathname
    if (path.endsWith('/me'))
      return r.fulfill({ json: { name: 'Tester', role: 'admin', via: 'oidc' } })
    if (path.endsWith('/mock-provider'))
      return r.fulfill({ json: { enabled: true, url: 'http://wiremock:8080' } })
    return r.fulfill({ json: { items: [] } })
  })
  await page.goto('/upstreams/new?choose=1')
  await page.getByRole('link', { name: 'REST API', exact: true }).click()
  const field = (name: string) => page.getByLabel(name, { exact: true })
  const tab = async (name: string) => page.getByRole('tab', { name, exact: true }).click()
  await field('Name').fill('Retail')
  await field('URL').fill('https://retail.example/api')
  await tab('Operations (0)')
  await expect(page.getByLabel('Find an operation')).toBeHidden()
  await page.getByRole('button', { name: 'Add operation', exact: true }).click()
  await field('Tool name').fill('getBalance')
  await field('Operation path').fill('/balance')
  await page.getByRole('button', { name: 'Apply operation to upstream draft' }).click()
  await tab('Metadata')
  await page.getByRole('button', { name: 'Add virtual server metadata' }).click()
  await expect(field('Metadata namespace')).toHaveValue('vmcp/internal')
  await tab('General')
  await field('Upstream type').selectOption('mock')
  await expect(field('URL')).toHaveValue('http://wiremock:8080')
  await tab('Operations (0)')
  await expect(page.getByRole('button', { name: 'Quick mock operation' })).toBeVisible()
  await tab('General')
  await field('Upstream type').selectOption('rest')
  await expect(field('URL')).toHaveValue('https://retail.example/api')
  await tab('Operations (1)')
  await expect(page.getByRole('button', { name: 'Edit operation getBalance' })).toBeVisible()
  await tab('Metadata')
  await expect(field('Metadata namespace')).toHaveValue('vmcp/internal')
})
