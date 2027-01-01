import { virtualSection } from './editor-section'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect, test, type Page } from './guarded-test'
import { server, upstream } from '../src/connections/fixtures'

test.use({ viewport: { width: 1280, height: 1000 } })

async function base(page: Page) {
  const writes: string[] = []
  page.on('request', (request) => {
    if (
      !new URL(request.url()).pathname.endsWith('/configuration-access') &&
      !new URL(request.url()).pathname.endsWith('/tool-catalog/metadata-requirements') &&
      ['POST', 'PUT', 'PATCH', 'DELETE'].includes(request.method())
    )
      writes.push(request.url())
  })
  await page.route(
    '**/api/v1/**',
    (route) =>
      configurationFixture(route, 'administrator') ??
      (new URL(route.request().url()).pathname.endsWith('/audit-settings')
        ? route.fulfill({ json: auditSettings })
        : route.fulfill({
            json: route.request().url().endsWith('/me')
              ? { name: 'Tester', role: 'admin' }
              : { items: [] },
          })),
  )
  return writes
}

test('first load resolves to a useful empty state with consistent mobile presentation', async ({
  page,
}) => {
  const writes = await base(page)
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route(/\/api\/v1\/upstreams(?:\?.*)?$/, async (route) => {
    await pending
    await route.fulfill({ json: { items: [] } })
  })
  await page.goto('/upstreams')
  await expect(page.getByTestId('loading-state')).toContainText('Loading server inventory…')
  await expect(page.getByText(/No upstreams yet/)).toHaveCount(0)
  await page.screenshot({
    path: test.info().outputPath('inventory-loading.png'),
    animations: 'disabled',
  })
  release()
  await expect(page.getByTestId('empty-state')).toContainText('No upstreams yet.')
  await expect(page.getByRole('button', { name: 'Create an upstream', exact: true })).toBeVisible()
  await page.screenshot({
    path: test.info().outputPath('inventory-empty.png'),
    animations: 'disabled',
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByTestId('empty-state').evaluate((el) => el.scrollIntoView({ block: 'center' }))
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({
    path: test.info().outputPath('inventory-empty-mobile.png'),
    animations: 'disabled',
  })
  expect(writes).toEqual([])
})

test('failed refresh retains server cards and explicit retry recovers without mutations', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/upstreams', 503)
  const writes = await base(page)
  let fail = false
  await page.route(/\/api\/v1\/upstreams(?:\?.*)?$/, (route) =>
    route.fulfill({
      status: fail ? 503 : 200,
      json: fail ? { detail: 'Inventory temporarily offline' } : { items: [upstream] },
    }),
  )
  await page.goto('/upstreams')
  await expect(page.getByRole('article', { name: 'Alpha', exact: true })).toBeVisible()
  fail = true
  await page.getByRole('button', { name: 'Refresh list', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Inventory temporarily offline')
  await expect(page.getByRole('article', { name: 'Alpha', exact: true })).toBeVisible()
  await page.screenshot({
    path: test.info().outputPath('inventory-retained-error.png'),
    animations: 'disabled',
  })
  fail = false
  await page.getByRole('alert').getByRole('button', { name: 'Try again', exact: true }).click()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(page.getByRole('article', { name: 'Alpha', exact: true })).toBeVisible()
  expect(writes).toEqual([])
})

test('unavailable saved details retry in place and missing identifiers have a distinct empty state', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/virtual-servers', 503)
  guard.expectHttpError('/api/v1/virtual-servers', 503)
  const writes = await base(page)
  let fail = true
  await page.route(/\/api\/v1\/virtual-servers(?:\?.*)?$/, (route) =>
    route.fulfill({
      status: fail ? 503 : 200,
      json: fail ? { detail: 'Configuration unavailable' } : { items: [server] },
    }),
  )
  await page.goto('/virtual-servers/demo/overview')
  await expect(page.getByRole('alert')).toContainText('Configuration unavailable')
  await page.getByRole('alert').getByRole('button', { name: 'Try again', exact: true }).click()
  await expect(page.getByRole('alert')).toBeVisible()
  fail = false
  await page.getByRole('alert').getByRole('button', { name: 'Try again', exact: true }).click()
  await expect(page.getByRole('region', { name: 'Server overview', exact: true })).toBeVisible()
  await page.goto('/virtual-servers/missing/overview')
  await expect(page.getByTestId('empty-state')).toContainText(
    'Virtual server “missing” was not found.',
  )
  await expect(
    page.getByRole('link', { name: 'Back to virtual servers', exact: true }),
  ).toBeVisible()
  expect(writes).toEqual([])
})

test('audit failure is not presented as no events and retry preserves query filters', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/audit-events', 503)
  const writes = await base(page)
  let fail = true
  const operations: string[] = []
  await page.route('**/api/v1/audit-events?*', (route) => {
    operations.push(new URL(route.request().url()).searchParams.get('operationId') ?? '')
    return route.fulfill({
      status: fail ? 503 : 200,
      json: fail ? { detail: 'Audit storage offline' } : { items: [] },
    })
  })
  await page.goto('/audit?operationId=op-retry')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Audit events could not be loaded')
  await expect(page.getByText('No events match.')).toHaveCount(0)
  fail = false
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.getByText('No events match.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Remove Operation ID filter' })).toBeVisible()
  expect(operations).toEqual(['op-retry', 'op-retry'])
  expect(writes).toEqual([])
})

