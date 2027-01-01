import { chooseFile } from './file-actions'
import { upstreamSection } from './editor-section'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { withConfirmation } from './confirmation'
import { expect, test } from './guarded-test'
import { server as originalServer, upstream as originalUpstream } from '../src/connections/fixtures'

test.beforeEach(async ({ page, guard }) => {
  guard.expectHttpError('/api/v1/me', 401)
  let server = { ...originalServer }
  let upstream = { ...originalUpstream }
  await page.route('**/auth/config', (route) => route.fulfill({ json: { oidc: false } }))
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
        json: { name: 'Admin', role: 'admin' },
      })
    if (request.method() === 'PATCH' && path.includes('/virtual-servers/')) {
      expect(request.headers()['if-match']).toBe('"7"')
      server = { ...server, ...request.postDataJSON(), version: 8 }
      return route.fulfill({ json: server })
    }
    if (request.method() === 'PATCH') {
      expect(request.headers()['if-match']).toBe('"2"')
      upstream = { ...upstream, ...request.postDataJSON(), version: 3 }
      return route.fulfill({ json: upstream })
    }
    if (path.endsWith('/virtual-servers/demo')) return route.fulfill({ json: server })
    if (path.endsWith('/upstreams/alpha')) return route.fulfill({ json: upstream })
    if (path === '/api/v1/virtual-servers/' + server.slug) return route.fulfill({ json: server })
    if (path.endsWith('/virtual-servers')) return route.fulfill({ json: { items: [server] } })
    if (path === '/api/v1/upstreams/' + upstream.slug) return route.fulfill({ json: upstream })
    if (path.endsWith('/upstreams')) return route.fulfill({ json: { items: [upstream] } })
    if (path.endsWith('/catalog'))
      return route.fulfill({
        json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
      })
    return route.fulfill({ json: { items: [] } })
  })
  await page.goto('/')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
})

