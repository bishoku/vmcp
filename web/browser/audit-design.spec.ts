import { configurationFixture } from './configuration-fixtures'
import { auditSettings, auditMetadataCapabilities } from './audit-fixtures'
import { expect, test, type Page } from './guarded-test'

const base = {
  capabilities: auditMetadataCapabilities,
  eventId: 'event-1',
  operationId: 'operation-123',
  requestId: 'request-123',
  traceId: 'trace-123',
  schemaVersion: 1,
  actorType: 'agent_key',
  actorId: 'team-key',
  agentKey: 'team-key',
  subject: 'team',
  issuer: 'https://idp.example',
  action: 'tools/call',
  target: 'lookup',
  configRevision: 7,
  id: 5,
  time: '2026-10-15T10:00:00Z',
  virtualServer: 'demo',
  method: 'tools/call',
  tool: 'lookup',
  upstream: 'alpha',
  status: 'started',
  stage: 'admission',
  durationMs: 0,
  redactions: 0,
}
const outcome = {
  ...base,
  eventId: 'event-2',
  id: 6,
  stage: 'outcome',
  status: 'error',
  reason: 'Upstream timeout',
  durationMs: 250,
  redactions: 2,
}
const pending = {
  ...base,
  eventId: 'event-3',
  id: 4,
  operationId: 'operation-pending',
  requestId: 'request-pending',
  tool: 'search',
}
const mutation = {
  ...base,
  eventId: 'event-4',
  id: 3,
  operationId: null,
  requestId: null,
  traceId: 'mutation-trace',
  stage: 'mutation',
  status: 'ok',
  actorType: 'admin_token',
  actorId: 'admin-console',
  agentKey: null,
  subject: null,
  virtualServer: '',
  tool: null,
  action: 'upstream.update',
  method: '',
  target: 'upstream/alpha',
  durationMs: 0,
}

