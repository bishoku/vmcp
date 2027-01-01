import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect, test, type Page } from './guarded-test'
import { server, upstream } from '../src/connections/fixtures'

test.use({ viewport: { width: 1280, height: 1000 } })
async function setup(page: Page, initial = upstream) {
  const writes: string[] = []
  await page.route('**/api/v1/**', (route) => {
    const capability = configurationFixture(route, 'administrator')
    if (capability) return capability

    if (new URL(route.request().url()).pathname.endsWith('/audit-settings'))
      return route.fulfill({ json: auditSettings })

    const request = route.request(),
      path = new URL(request.url()).pathname
    if (path.endsWith('/me')) return route.fulfill({ json: { name: 'Tester', role: 'admin' } })
    if (['POST', 'PATCH', 'PUT', 'DELETE'].includes(request.method())) {
      writes.push(path)
      return route.fulfill({
        status: 422,
        json: {
          detail: 'Validation failed',
          code: 'validation_failed',
          errors: path.includes('agent-keys')
            ? [{ field: '/ipAllowlist/0', message: 'Enter a valid IP address or CIDR.' }]
            : [{ field: '/url', message: 'This endpoint is not permitted by network policy.' }],
        },
      })
    }
    if (path.endsWith('/info'))
      return route.fulfill({ json: { version: 'dev-test', configRevision: 1 } })
    if (path === '/api/v1/upstreams/' + initial.slug) return route.fulfill({ json: initial })
    if (path.endsWith('/upstreams')) return route.fulfill({ json: { items: [initial] } })
    if (path.endsWith('/virtual-servers'))
      return route.fulfill({
        json: {
          items: Array.from({ length: 60 }, (_, i) => ({
            ...server,
            slug: `workspace-${i}`,
            name: `Workspace ${i}`,
          })),
        },
      })
    if (path.endsWith('/tools'))
      return route.fulfill({
        json: {
          items: Array.from({ length: 120 }, (_, i) => ({
            name: `tool-${i}`,
            description: `Tool definition ${i}`,
          })),
        },
      })
    if (path.endsWith('/catalog'))
      return route.fulfill({
        json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
      })
    return route.fulfill({ json: { items: [] } })
  })
  return writes
}
async function expectPageScrollOnly(page: Page, allowPicker = false) {
  expect(
    await page.evaluate(() => ({
      top: window.scrollY,
      height: document.documentElement.scrollHeight,
      viewport: innerHeight,
    })),
  ).toEqual({
    top: 0,
    height: await page.evaluate(() => innerHeight),
    viewport: await page.evaluate(() => innerHeight),
  })
  const nested = await page.locator('#main-content').evaluate(
    (root, allow) =>
      Array.from(root.querySelectorAll<HTMLElement>('*'))
        .filter(
          (el) =>
            ['auto', 'scroll'].includes(getComputedStyle(el).overflowY) &&
            el.scrollHeight > el.clientHeight + 2 &&
            el.tagName !== 'TEXTAREA' &&
            !(allow && el.getAttribute('aria-label') === 'Catalog results'),
        )
        .map((el) => el.tagName),
    allowPicker,
  )
  expect(nested).toEqual([])
}

test('upstream local and server validation focus fields, keep drafts and never claim success', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/upstreams')
  guard.expectHttpError('/api/v1/upstreams', 422)
  const writes = await setup(page)
  await page.goto('/upstreams/new')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByLabel('Slug', { exact: true })).toBeFocused()
  await expect(page.getByLabel('Slug', { exact: true })).toHaveAttribute('aria-required', 'true')
  await expect(page.getByLabel('URL', { exact: true })).toHaveAttribute('aria-invalid', 'true')
  expect(writes).toHaveLength(0)
  await page.getByLabel('Slug', { exact: true }).fill('research')
  await page.getByLabel('Name', { exact: true }).fill('Research workspace')
  await page.getByLabel('URL', { exact: true }).fill('file:///tmp/mcp')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByLabel('URL', { exact: true })).toBeFocused()
  expect(writes).toHaveLength(0)
  await page.getByLabel('URL', { exact: true }).fill('https://restricted.example/mcp')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('network policy')
  await expect(page.getByLabel('URL', { exact: true })).toBeFocused()
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Research workspace')
  await expect(page.getByTestId('toast')).toHaveCount(0)
  expect(writes).toHaveLength(1)
  await page.getByRole('tab', { name: 'Metadata' }).click()
  await expect(page.getByLabel('URL', { exact: true })).toBeHidden()
  await page
    .getByRole('button', { name: 'URL: This endpoint is not permitted by network policy.' })
    .click()
  await expect(page.getByLabel('URL', { exact: true })).toBeFocused()
  await page.locator('#main-content').evaluate((el) => (el.scrollTop = 0))
  await page.screenshot({
    path: test.info().outputPath('form-validation-upstream.png'),
    animations: 'disabled',
  })
  await expectPageScrollOnly(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page
    .getByRole('button', { name: 'URL: This endpoint is not permitted by network policy.' })
    .click()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({
    path: test.info().outputPath('form-validation-mobile.png'),
    animations: 'disabled',
  })
})