test('virtual server card opens read-only details; Save and Cancel return to details', async ({
  guard,
  page,
}) => {
  // Navigation unmounts permission checks that may still be in flight.
  guard.allowAbort('/api/v1/configuration-access')
  guard.expectRequest('PATCH', '/api/v1/virtual-servers/demo')
  await expect(page).toHaveURL(/connections$/)
  await page.getByRole('link', { name: 'Virtual Servers', exact: true }).click()
  await expect(page.getByRole('article', { name: 'Demo', exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Demo', exact: true }).click()
  await expect(page).toHaveURL(/virtual-servers\/demo\/overview$/)
  await expect(page.getByRole('textbox', { name: 'Name', exact: true })).toHaveCount(0)
  await page.getByRole('link', { name: 'Edit configuration', exact: true }).click()
  await expect(page).toHaveURL(/virtual-servers\/demo\/edit$/)
  await page.getByLabel('Name', { exact: true }).fill('Updated server')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Updated server', exact: true })).toBeVisible()
  await expect(page).toHaveURL(/virtual-servers\/demo\/overview$/)
  await page.getByRole('link', { name: 'Edit configuration', exact: true }).click()
  await page.getByLabel('Name', { exact: true }).fill('Discarded')
  await withConfirmation(page, true, () =>
    page.getByRole('button', { name: 'Cancel', exact: true }).click(),
  )
  await expect(page.getByRole('heading', { name: 'Updated server', exact: true })).toBeVisible()
})

test('upstream opens read-only; Cancel restores saved state and Save exits edit mode', async ({
  guard,
  page,
}) => {
  guard.expectRequest('PATCH', '/api/v1/upstreams/alpha')
  await page.getByRole('link', { name: 'Upstreams', exact: true }).click()
  await page.getByRole('link', { name: 'Alpha', exact: true }).click()
  await expect(page).toHaveURL(/upstreams\/alpha$/)
  await expect(page.getByLabel('Name', { exact: true })).toBeDisabled()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: 'Edit upstream' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Discarded')
  await withConfirmation(page, true, () =>
    page.getByRole('button', { name: 'Cancel', exact: true }).click(),
  )
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Alpha')
  await expect(page.getByLabel('Name', { exact: true })).toBeDisabled()
  await page.getByRole('button', { name: 'Edit upstream' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Updated upstream')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Updated upstream', exact: true })).toBeVisible()
  await expect(page.getByLabel('Name', { exact: true })).toBeDisabled()
})

test('legacy inspection URLs open dedicated read-only details', async ({ guard, page }) => {
  guard.expectHttpError('/api/v1/me', 401)
  await page.goto('/upstreams?inspect=alpha')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await expect(page).toHaveURL(/upstreams\/alpha$/)
  await expect(page.getByLabel('Name', { exact: true })).toBeDisabled()
})

test('upstream detail panels remain responsive and discovery reads never trigger connection tests', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/upstreams/alpha/connection-test')
  let storedTests = 0
  await page.route('**/api/v1/upstreams/alpha/tools*', (route) =>
    route.fulfill({ json: { items: [{ name: 'lookup', description: 'Look up a record' }] } }),
  )
  await page.route('**/api/v1/upstreams/alpha/catalog', (route) =>
    route.fulfill({
      json: {
        resources: [{ uri: 'doc://team', description: 'Team docs' }],
        resourceTemplates: [],
        prompts: [{ name: 'review' }],
        capabilities: {},
      },
    }),
  )
  await page.route('**/api/v1/upstreams/alpha/connection-test', (route) => {
    storedTests++
    return route.fulfill({ json: { ok: true, toolCount: 1 } })
  })
  await page.getByRole('link', { name: 'Upstreams', exact: true }).click()
  await page.getByRole('link', { name: 'Alpha', exact: true }).click()
  await expect(page.getByRole('region', { name: 'Connection settings' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Connection verification' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Recorded node health' })).toBeVisible()
  const spacing = await page.getByText('Recorded health', { exact: true }).evaluate((label) => {
    const grid = label.closest('.grid')!
    const tabs = document.querySelector('nav[aria-label="Upstream views"]')!
    const bounds = grid.getBoundingClientRect()
    return [
      bounds.top - tabs.getBoundingClientRect().bottom,
      grid.nextElementSibling!.getBoundingClientRect().top - bounds.bottom,
    ]
  })
  expect(spacing[0]).toBeGreaterThan(0)
  expect(spacing[1]).toBeCloseTo(spacing[0], 0)
  await page
    .getByRole('navigation', { name: 'Upstream views' })
    .getByRole('link', { name: 'Tools', exact: true })
    .click()
  await expect(
    page
      .getByRole('table', { name: 'Stored upstream capabilities' })
      .getByText('doc://team', { exact: true }),
  ).toBeVisible()
  await page
    .getByRole('navigation', { name: 'Upstream views' })
    .getByRole('link', { name: 'Configuration' })
    .click()
  expect(storedTests).toBe(0)
  await page.getByRole('heading', { name: 'Alpha', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('upstream-overview.png'),
    fullPage: false,
    animations: 'disabled',
  })
  await page.getByRole('button', { name: 'Test stored credentials' }).click()
  await expect(page.getByText(/Saved settings · Connected · 1 tool$/)).toBeVisible()
  expect(storedTests).toBe(1)
  await expect(page.getByText('Connection test passed')).toHaveCount(0)
  await page
    .getByRole('navigation', { name: 'Upstream views' })
    .getByRole('link', { name: 'Tools', exact: true })
    .click()
  await page.getByRole('radio', { name: 'Resources (1)', exact: true }).click()
  const table = page.getByRole('table', { name: 'Stored upstream capabilities' })
  await expect(table.getByText('lookup', { exact: true })).toHaveCount(0)
  await expect(table.getByText('doc://team', { exact: true })).toBeVisible()
  await page
    .getByRole('heading', { name: 'Discovered capabilities', exact: true })
    .scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('upstream-discovery.png'),
    fullPage: false,
    animations: 'disabled',
  })
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
    true,
  )
  await page.getByRole('heading', { name: 'Alpha', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('upstream-mobile.png'),
    fullPage: false,
    animations: 'disabled',
  })
  await page.getByRole('button', { name: 'Edit upstream' }).click()
  await expect(page.getByLabel('Upstream editor section')).toHaveValue('tools')
  await upstreamSection(page, 'general')
  await page.getByLabel('Name', { exact: true }).fill('Draft upstream')
  await upstreamSection(page, 'security')
  await page.getByText('TLS (custom CA, server name, mTLS)', { exact: true }).click()
  await expect(page.getByLabel('Upload CA PEM')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
    true,
  )
  await page.screenshot({
    path: test.info().outputPath('upstream-edit-mobile.png'),
    fullPage: false,
    animations: 'disabled',
  })
  await withConfirmation(page, true, () =>
    page.getByRole('button', { name: 'Cancel', exact: true }).click(),
  )
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Alpha')
})