for (const width of [390, 1440])
  test(`tool and upstream calls share one operation at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    const events = [
      {
        ...outcome,
        id: 4,
        eventId: 'child-out',
        operationId: 'upstream-op',
        parentOperationId: 'operation-123',
        boundary: 'upstream',
        status: 'ok',
        reason: null,
        durationMs: 10,
      },
      {
        ...base,
        id: 3,
        eventId: 'child-in',
        operationId: 'upstream-op',
        parentOperationId: 'operation-123',
        boundary: 'upstream',
      },
      { ...outcome, id: 2, eventId: 'parent-out', boundary: 'virtual' },
      { ...base, id: 1, eventId: 'parent-in', boundary: 'virtual' },
    ]
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
    await page.route('**/api/v1/**', (route) => {
      const capability = configurationFixture(route, 'reader')
      if (capability) return capability

      const path = new URL(route.request().url()).pathname
      if (path.endsWith('/me')) return route.fulfill({ json: { name: 'Reviewer', role: 'viewer' } })
      return route.fulfill({
        json: {
          capabilities: { canFilterIdentities: true },
          items: path.endsWith('/audit-events') ? events : [],
        },
      })
    })
    await page.goto('/audit')
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    const details = page.getByRole('button', { name: 'Details', exact: true })
    await expect(details).toHaveCount(1)
    await expect(page.getByText('4 records', { exact: true })).toBeVisible()
    await expect(page.getByText('250 ms', { exact: true })).toBeVisible()
    await expect(page.getByText('Upstream timeout', { exact: true })).toBeVisible()
    await details.click()
    const drawer = page.getByRole('dialog', { name: 'Audit details' })
    await drawer.getByText('Technical context & raw events · 4', { exact: true }).click()
    await expect(drawer.getByRole('link', { name: 'Open operation' })).toHaveAttribute(
      'href',
      '/audit?operationId=operation-123',
    )
    await expect(drawer.locator('pre')).toHaveCount(4)
    await expect(drawer.getByText('Parent operation ID', { exact: true })).toHaveCount(2)
    await drawer.getByRole('link', { name: 'Open operation' }).click()
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(details).toHaveCount(1)
    await page.getByRole('radio', { name: 'Raw events', exact: true }).click()
    await expect(details).toHaveCount(4)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  })
async function login(page: Page) {
  await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (route) => {
    const capability = configurationFixture(route, 'reader')
    if (capability) return capability

    if (new URL(route.request().url()).pathname.endsWith('/audit-settings'))
      return route.fulfill({ json: auditSettings })

    const url = new URL(route.request().url())
    if (url.pathname.endsWith('/me'))
      return route.fulfill({
        status: route.request().headers().authorization ? 200 : 401,
        json: { name: 'Reviewer', role: 'viewer' },
      })
    if (url.pathname.endsWith('/audit-events')) {
      if (url.searchParams.get('operationId'))
        return route.fulfill({
          json: { capabilities: { canFilterIdentities: true }, items: [outcome, base] },
        })
      if (url.searchParams.get('cursor') === '100.50')
        return route.fulfill({
          json: { capabilities: { canFilterIdentities: true }, items: [pending, mutation] },
        })
      return route.fulfill({
        json: {
          capabilities: { canFilterIdentities: true },
          items: [outcome, base, pending],
          nextCursor: '100.50',
        },
      })
    }
    return route.fulfill({ json: { capabilities: { canFilterIdentities: true }, items: [] } })
  })
  await page.goto('/audit?virtualServer=demo&subject=team')
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByRole('button', { name: 'Show filters', exact: true }).click()
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Details', exact: true })).toHaveCount(2)
}

test('audit filters list and drawer share responsive panels and operation links preserve sign-in', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await login(page)
  await expect(page.getByText('outcome not loaded', { exact: true })).toBeVisible()
  await page.getByRole('heading', { name: 'Audit Log', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('audit-filters.png'),
    animations: 'disabled',
  })
  await page.getByRole('button', { name: 'Hide filters', exact: true }).click()
  await page.getByRole('heading', { name: 'Audit Log', exact: true }).scrollIntoViewIfNeeded()
  await page
    .getByRole('region', { name: 'Audit events', exact: true })
    .evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await page.screenshot({
    path: test.info().outputPath('audit-events.png'),
    animations: 'disabled',
  })
  const details = page.getByRole('button', { name: 'Details', exact: true }).first()
  await details.focus()
  await page.keyboard.press('Enter')
  const drawer = page.getByRole('dialog', { name: 'Audit details', exact: true })
  await drawer.getByText('Technical context & raw events · 2', { exact: true }).click()
  await expect(drawer.getByRole('region', { name: 'Event context' })).toBeVisible()
  await expect(drawer.getByRole('button', { name: 'Copy operation ID' })).toBeVisible()
  await expect(drawer.locator('pre')).toHaveCount(2)
  await drawer.getByText('Raw stored metadata', { exact: true }).first().click()
  await expect(drawer.locator('pre').first()).toBeVisible()
  expect(JSON.parse(await drawer.locator('pre').first().innerText()).status).toBe('error')
  await drawer.getByRole('heading', { name: 'Audit details', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('audit-detail.png'),
    animations: 'disabled',
  })
  await page.setViewportSize({ width: 390, height: 844 })
  expect(
    await drawer
      .locator('section')
      .first()
      .evaluate((el) => el.scrollWidth <= el.clientWidth),
  ).toBe(true)
  await drawer.getByRole('heading', { name: 'Audit details', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({
    path: test.info().outputPath('audit-detail-mobile.png'),
    animations: 'disabled',
  })
  await drawer.getByRole('link', { name: 'Open operation', exact: true }).click()
  await expect(page).toHaveURL(/audit\?operationId=operation-123$/)
  await page.getByRole('button', { name: 'Show filters', exact: true }).click()
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.getByLabel('Operation ID', { exact: true })).toHaveValue('operation-123')
  await expect(page.getByLabel('Admin token')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Details', exact: true })).toHaveCount(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('pagination replaces records and raw mode preserves all stages', async ({ guard, page }) => {
  guard.expectHttpError('/api/v1/me', 401)
  await login(page)
  await page.getByRole('button', { name: 'Next', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Details', exact: true })).toHaveCount(2)
  await page.getByRole('radio', { name: 'Raw events', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Details', exact: true })).toHaveCount(3)
  await page.getByRole('radio', { name: 'Operations', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Details', exact: true })).toHaveCount(2)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole('heading', { name: 'Stored activity', exact: true }).scrollIntoViewIfNeeded()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({
    path: test.info().outputPath('audit-list-mobile.png'),
    animations: 'disabled',
  })
})

test('correlation filters copy exact query state and clear without losing the view mode', async ({
  guard,
  page,
  context,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await login(page)
  await page.getByRole('button', { name: 'Correlation filters', exact: true }).click()
  await page.getByLabel('Request ID', { exact: true }).fill('request-123')
  await page.getByLabel('Stage', { exact: true }).selectOption('outcome')
  await page.getByLabel('From', { exact: true }).fill('2026-10-15T09:30')
  await page.getByLabel('To', { exact: true }).fill('2026-10-15T10:00')
  await page.getByRole('button', { name: 'Copy audit filter link', exact: true }).click()
  const link = new URL(await page.evaluate(() => navigator.clipboard.readText()))
  expect(link.searchParams.get('requestId')).toBe('request-123')
  expect(link.searchParams.get('stage')).toBe('outcome')
  expect(link.searchParams.get('subject')).toBe('team')
  const from = await page.evaluate(() => new Date('2026-10-15T09:30').toISOString())
  expect(link.searchParams.get('from')).toBe(from)
  await page.getByRole('button', { name: 'Remove Subject filter', exact: true }).click()
  await expect(page.getByLabel('Subject', { exact: true })).toHaveValue('')
  await page.getByRole('radio', { name: 'Raw events', exact: true }).click()
  await page.getByRole('button', { name: 'Hide filters', exact: true }).click()
  await expect(
    page.getByRole('button', { name: 'Remove Request ID filter', exact: true }),
  ).toBeVisible()
  await page.getByRole('button', { name: 'Show filters', exact: true }).click()
  await expect(page.getByLabel('Request ID', { exact: true })).toHaveValue('request-123')
  await page.getByRole('button', { name: 'Clear all filters', exact: true }).click()
  await expect(page.getByLabel('Request ID', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('Stage', { exact: true })).toHaveValue('')
  await expect(page.getByRole('radio', { name: 'Raw events', exact: true })).toBeChecked()
})

for (const role of ['admin', 'viewer'])
  test(`audit modal keeps payloads scoped to selected step for ${role}`, async ({ page }) => {
    const fetched: string[] = []
    const events = [
      {
        ...outcome,
        id: 4,
        eventId: 'child-out',
        operationId: 'child',
        parentOperationId: 'operation-123',
        boundary: 'upstream',
        direction: 'response',
        upstream: 'orders-rest',
        payloadState: 'stored',
      },
      {
        ...base,
        id: 3,
        eventId: 'child-in',
        operationId: 'child',
        parentOperationId: 'operation-123',
        boundary: 'upstream',
        direction: 'request',
        upstream: 'orders-rest',
        payloadState: 'stored',
      },
      {
        ...outcome,
        id: 2,
        eventId: 'root-out',
        boundary: 'virtual',
        direction: 'response',
        payloadState: 'stored',
      },
      {
        ...base,
        id: 1,
        eventId: 'root-in',
        boundary: 'virtual',
        direction: 'request',
        payloadState: 'redacted',
      },
    ]
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
    await page.route('**/api/v1/**', (route) => {
      const capability = configurationFixture(route, 'reader')
      if (capability) return capability

      const path = new URL(route.request().url()).pathname
      if (path.endsWith('/me')) return route.fulfill({ json: { name: 'Tester', role } })
      if (path.endsWith('/payload')) {
        fetched.push(path)
        return route.fulfill({
          json: path.includes('child-out')
            ? { state: 'expired' }
            : {
                state: 'redacted',
                content: { source: path, order: { items: [{ productId: 'SKU-1', quantity: 2 }] } },
              },
        })
      }
      return route.fulfill({
        json: {
          capabilities: { canFilterIdentities: true },
          items: path.endsWith('/audit-events')
            ? events.map((e) => ({
                ...e,
                capabilities: {
                  ...auditMetadataCapabilities,
                  canReadPayload: role === 'admin',
                  canReadRequestPayload: role === 'admin' && e.direction === 'request',
                  canReadResponsePayload: role === 'admin' && e.direction === 'response',
                },
              }))
            : [],
        },
      })
    })
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/audit')
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    await page.getByRole('button', { name: 'Details', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Audit details' })
    const frame = dialog.locator('.audit-modal-frame')
    expect((await frame.boundingBox())!.width).toBeGreaterThan(1200)
    const request = dialog.getByRole('region', { name: 'Request payload', exact: true })
    const response = dialog.getByRole('region', { name: 'Response payload', exact: true })
    expect(fetched).toHaveLength(0)
    if (role === 'admin') {
      await request.getByRole('button', { name: 'Load audit payload' }).click()
      await expect(request.locator('pre')).toContainText('root-in')
    }
    await dialog
      .getByRole('region', { name: 'Operation flow' })
      .getByRole('button', { name: /orders-rest/ })
      .click()
    await expect(request.locator('pre')).toHaveCount(0)
    if (role === 'admin') {
      await request.getByRole('button', { name: 'Load audit payload' }).click()
      await expect(request.locator('pre')).toContainText('child-in')
      await response.getByRole('button', { name: 'Load audit payload' }).click()
      await expect(response.getByRole('status')).toHaveText('expired')
      await expect(response.locator('pre')).toHaveCount(0)
      expect(fetched).toHaveLength(3)
    } else {
      await expect(dialog.getByRole('button', { name: 'Load audit payload' })).toHaveCount(0)
      expect(fetched).toHaveLength(0)
    }
    await page.screenshot({ path: test.info().outputPath('audit-flow-desktop.png') })
    await page.setViewportSize({ width: 390, height: 844 })
    expect((await frame.boundingBox())!.width).toBe(390)
    expect(await frame.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await page.screenshot({ path: test.info().outputPath('audit-flow-mobile.png') })
    await page.keyboard.press('Escape')
    await expect(dialog).not.toBeVisible()
    await expect(page.getByRole('button', { name: 'Details', exact: true })).toBeFocused()
  })

test('shared operation links reopen authorized details and JSON contains only visible metadata', async ({
  guard,
  page,
  context,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectHttpError('/api/v1/me', 401)
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await login(page)
  await page.getByRole('button', { name: 'Details', exact: true }).first().click()
  await page.getByRole('button', { name: 'Copy audit JSON' }).click()
  await expect
    .poll(
      async () =>
        JSON.parse(await page.evaluate(() => navigator.clipboard.readText()))[0].operationId,
    )
    .toBe('operation-123')
  await page.getByRole('button', { name: 'Copy audit detail link' }).click()
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toContain('detailOperation=operation-123')
  const link = await page.evaluate(() => navigator.clipboard.readText())
  await page.goto(link)
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Audit details' })).toBeVisible()
  await expect(page.getByRole('dialog')).toContainText('lookup')
})

test('audit cursors keep the query fixed and navigation fits desktop and mobile', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await login(page)
  const nav = page.getByRole('navigation', { name: 'Audit pagination' })
  const previous = nav.getByRole('button', { name: 'Previous' })
  const next = nav.getByRole('button', { name: 'Next' })
  await expect(previous).toBeDisabled()
  await expect(nav.getByText('Page 1', { exact: true })).toBeVisible()
  const read = () => page.waitForRequest((r) => new URL(r.url()).pathname.endsWith('/audit-events'))
  const forward = read()
  await next.click()
  const query = new URL((await forward).url()).searchParams
  expect(query.get('cursor')).toBe('100.50')
  expect(query.has('page')).toBe(false)
  expect(query.get('groupBy')).toBe('operation')
  await expect(nav.getByText('Page 2', { exact: true })).toBeVisible()
  await expect(next).toBeDisabled()
  const back = read()
  await previous.click()
  query.delete('cursor')
  expect(Object.fromEntries(new URL((await back).url()).searchParams)).toEqual(
    Object.fromEntries(query),
  )
  await expect(previous).toBeDisabled()
  await expect(next).toBeEnabled()
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    const controls = [previous, nav.getByText('Page 1', { exact: true }), next]
    const centers = await Promise.all(
      controls.map((el) =>
        el.evaluate((node) => {
          const r = node.getBoundingClientRect()
          return r.top + r.height / 2
        }),
      ),
    )
    expect(Math.max(...centers) - Math.min(...centers)).toBeLessThan(2)
    expect(await nav.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await nav.screenshot({ path: test.info().outputPath('pagination-' + width + '.png') })
  }
})

test('empty conversations explain the view and keep the search when opening operations', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await login(page)
  await page.route('**/api/v1/audit-events?*', (r) => r.fulfill({ json: { items: [], total: 0 } }))
  await page.getByRole('radio', { name: 'Conversations', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'No conversations found' })).toBeVisible()
  await expect(page.getByRole('navigation', { name: 'Audit pagination' })).toHaveCount(0)
  await page
    .getByRole('region', { name: 'Stored activity' })
    .screenshot({ path: test.info().outputPath('empty-conversations.png') })
  const read = page.waitForRequest(
    (r) => new URL(r.url()).searchParams.get('groupBy') === 'operation',
  )
  await page.getByRole('button', { name: 'View operations' }).click()
  const params = new URL((await read).url()).searchParams
  expect(params.get('virtualServer')).toBe('demo')
  expect(params.get('subject')).toBe('team')
  await expect(page.getByRole('radio', { name: 'Operations', exact: true })).toBeChecked()
})