for (const [path, button, example] of [
  ['/agent-keys', 'New key', 'support-agent'],
  ['/identities', 'New binding', 'billing-agent'],
])
  test(`${path} accepts a name typed one character at a time`, async ({ page }) => {
    const writes = await setup(page)
    await page.goto(path)
    await page.getByRole('button', { name: button, exact: true }).click()
    const dialog = page.getByRole('dialog')
    const name = dialog.getByLabel('Name', { exact: true })
    const prefix = example.split('-')[0] + '-'
    await name.pressSequentially(prefix)
    await expect(name).toHaveValue(prefix)
    await dialog.getByRole('button', { name: 'Create', exact: true }).click()
    await expect(name).toHaveAttribute('aria-invalid', 'true')
    // Validation returns focus on the next animation frame. Append at the end of the prefix.
    await expect(name).toBeFocused()
    await name.press('End')
    await name.pressSequentially('agent')
    await expect(name).toHaveValue(example)
    await name.clear()
    const underscored = example.replace('-', '_')
    await name.pressSequentially(underscored)
    await expect(name).toHaveValue(example)
    await name.clear()
    await name.fill(underscored)
    await expect(name).toHaveValue(example)
    await name.fill(example)
    await expect(name).toHaveValue(example)
    expect(writes).toHaveLength(0)
  })

test('modal validation matches indexed server errors and has one content scroller', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/agent-keys')
  guard.expectHttpError('/api/v1/agent-keys', 422)
  const writes = await setup(page)
  await page.goto('/agent-keys')
  await page.getByRole('button', { name: 'New key', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'New agent key', exact: true })
  await dialog.getByRole('button', { name: 'Create', exact: true }).click()
  await expect(dialog.getByLabel('Name', { exact: true })).toBeFocused()
  expect(writes).toHaveLength(0)
  await dialog.getByLabel('Name', { exact: true }).fill('research-agent')
  const restrictions = dialog.locator('summary').filter({ hasText: 'Restrictions & lifetime' })
  await restrictions.click()
  await dialog.getByLabel('Rate limit', { exact: true }).fill('0')
  await restrictions.click()
  await dialog.getByRole('button', { name: 'Create', exact: true }).click()
  await expect(dialog.getByLabel('Rate limit', { exact: true })).toBeFocused()
  expect(writes).toHaveLength(0)
  await dialog.getByLabel('Rate limit', { exact: true }).fill('60')
  await dialog.getByLabel('IP allowlist', { exact: true }).fill('bad-cidr')
  await dialog.getByRole('button', { name: 'Create', exact: true }).click()
  await expect(dialog.getByLabel('IP allowlist', { exact: true })).toBeFocused()
  await expect(dialog.getByLabel('IP allowlist', { exact: true })).toHaveAttribute(
    'aria-invalid',
    'true',
  )
  await expect(dialog.getByRole('alert')).toContainText('IP allowlist / 1')
  await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('research-agent')
  expect(writes).toHaveLength(1)
  await expect(
    dialog.getByRole('button', { name: 'Show 25 more servers', exact: true }),
  ).toBeVisible()
  await dialog.getByRole('button', { name: 'Show 25 more servers', exact: true }).click()
  await page.setViewportSize({ width: 390, height: 844 })
  const scrollables = await dialog.evaluate(
    (root) =>
      Array.from(root.querySelectorAll<HTMLElement>('*')).filter(
        (el) =>
          ['auto', 'scroll'].includes(getComputedStyle(el).overflowY) &&
          el.scrollHeight > el.clientHeight + 2 &&
          el.tagName !== 'TEXTAREA',
      ).length,
  )
  expect(scrollables).toBe(1)
  expect(await page.locator('#main-content').evaluate((el) => getComputedStyle(el).overflowY)).toBe(
    'hidden',
  )
  await dialog
    .getByRole('button', { name: 'IP allowlist / 1: Enter a valid IP address or CIDR.' })
    .click()
  await page.screenshot({
    path: test.info().outputPath('form-validation-modal.png'),
    animations: 'disabled',
  })
})

test('identity conditional requirements follow the selected operator before any request', async ({
  page,
}) => {
  const writes = await setup(page)
  await page.goto('/identities')
  await page.getByRole('button', { name: 'New binding', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'New identity binding', exact: true })
  await dialog.getByLabel('Name', { exact: true }).fill('research-identity')
  await dialog.getByRole('button', { name: 'Create', exact: true }).click()
  await expect(dialog.getByLabel('Claim 1', { exact: true })).toBeFocused()
  await expect(dialog.getByLabel('Value 1', { exact: true })).toHaveAttribute(
    'aria-required',
    'true',
  )
  await dialog.getByLabel('Claim 1', { exact: true }).fill('azp')
  await dialog.getByLabel('Operator 1', { exact: true }).selectOption('exists')
  await expect(dialog.getByLabel('Value 1', { exact: true })).toBeDisabled()
  await expect(dialog.getByLabel('Value 1', { exact: true })).not.toHaveAttribute(
    'aria-invalid',
    'true',
  )
  await expect(dialog.getByLabel('Value 1', { exact: true })).not.toHaveAttribute(
    'aria-required',
    'true',
  )
  const summary = dialog.locator('summary').filter({ hasText: 'Access restrictions' })
  await summary.click()
  const rate = dialog.getByLabel('Rate limit', { exact: true })
  await rate.fill('0')
  await summary.click()
  await dialog.getByRole('button', { name: 'Create', exact: true }).click()
  await expect(rate).toBeFocused()
  expect(writes).toHaveLength(0)
})