test('capability descriptions can be inspected without editing the virtual server', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  const text = 'Original description\n  source detail\n' + 'Long source text\n'.repeat(120)
  const server = {
    ...originalServer,
    tools: [
      {
        ...originalServer.tools[0],
        description: 'Override\n  agent instruction',
        upstreamDescription: text,
        descriptionDrift: true,
      },
    ],
  }
  await page.route('**/api/v1/virtual-servers*', (route) =>
    route.fulfill({ json: { items: [server] } }),
  )
  await page.goto('/virtual-servers/demo/capabilities')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByRole('button', { name: 'Inspect description for alpha/lookup' }).click()
  const dialog = page.getByRole('dialog', { name: 'Capability description' })
  await expect(dialog.getByRole('region', { name: 'Agent description' })).toContainText('Override')
  await expect(dialog.getByRole('textbox')).toHaveCount(0)
  await expect(dialog.getByRole('button', { name: 'Apply to draft' })).toHaveCount(0)
  await dialog.getByRole('button', { name: 'Upstream', exact: true }).click()
  await expect(dialog.getByRole('region', { name: 'Upstream description' })).toContainText(
    'source detail',
  )
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(dialog.getByRole('button', { name: 'Close', exact: true }).last()).toBeInViewport()
  expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
  await dialog.getByRole('button', { name: 'Close', exact: true }).last().click()
  await expect(dialog).not.toBeVisible()
})