test('retrying failed editor catalog reads preserves an unsaved draft', async ({ guard, page }) => {
  guard.expectHttpError('/api/v1/upstreams', 503)
  const writes = await base(page)
  let fail = true
  await page.route(/\/api\/v1\/virtual-servers(?:\?.*)?$/, (route) =>
    route.fulfill({ json: { items: [server] } }),
  )
  await page.route(/\/api\/v1\/upstreams(?:\?.*)?$/, (route) =>
    route.fulfill({
      status: fail ? 503 : 200,
      json: fail ? { detail: 'Catalog offline' } : { items: [upstream] },
    }),
  )
  await page.route(/\/api\/v1\/upstreams\/alpha\/tools(?:\?.*)?$/, (route) =>
    route.fulfill({ json: { items: [{ name: 'lookup' }] } }),
  )
  await page.route('**/api/v1/upstreams/alpha/catalog', (route) =>
    route.fulfill({
      json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
    }),
  )
  await page.route('**/api/v1/virtual-servers/demo', (route) => route.fulfill({ json: server }))
  await page.goto('/virtual-servers/demo/edit')
  await page.getByLabel('Name', { exact: true }).fill('Retained draft')
  await expect(page.getByRole('alert')).toContainText('Catalog offline')
  fail = false
  await page.getByRole('alert').getByRole('button', { name: 'Try again', exact: true }).click()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Retained draft')
  await virtualSection(page, 'capabilities')
  await page.getByLabel('Configure alpha/lookup').click()
  await expect(page.getByLabel('Alias for alpha/lookup', { exact: true })).toHaveValue('lookup')
  expect(writes).toEqual([])
})

test('a stalled upstream read times out and a manual retry loads the current record', async ({
  page,
  guard,
}) => {
  const writes = await base(page)
  const path = '/api/v1/upstreams/alpha'
  guard.allowAbort(path)
  await page.clock.install()
  let reads = 0
  let release!: () => void
  const delayed = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**' + path, async (route) => {
    const first = ++reads === 1
    if (first) await delayed
    await route.fulfill({ json: { ...upstream, name: first ? 'Old name' : 'Current name' } })
  })
  try {
    await page.goto('/upstreams/alpha')
    await expect.poll(() => reads).toBe(1)
    await expect(page.getByTestId('loading-state')).toBeVisible()
    await page.clock.fastForward(60_001)
    const alert = page.getByRole('alert')
    await expect(alert).toContainText('Loading timed out')
    await expect(page.getByTestId('loading-state')).toHaveCount(0)
    await alert.getByRole('button', { name: 'Retry' }).click()
    await expect(page.getByRole('button', { name: 'Edit upstream' })).toBeVisible()
    await expect(alert).toHaveCount(0)
  } finally {
    release()
  }
  await page.getByRole('button', { name: 'Edit upstream' }).click()
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Current name')
  expect(reads).toBe(2)
  expect(writes).toEqual([])
})

for (const failure of ['connectionreset', 'timedout', 'incomplete', 409, 500] as const)
  test(
    'upstream PATCH retains the draft and waits for explicit retry after ' + failure,
    async ({ page, guard }) => {
      const writes = await base(page)
      const path = '/api/v1/upstreams/alpha'
      const attempts: { body: unknown; version: string }[] = []
      await page.route('**' + path, (route) => {
        const req = route.request()
        if (req.method() === 'GET') return route.fulfill({ json: upstream })
        attempts.push({ body: req.postDataJSON(), version: req.headers()['if-match'] })
        if (attempts.length === 1) {
          if (typeof failure === 'number')
            return route.fulfill({ status: failure, json: { detail: 'Unable to save changes' } })
          if (failure === 'incomplete')
            return route.fulfill({ contentType: 'application/json', body: '{"slug":' })
          return route.abort(failure)
        }
        return route.fulfill({
          json: { ...upstream, ...req.postDataJSON(), version: upstream.version + 1 },
        })
      })
      await page.goto('/upstreams/alpha')
      const edit = page.getByRole('button', { name: 'Edit upstream' })
      await edit.click()
      const name = page.getByLabel('Name', { exact: true })
      await name.fill('Pending update')
      const save = page.getByRole('button', { name: 'Save', exact: true })
      guard.expectRequest('PATCH', path)
      if (typeof failure === 'number') guard.expectHttpError(path, failure)
      else if (failure !== 'incomplete')
        guard.expectNetworkFailure(
          'PATCH',
          path,
          failure === 'connectionreset' ? 'net::ERR_CONNECTION_RESET' : 'net::ERR_TIMED_OUT',
        )
      await save.click()
      await expect(page.getByRole('alert')).toContainText(
        typeof failure === 'number' ? 'Unable to save changes' : 'Could not confirm the save',
      )
      await expect(name).toHaveValue('Pending update')
      await expect(save).toBeEnabled()
      await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeEnabled()
      await expect(page.getByTestId('toast')).toHaveCount(0)
      expect(attempts).toHaveLength(1)
      await name.fill('Final update')
      guard.expectRequest('PATCH', path)
      await save.click()
      await expect(edit).toBeVisible()
      await expect(page.getByRole('alert')).toHaveCount(0)
      expect(attempts).toEqual(
        ['Pending update', 'Final update'].map((name) => ({ body: { name }, version: '"2"' })),
      )
      expect(writes).toHaveLength(2)
    },
  )