test('long capability editors bound tool browsing and retain progressive lists', async ({
  page,
}) => {
  const writes = await setup(page)
  await page.goto('/virtual-servers/new')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByLabel('Name', { exact: true })).toBeFocused()
  expect(writes).toHaveLength(0)
  const available = page.getByRole('region', { name: 'Tool picker', exact: true })
  await available.getByLabel('Tool upstream').selectOption('alpha')
  await expect(
    available.getByRole('button', { name: 'Show 25 more tools', exact: true }),
  ).toBeVisible()
  await expect(available.getByRole('checkbox', { name: 'tool-99', exact: true })).toHaveCount(0)
  for (let i = 0; i < 3; i++)
    await available.getByRole('button', { name: 'Show 25 more tools', exact: true }).click()
  await expect(available.getByRole('checkbox', { name: 'tool-99', exact: true })).toBeVisible()
  await expectPageScrollOnly(page, true)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.locator('summary').filter({ hasText: 'Access & protection' }).click()
  await page.getByRole('region', { name: 'PII masking', exact: true }).scrollIntoViewIfNeeded()
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeInViewport()
  await expectPageScrollOnly(page, true)
})

test('configuration JSON errors stay beside the document and do not submit a request', async ({
  page,
}) => {
  const writes = await setup(page)
  await page.goto('/settings/configuration')
  await page.getByLabel('Configuration document', { exact: true }).fill('{ invalid JSON')
  await page.getByRole('button', { name: 'Preview changes', exact: true }).click()
  await expect(page.getByLabel('Configuration document', { exact: true })).toBeFocused()
  await expect(page.getByLabel('Configuration document', { exact: true })).toHaveAttribute(
    'aria-invalid',
    'true',
  )
  await expect(page.getByRole('alert')).toContainText('Configuration is not valid JSON')
  await expect(page.getByLabel('Configuration document', { exact: true })).toHaveValue(
    '{ invalid JSON',
  )
  expect(writes).toHaveLength(0)
})

test('re-adding a saved header survives a rejected save and retries the corrected version', async ({
  page,
  guard,
}) => {
  const initial = { ...upstream, headerNames: ['X-Workspace', 'X-Stored', 'X-Obsolete'] }
  const writes = await setup(page, initial)
  const path = '/api/v1/upstreams/alpha'
  const requests: { body: unknown; version: string }[] = []
  await page.route('**' + path, (route) => {
    const req = route.request()
    if (req.method() !== 'PATCH') return route.fallback()
    requests.push({ body: req.postDataJSON(), version: req.headers()['if-match'] })
    if (requests.length === 1) return route.fallback()
    return route.fulfill({
      json: {
        ...initial,
        headerNames: ['X-Workspace', 'X-Stored'],
        url: req.postDataJSON().url,
        version: initial.version + 1,
      },
    })
  })
  await page.goto('/upstreams/alpha')
  const edit = page.getByRole('button', { name: 'Edit upstream' })
  await edit.click()
  const url = page.getByLabel('URL', { exact: true })
  await url.fill('https://restricted.example/mcp')
  await page.getByRole('tab', { name: 'Authentication & TLS' }).click()
  const remove = page.getByRole('button', { name: 'Remove header' })
  await remove.last().click()
  await remove.first().click()
  await page.getByLabel('New header name', { exact: true }).fill('x-workspace')
  await page.getByLabel('New header value', { exact: true }).fill('replacement')
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(remove).toHaveCount(2)
  const save = page.getByRole('button', { name: 'Save', exact: true })
  guard.expectRequest('PATCH', path)
  guard.expectHttpError(path, 422)
  await save.click()
  await expect(url).toBeFocused()
  await expect(page.getByRole('alert')).toContainText('network policy')
  await expect(page.getByText(/X-Workspace.*new value/)).toBeVisible()
  await url.fill('https://allowed.example/mcp')
  guard.expectRequest('PATCH', path)
  await save.click()
  await expect(edit).toBeVisible()
  expect(writes).toEqual([path])
  expect(requests).toEqual(
    ['restricted', 'allowed'].map((host) => ({
      version: '"2"',
      body: {
        url: 'https://' + host + '.example/mcp',
        headers: { 'X-Workspace': 'replacement', 'X-Obsolete': null },
      },
    })),
  )
})