test('saved capabilities search and filter the full catalog before paging', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  const tools = Array.from({ length: 105 }, (_, i) => ({
    ...originalServer.tools[0],
    tool: 'lookup_' + i,
    alias: 'customer_' + i,
    exposedName: 'customer_' + i,
    upstream: i % 2 ? 'billing' : 'alpha',
    orphaned: false,
    approvalStatus: i === 103 ? 'pending' : 'approved',
    upstreamDescription: 'Account record ' + i,
  }))
  const server = { ...originalServer, tools, catalog: [] }
  await page.route('**/api/v1/virtual-servers*', (r) => r.fulfill({ json: { items: [server] } }))
  await page.route('**/api/v1/virtual-servers/demo', (r) => r.fulfill({ json: server }))
  await page.goto('/virtual-servers/demo/capabilities')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page
    .getByRole('navigation', { name: 'capabilities pages' })
    .getByRole('button', { name: 'Next', exact: true })
    .click()
  await expect(page.getByText('customer_20', { exact: true })).toBeVisible()
  await page.getByLabel('Capability upstream').selectOption('billing')
  await page.getByLabel('Capability status or policy').selectOption('approval')
  await page.getByLabel('Search capabilities').fill('record 103')
  await expect(page.getByText('customer_103', { exact: true })).toBeVisible()
  await expect(page.getByText('Pending owner approval')).toBeVisible()
  await page.setViewportSize({ width: 390, height: 900 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('pending badge opens a scoped, paged queue with reject-only controls', async ({ page }) => {
  const queries: URLSearchParams[] = []
  await page.route('**/api/v1/tool-grants?*', (route) => {
    const q = new URL(route.request().url()).searchParams
    if (q.has('summary')) return route.fulfill({ json: { pending: { alpha: 51 } } })
    queries.push(q)
    return route.fulfill({
      json: {
        items: [
          {
            virtualServer: 'chat',
            upstream: 'alpha',
            tool: q.get('offset') === '50' ? 'last_tool' : 'first_tool',
            status: 'pending',
            reason: 'Review',
            version: 1,
          },
        ],
        counts: { pending: 51 },
        total: 51,
        decisions: { alpha: { rejected: true } },
      },
    })
  })
  await page.getByRole('link', { name: 'Upstreams', exact: true }).click()
  await page.getByRole('link', { name: '51 pending requests' }).click()
  await expect(page.getByText('first_tool', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: /Approve selected/ })).toHaveCount(0)
  await page.getByRole('button', { name: 'Next', exact: true }).click()
  await expect(page.getByText('last_tool', { exact: true })).toBeVisible()
  expect(Object.fromEntries(queries.at(-1)!)).toMatchObject({
    upstream: 'alpha',
    limit: '50',
    offset: '50',
    status: 'pending',
  })
  await page.getByRole('button', { name: 'Review request' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0)
  await dialog.getByRole('button', { name: 'Reject', exact: true }).click()
  await expect(dialog).toContainText('Enter a decision reason')
})

test('cached tool details browse the filtered list and copy the exact schema', async ({
  page,
  context,
}) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  let reads = 0
  const schema = {
    type: 'object',
    required: ['id'],
    properties: {
      id: { type: 'integer', minimum: 1 },
      options: { type: 'array', items: { type: 'string', enum: ['A', 'B'] } },
    },
  }
  await page.route('**/api/v1/upstreams/alpha/tools*', (route) => {
    reads++
    return route.fulfill({
      json: {
        items: [
          {
            name: 'find_order',
            description: 'Full description\nSecond line',
            inputSchema: schema,
            outputSchema: { type: 'object', properties: { total: { type: 'number' } } },
          },
          { name: 'ignored' },
          { name: 'list_orders', inputSchema: {} },
        ],
      },
    })
  })
  await page.getByRole('link', { name: 'Upstreams', exact: true }).click()
  await page.getByRole('link', { name: 'Alpha', exact: true }).click()
  await page
    .getByRole('navigation', { name: 'Upstream views' })
    .getByRole('link', { name: 'Tools', exact: true })
    .click()
  await page.getByLabel('Search discovered capabilities').fill('order')
  const link = page.getByRole('button', { name: 'find_order', exact: true })
  await link.click()
  const modal = page.getByRole('dialog')
  await expect(modal).toContainText('Second line')
  const initial = reads
  await modal.getByRole('tab', { name: 'Overview' }).press('ArrowRight')
  await expect(modal).toContainText('Required')
  await modal.getByText('Schema JSON', { exact: true }).click()
  await modal.getByRole('button', { name: 'Copy schema JSON' }).click()
  await expect(modal.getByText('Copied', { exact: true })).toBeVisible()
  expect(JSON.parse(await page.evaluate(() => navigator.clipboard.readText()))).toEqual(schema)
  await modal.getByRole('tab', { name: 'Output schema' }).click()
  await expect(modal.getByText('total', { exact: true })).toBeVisible()
  await modal.getByRole('button', { name: 'Next', exact: true }).click()
  await expect(modal).toContainText('No output schema provided')
  await expect(modal).toContainText('2 / 2')
  await page.setViewportSize({ width: 375, height: 800 })
  expect(await modal.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true)
  await page.keyboard.press('Escape')
  await expect(link).toBeFocused()
  expect(reads).toBe(initial)
})

test('selected tool schemas are lazy, filtered and never mixed across aliases', async ({
  page,
}) => {
  const first = originalServer.tools[0]
  const saved = {
    ...originalServer,
    tools: [
      first,
      {
        ...first,
        tool: 'other',
        exposedName: 'lookup_two',
        alias: 'lookup_two',
        approvalStatus: 'pending',
      },
    ],
  }
  await page.route('**/api/v1/virtual-servers/demo', (r) => r.fulfill({ json: saved }))
  await page.route('**/api/v1/virtual-servers*', (r) => r.fulfill({ json: { items: [saved] } }))
  let calls = 0
  await page.route('**/api/v1/virtual-servers/demo/tools/*', (r) => {
    calls++
    const stale = r.request().url().endsWith('lookup_two')
    return r.fulfill({
      json: {
        version: saved.version,
        upstream: 'alpha',
        original: stale ? 'reassigned' : 'lookup',
        missing: false,
        inputSchema: { type: 'object', properties: { customerId: { type: 'string' } } },
      },
    })
  })
  await page.getByRole('link', { name: 'Virtual Servers', exact: true }).click()
  await page.getByRole('link', { name: 'Demo', exact: true }).click()
  await page.getByRole('link', { name: 'Capabilities', exact: true }).click()
  const open = page.getByRole('button', { name: 'Details lookup', exact: true })
  await expect(open).toBeVisible()
  expect(calls).toBe(0)
  await open.click()
  const modal = page.getByRole('dialog')
  await modal.getByRole('tab', { name: 'Input schema' }).click()
  await expect(modal).toContainText('customerId')
  await modal.getByRole('button', { name: 'Next', exact: true }).click()
  await expect(modal).toContainText('Selection changed')
  await expect(modal).not.toContainText('customerId')
  await expect(modal.getByRole('tab', { name: 'Input schema' })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await page.keyboard.press('Escape')
  await expect(open).toBeFocused()
  expect(calls).toBe(2)
})

test('TLS file pickers update independent draft fields and Cancel discards both', async ({
  page,
}) => {
  await page.getByRole('link', { name: 'Upstreams', exact: true }).click()
  await page.getByRole('link', { name: 'Alpha', exact: true }).click()
  const open = async () => {
    await page.getByRole('button', { name: 'Edit upstream' }).click()
    await upstreamSection(page, 'security')
    const summary = page.locator('summary').filter({ hasText: 'TLS (custom CA' })
    if (!(await page.getByLabel('Upload CA PEM').isVisible())) await summary.click()
  }
  await open()
  const ca = page.getByRole('textbox', { name: /CA certificate/ })
  const client = page.getByRole('textbox', { name: 'Client certificate', exact: true })
  const pem = {
    name: 'ca.pem',
    mimeType: 'application/x-pem-file',
    buffer: Buffer.from('fixture CA'),
  }
  const picker = page.getByLabel('Upload CA PEM')
  await chooseFile(picker, pem)
  await expect(ca).toHaveValue('fixture CA')
  await expect(client).toHaveValue('')
  await ca.fill('manual')
  await chooseFile(picker, null)
  await expect(ca).toHaveValue('manual')
  await chooseFile(picker, pem)
  await expect(ca).toHaveValue('fixture CA')
  await chooseFile(page.getByLabel('Upload client certificate'), {
    ...pem,
    name: 'client.pem',
    buffer: Buffer.from('fixture client'),
  })
  await expect(client).toHaveValue('fixture client')
  await expect(ca).toHaveValue('fixture CA')
  await withConfirmation(page, true, () =>
    page.getByRole('button', { name: 'Cancel', exact: true }).click(),
  )
  await open()
  await expect(ca).toHaveValue('')
  await expect(client).toHaveValue('')
})
