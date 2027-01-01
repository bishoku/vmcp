import { virtualSection, upstreamSection } from './editor-section'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect, test, type Page } from './guarded-test'
import { server, upstream } from '../src/connections/fixtures'

async function login(
  page: Page,
  path: string,
  many = false,
  rest = false,
  shared: boolean | 'offline' = false,
  initialServer = server,
) {
  const upstreams = [rest ? { ...upstream, kind: 'rest' as const } : { ...upstream }]
  const servers = [{ ...initialServer }]
  const writes: { path: string; body: Record<string, unknown>; version?: string }[] = []
  await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (route) => {
    if (shared && route.request().url().endsWith('/tool-catalog/metadata-requirements')) {
      if (shared === 'offline')
        return route.fulfill({ status: 503, json: { detail: 'Unavailable' } })
      return route.fulfill({
        json: {
          items: [
            {
              target: 'ledger',
              fields: [
                { name: 'channel', required: true },
                { name: 'memo', required: false },
              ],
            },
          ],
        },
      })
    }
    const capability = configurationFixture(route, 'administrator')
    if (capability) return capability

    if (new URL(route.request().url()).pathname.endsWith('/audit-settings'))
      return route.fulfill({ json: auditSettings })

    const request = route.request(),
      path = new URL(request.url()).pathname
    if (path.endsWith('/me'))
      return route.fulfill({
        status: request.headers().authorization ? 200 : 401,
        json: { name: 'Tester', role: 'admin' },
      })
    if (['PUT', 'PATCH', 'POST'].includes(request.method())) {
      const body = request.postDataJSON()
      writes.push({ path, body, version: request.headers()['if-match'] })
      if (path.endsWith('/upstreams')) {
        const created = {
          ...upstream,
          ...body,
          version: 1,
          headerNames: Object.keys(body.headers ?? {}),
          toolCount: 0,
          lastRefreshAt: null,
        }
        upstreams.push(created)
        return route.fulfill({ json: created })
      }
      if (path.includes('/virtual-servers/')) {
        const slug = path.split('/').at(-1)!,
          saved = { ...server, ...body, slug, version: 1, endpoint: `/mcp/v1/virtual/${slug}` }
        const index = servers.findIndex((item) => item.slug === slug)
        if (index >= 0) {
          servers[index] = { ...servers[index], ...body, version: servers[index].version + 1 }
          return route.fulfill({ json: servers[index] })
        }
        servers.push(saved)
        return route.fulfill({ json: saved })
      }
      return route.fulfill({ json: { ok: true } })
    }
    if (path.startsWith('/api/v1/upstreams/') && path.split('/').length === 5)
      return route.fulfill({ json: upstreams.find((u) => u.slug === path.split('/').at(-1)) })
    if (path.startsWith('/api/v1/virtual-servers/') && path.split('/').length === 5)
      return route.fulfill({ json: servers.find((v) => v.slug === path.split('/').at(-1)) })
    if (path.endsWith('/upstreams')) return route.fulfill({ json: { items: upstreams } })
    if (path.endsWith('/virtual-servers')) return route.fulfill({ json: { items: servers } })
    if (path.endsWith('/tools') && many)
      return route.fulfill({
        json: {
          items: Array.from({ length: 80 }, (_, i) => ({
            name: `operation-${i}`,
            description: i < 3 ? 'Customer lookup' : 'Stored operation',
          })),
        },
      })
    if (path.endsWith('/tools'))
      return route.fulfill({
        json: {
          items: [
            {
              name: 'lookup',
              description: 'Find a customer record',
              annotations: { readOnlyHint: true },
            },
            { name: 'search', description: 'Search documents' },
          ],
        },
      })
    if (path.endsWith('/catalog'))
      return route.fulfill({
        json: {
          resources: [{ uri: 'doc://guide', description: 'Team handbook' }],
          resourceTemplates: [{ uriTemplate: 'doc://{name}' }],
          prompts: [{ name: 'review' }],
          capabilities: {},
        },
      })
    return route.fulfill({ json: { items: [] } })
  })
  await page.goto(path)
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  return writes
}

test('virtual server creation exposes composed panels and saves explicit selections', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('POST', '/api/v1/virtual-servers')
  const writes = await login(page, '/virtual-servers/new')
  await expect(page.getByRole('heading', { name: 'New virtual server', exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByLabel('Name', { exact: true })).toHaveAttribute('aria-invalid', 'true')
  expect(writes).toHaveLength(0)
  const slug = page.getByLabel('Slug', { exact: true })
  await page.getByLabel('Name', { exact: true }).fill('Support desk')
  await expect(slug).toHaveValue('support-desk')
  await slug.fill('manual-slug')
  await page.getByLabel('Name', { exact: true }).fill('New desk')
  await expect(slug).toHaveValue('manual-slug')
  await slug.clear()
  await page.getByLabel('Name', { exact: true }).fill('Support workspace')
  await expect(page.getByLabel('Slug', { exact: true })).toHaveValue('support-workspace')
  await page
    .getByLabel('Description', { exact: true })
    .fill('Tools and reference material for customer support agents.')
  await expect(
    page.getByRole('switch', { name: 'Publish through Omni MCP', exact: true }),
  ).not.toBeChecked()
  await page.getByRole('switch', { name: 'Publish through Omni MCP', exact: true }).check()
  await page.screenshot({
    path: test.info().outputPath('virtual-server-create.png'),
    animations: 'disabled',
  })
  await page.getByLabel('Tool upstream').selectOption('alpha')
  await page.getByLabel('Filter tools').fill('customer')
  await page.getByRole('checkbox', { name: 'lookup', exact: true }).check()
  await page.getByLabel('Configure alpha/lookup').click()
  await page.getByLabel('Alias for alpha/lookup').fill('customer_lookup')
  await page.getByLabel('Policy', { exact: true }).selectOption('read_only')
  await page.getByLabel('Catalog kind').selectOption('resource')
  await page.getByLabel('Add catalog object').selectOption('alpha\0resource\0doc://guide')
  await page.getByLabel('Alias doc://guide').fill('doc://support')
  await page
    .getByRole('region', { name: 'Tool picker', exact: true })
    .evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await page.screenshot({
    path: test.info().outputPath('virtual-server-tool-picker.png'),
    animations: 'disabled',
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.locator('summary').filter({ hasText: 'Access & protection' }).click()
  for (const name of [
    'Server identity',
    'Resources and prompts',
    'Exposed tools (1)',
    'PII masking',
  ]) {
    await page
      .getByRole('region', { name, exact: true })
      .evaluate((el) => el.scrollIntoView({ block: 'center' }))
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }
  await page
    .getByLabel('Alias for alpha/lookup')
    .evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await page.screenshot({
    path: test.info().outputPath('virtual-server-edit-mobile.png'),
    animations: 'disabled',
  })
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeInViewport()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page).toHaveURL(/virtual-servers\/support-workspace\/overview$/)
  expect(writes).toHaveLength(1)
  expect(writes[0].body.omniEnabled).toBe(true)
  expect(writes[0].body.tools).toEqual([
    { upstream: 'alpha', tool: 'lookup', alias: 'customer_lookup' },
  ])
  expect(writes[0].body.policy).toEqual({
    default: 'allow',
    tools: { customer_lookup: 'read_only' },
  })
  expect(writes[0].body.catalog).toEqual([
    { upstream: 'alpha', kind: 'resource', name: 'doc://guide', alias: 'doc://support' },
  ])
})

test('new upstream protects pending headers and saves connection settings without automatic testing', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('POST', '/api/v1/upstreams')
  const writes = await login(page, '/upstreams/new')
  await expect(page.getByRole('heading', { name: 'New upstream', exact: true })).toBeVisible()
  const name = page.getByLabel('Name', { exact: true })
  const slug = page.getByLabel('Slug', { exact: true })
  await expect(page.locator('input').filter({ visible: true }).first()).toHaveAccessibleName('Name')
  await name.fill('Knowledge / MCP!')
  await expect(slug).toHaveValue('knowledge-mcp')
  await name.fill('a'.repeat(62) + ' / MCP')
  await expect(slug).toHaveValue('a'.repeat(62))
  await slug.fill('custom')
  await name.fill('Knowledge Base')
  await expect(slug).toHaveValue('custom')
  await slug.clear()
  await name.fill('Knowledge')
  await expect(slug).toHaveValue('knowledge')
  await slug.fill('knowledge-api')
  await name.fill('Knowledge MCP')
  await expect(slug).toHaveValue('knowledge-api')
  await page.getByLabel('URL', { exact: true }).fill('https://knowledge.example/mcp')
  await page.screenshot({
    path: test.info().outputPath('upstream-create.png'),
    animations: 'disabled',
  })
  await upstreamSection(page, 'security')
  await addHeader(page, 'X-Draft', 'discarded')
  await page.getByRole('button', { name: 'Remove header' }).click()
  await page.getByLabel('New header name', { exact: true }).fill('X-Workspace')
  await page.getByLabel('New header value', { exact: true }).fill('support')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Add or clear the pending header')
  expect(writes).toHaveLength(0)
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(page.getByRole('alert')).not.toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })
  await page
    .getByRole('region', { name: 'Request headers', exact: true })
    .evaluate((el) => el.scrollIntoView({ block: 'center' }))
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({
    path: test.info().outputPath('upstream-create-mobile.png'),
    animations: 'disabled',
  })
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeInViewport()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page).toHaveURL(/upstreams\/knowledge-api$/)
  await expect(page.getByRole('button', { name: 'Edit upstream', exact: true })).toBeVisible()
  expect(writes).toHaveLength(1)
  expect(writes[0].body.headers).toEqual({ 'X-Workspace': 'support' })
  expect(writes[0].body.url).toBe('https://knowledge.example/mcp')
})

for (const width of [1280, 390]) {
  test(`long capability descriptions stay in the draft until Save at ${width}px`, async ({
    guard,
    page,
  }) => {
    guard.expectHttpError('/api/v1/me', 401)
    guard.expectRequest('POST', '/api/v1/virtual-servers')
    await page.setViewportSize({ width, height: 900 })
    const writes = await login(page, '/virtual-servers/new')
    await page.getByLabel('Name', { exact: true }).fill('Description workspace')
    await virtualSection(page, 'capabilities')
    if (width < 1280) await page.locator('summary').filter({ hasText: 'Add tools ·' }).click()
    await page.getByLabel('Tool upstream').selectOption('alpha')
    await page.getByRole('checkbox', { name: 'lookup', exact: true }).check()
    await page.getByLabel('Configure alpha/lookup').click()
    const trigger = page.getByRole('button', { name: 'Edit description for alpha/lookup' })
    await trigger.click()
    let dialog = page.getByRole('dialog', { name: 'Capability description' })
    await expect(dialog.getByLabel('Description override', { exact: true })).toBeFocused()
    await dialog.getByRole('button', { name: 'Start from upstream' }).click()
    await expect(dialog.getByLabel('Description override', { exact: true })).toHaveValue(
      'Find a customer record',
    )
    const text = 'Instructions:\n  preserve indentation\n' + 'Uzun açıklama 🙂\n'.repeat(500)
    await dialog.getByLabel('Description override', { exact: true }).fill(text)
    if (width >= 1024) {
      await dialog.getByRole('button', { name: 'Compare', exact: true }).click()
      await expect(dialog.getByRole('region', { name: 'Description comparison' })).toContainText(
        'removed',
      )
      await expect(dialog.getByRole('columnheader', { name: /Upstream/ })).toBeVisible()
      await expect(dialog.getByRole('button', { name: 'Apply to draft' })).toBeInViewport()
      await page.screenshot({
        path: test.info().outputPath('description-comparison-desktop.png'),
        animations: 'disabled',
      })
      await page.setViewportSize({ width: 390, height: 900 })
      await expect(dialog.getByRole('button', { name: 'Compare', exact: true })).toHaveCount(0)
      await expect(dialog.getByRole('region', { name: 'Description comparison' })).toHaveCount(0)
      await expect(dialog.getByRole('button', { name: 'Agent view' })).toHaveAttribute(
        'aria-pressed',
        'true',
      )
      await page.setViewportSize({ width, height: 900 })
    } else {
      await expect(dialog.getByRole('button', { name: 'Compare', exact: true })).toHaveCount(0)
    }
    await dialog.getByRole('button', { name: 'Upstream', exact: true }).click()
    await expect(dialog.getByRole('region', { name: 'Upstream description' })).toContainText(
      'Find a customer record',
    )
    await dialog.getByRole('button', { name: 'Agent view' }).click()
    await expect(
      dialog
        .getByRole('region', { name: 'Agent description' })
        .getByText('lookup', { exact: true }),
    ).toBeVisible()
    expect(writes).toHaveLength(0)
    await expect(dialog.getByRole('button', { name: 'Apply to draft' })).toBeInViewport()
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await page.screenshot({
      path: test.info().outputPath(`description-preview-${width}.png`),
      animations: 'disabled',
    })
    await dialog.getByRole('button', { name: 'Edit override' }).click()
    await page.keyboard.press('Escape')
    const confirmation = page.getByRole('dialog', { name: 'Discard unsaved changes?' })
    await expect(confirmation).toBeVisible()
    await confirmation.getByRole('button', { name: 'Keep editing' }).click()
    await expect(dialog.getByLabel('Description override', { exact: true })).toHaveValue(text)
    await dialog.getByRole('button', { name: 'Apply to draft' }).click()
    await expect(dialog).not.toBeVisible()
    await expect(trigger).toBeFocused()
    await virtualSection(page, 'catalog')
    for (const [kind, name] of [
      ['resource', 'doc://guide'],
      ['prompt', 'review'],
    ] as const) {
      await page.getByLabel('Add catalog object').selectOption(`alpha\0${kind}\0${name}`)
      await page.getByRole('button', { name: `Edit description for alpha/${kind}/${name}` }).click()
      dialog = page.getByRole('dialog', { name: 'Capability description' })
      await dialog.getByLabel('Description override', { exact: true }).fill(`${kind}\n  ${text}`)
      await dialog.getByRole('button', { name: 'Apply to draft' }).click()
    }
    expect(writes).toHaveLength(0)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page).toHaveURL(/virtual-servers\/description-workspace\/overview$/)
    expect(writes).toHaveLength(1)
    expect(writes[0].body.tools).toEqual([
      { upstream: 'alpha', tool: 'lookup', alias: 'lookup', description: text },
    ])
    expect(writes[0].body.catalog).toEqual([
      {
        upstream: 'alpha',
        kind: 'resource',
        name: 'doc://guide',
        description: `resource\n  ${text}`,
      },
      { upstream: 'alpha', kind: 'prompt', name: 'review', description: `prompt\n  ${text}` },
    ])
  })
}

for (const width of [390, 1440])
  test(`tool picker keeps exposed tools prominent with a large catalog ${width}`, async ({
    guard,
    page,
  }) => {
    guard.expectHttpError('/api/v1/me', 401)
    await page.setViewportSize({ width, height: 1000 })
    await login(page, '/virtual-servers/new', true)
    await virtualSection(page, 'capabilities')
    if (width < 1280) {
      await expect(page.getByRole('region', { name: 'Tool picker', exact: true })).toBeHidden()
      await page.locator('summary').filter({ hasText: 'Add tools ·' }).click()
    }
    const picker = page.getByRole('region', { name: 'Tool picker', exact: true })
    await picker.locator('summary').filter({ hasText: 'Alpha' }).click()
    await expect(picker.getByRole('checkbox', { name: 'operation-24', exact: true })).toBeVisible()
    await expect(picker.getByRole('checkbox', { name: 'operation-25', exact: true })).toHaveCount(0)
    await picker.getByRole('button', { name: 'Show 25 more tools' }).click()
    await expect(picker.getByRole('checkbox', { name: 'operation-25', exact: true })).toBeVisible()
    await picker.getByLabel('Filter tools').fill('Customer')
    await picker.getByRole('button', { name: 'Add 3 matching tools' }).click()
    const exposed = page.getByRole('region', { name: 'Exposed tools (3)', exact: true })
    await expect(exposed).toBeVisible()
    await expect(picker.getByText('All matching tools are already selected.')).toBeVisible()
    if (width >= 1280) {
      const left = await picker.boundingBox(),
        right = await exposed.boundingBox()
      expect(Math.abs(left!.y - right!.y)).toBeLessThan(2)
      expect(right!.width).toBeGreaterThan(left!.width)
    } else {
      await page.locator('summary').filter({ hasText: 'Add tools ·' }).click()
      await expect(picker).toBeHidden()
    }
    await exposed.evaluate((el) => el.scrollIntoView({ block: 'start' }))
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.screenshot({
      path: test.info().outputPath(`tool-picker-${width}.png`),
      animations: 'disabled',
    })
  })

for (const width of [390, 1440])
  test(
    'compose and find tools across an 80-tool selection at ' + width,
    async ({ guard, page }) => {
      guard.expectHttpError('/api/v1/me', 401)
      await page.setViewportSize({ width, height: 960 })
      const writes = await login(page, '/virtual-servers/new', true)
      await virtualSection(page, 'capabilities')
      await expect(page.getByRole('heading', { name: 'Capability composition' })).toBeVisible()
      if (width < 1280) await page.locator('summary').filter({ hasText: 'Add tools ·' }).click()
      await page.getByLabel('Tool upstream').selectOption('alpha')
      await page.getByRole('button', { name: 'Add all 80 remaining tools' }).click()
      await page.getByLabel('Hide selected tools').check()
      await expect(page.getByText('All matching tools are already selected.')).toBeVisible()
      if (width < 1280) await page.locator('summary').filter({ hasText: 'Add tools ·' }).click()
      const panel = page.getByRole('region', { name: 'Exposed tools (80)' })
      await expect(panel.getByRole('button', { name: /^Configure alpha/ })).toHaveCount(20)
      await panel.getByLabel('Search exposed tools').fill('operation-79')
      await panel.getByRole('button', { name: 'Configure alpha/operation-79' }).click()
      await panel.getByLabel('Alias for alpha/operation-79').fill('customer_report')
      await panel.getByRole('button', { name: 'Clear tool filters' }).click()
      await panel.getByLabel('Search exposed tools').fill('customer_report')
      await expect(panel.getByLabel('Alias for alpha/operation-79')).toHaveValue('customer_report')
      await panel.getByRole('button', { name: 'Clear tool filters' }).click()
      await panel.evaluate((el) => el.scrollIntoView({ block: 'start' }))
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      await page.screenshot({
        path: test.info().outputPath('composition.png'),
        animations: 'disabled',
      })
      expect(writes).toHaveLength(0)
    },
  )

for (const width of [390, 1440])
  test(`group REST metadata and confirm removal at ${width}px`, async ({ guard, page }) => {
    guard.expectHttpError('/api/v1/me', 401)
    guard.expectRequest('PATCH', '/api/v1/virtual-servers/demo')
    await page.setViewportSize({ width, height: 900 })
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', {
        value: {
          writeText: async (value: string) => {
            document.body.dataset.copied = value
          },
        },
      })
    })
    const writes = await login(page, '/virtual-servers/demo/edit', false, true)
    const summary = page.locator('summary').filter({ hasText: 'Upstream metadata' })
    await virtualSection(page, 'metadata')
    const picker = page.getByLabel('REST upstream', { exact: true })
    await expect(picker).toHaveClass(/vmcp-select/)
    await picker.selectOption('alpha')
    await page.getByRole('button', { name: 'Add upstream', exact: true }).click()
    const group = page.getByRole('region', { name: 'Metadata for alpha' })
    const names = group.getByLabel('Field name', { exact: true })
    const values = group.getByLabel('Metadata value', { exact: true })
    await names.fill('channelCode')
    await values.fill('MOBILE')
    await group.getByRole('button', { name: 'Add field', exact: true }).click()
    await names.last().fill('pat')
    await values.last().fill('example-token')
    await expect(values.first()).toHaveAttribute('type', 'password')
    await group.getByRole('button', { name: 'Copy metadata value' }).last().click()
    await expect(page.locator('body')).toHaveAttribute('data-copied', 'example-token')
    await expect(values.last()).toHaveAttribute('type', 'password')
    await group.getByRole('button', { name: 'Show metadata value' }).first().click()
    await expect(values.first()).toHaveAttribute('type', 'text')
    await expect(values.last()).toHaveAttribute('type', 'password')
    await group.getByRole('button', { name: 'Hide metadata value' }).click()
    await summary.locator('..').screenshot({ path: test.info().outputPath('metadata.png') })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    const remove = group.getByRole('button', { name: 'Remove value' }).last()
    await remove.click()
    const dialog = page.getByRole('dialog', { name: 'Remove metadata value?' })
    await expect(dialog).not.toContainText('example-token')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(values.last()).toHaveValue('example-token')
    await remove.click()
    await dialog.getByRole('button', { name: 'Remove value' }).click()
    await expect(values).toHaveCount(1)
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect.poll(() => writes.length).toBe(1)
    expect(writes[0].body.upstreamMetadata).toEqual({ alpha: { channelCode: 'MOBILE' } })
  })

test('selected tools show metadata requirements on their REST dependency', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('PATCH', '/api/v1/virtual-servers/demo')
  const writes = await login(page, '/virtual-servers/demo/edit', false, false, true)
  await virtualSection(page, 'capabilities')
  await page.getByRole('button', { name: 'Configure metadata' }).click()
  const group = page.getByRole('region', { name: 'Metadata for ledger' })
  await expect(group.getByLabel('Metadata value', { exact: true })).toBeFocused()
  await expect(group.getByLabel('Metadata value', { exact: true })).toBeInViewport()
  await expect(page.getByRole('tab', { name: 'Metadata' })).toHaveAttribute('aria-selected', 'true')
  await expect(group.getByLabel('Field name')).toHaveValue('channel')
  await group.getByLabel('Metadata value', { exact: true }).fill('MOBILE')
  await group.getByRole('button', { name: 'Add memo' }).click()
  await group.getByLabel('Metadata value', { exact: true }).last().fill('welcome')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect.poll(() => writes.length).toBe(1)
  expect(writes[0].body.upstreamMetadata).toEqual({
    ledger: { channel: 'MOBILE', memo: 'welcome' },
  })
})

test('mobile save warning reveals required metadata and preserves edits across sections', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  await page.setViewportSize({ width: 390, height: 844 })
  const writes = await login(page, '/virtual-servers/demo/edit', false, false, true)
  const warning = page.getByRole('button', { name: '1 required metadata field missing' })
  await warning.click()
  const input = page.getByLabel('Metadata value', { exact: true })
  await expect(input).toBeFocused()
  await expect(input).toBeInViewport()
  await expect(page.getByLabel('Virtual server editor section')).toHaveValue('metadata')
  await input.fill('MOBILE')
  await expect(warning).toHaveCount(0)
  await virtualSection(page, 'identity')
  await virtualSection(page, 'metadata')
  await expect(input).toHaveValue('MOBILE')
  expect(writes).toEqual([])
})

test('agent preview and save warnings reveal conflicts and missing metadata across tabs', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.allowAbort('/api/v1/tool-catalog/metadata-requirements')
  const writes = await login(page, '/virtual-servers/demo/edit', false, false, true)
  await virtualSection(page, 'capabilities')
  await page.getByLabel('Tool upstream', { exact: true }).selectOption('alpha')
  await page.getByRole('checkbox', { name: 'search', exact: true }).check()
  await page.getByLabel('Configure alpha/search').click()
  await page.getByLabel('Alias for alpha/search').fill('lookup')
  const search = page.getByLabel('Search exposed tools')
  await search.fill('impossible')
  await virtualSection(page, 'guidance')
  await page.getByRole('button', { name: 'Agent preview' }).click()
  const dialog = page.getByRole('dialog', { name: 'Agent preview' })
  await expect(dialog).toContainText('Duplicate tool names: lookup')
  await expect(dialog).toContainText('Missing required metadata: ledger/channel')
  await dialog.getByRole('button', { name: 'Resolve tool conflicts' }).click()
  await expect(search).toHaveValue('')
  await expect(page.getByLabel('Exposed tool filter')).toHaveValue('duplicates')
  await expect(page.getByRole('button', { name: /^Configure alpha\// })).toHaveCount(2)
  await search.fill('impossible')
  await page.getByRole('button', { name: /Resolve duplicate exposed tool names/ }).click()
  await expect(search).toHaveValue('')
  await virtualSection(page, 'guidance')
  await page.getByRole('button', { name: 'Agent preview' }).click()
  await dialog.getByRole('button', { name: 'Configure metadata' }).click()
  const value = page.getByLabel('Metadata value', { exact: true })
  await expect(value).toBeFocused()
  await expect(value).toBeInViewport()
  expect(writes).toHaveLength(0)
})

test('validation summary opens the first missing metadata input after a failed save', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  const writes = await login(page, '/virtual-servers/demo/edit', false, false, true)
  await page.getByLabel('Name', { exact: true }).fill('Updated')
  await page.getByRole('button', { name: '1 required metadata field missing' }).click()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page
    .getByRole('alert')
    .getByRole('button', { name: /Enter required metadata/ })
    .click()
  const value = page.getByLabel('Metadata value', { exact: true })
  await expect(value).toBeFocused()
  await expect(value).toBeInViewport()
  expect(writes).toHaveLength(0)
})

test('removing direct REST access preserves unmapped metadata for a shared composite', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('PATCH', '/api/v1/virtual-servers/demo')
  const writes = await login(page, '/virtual-servers/demo/edit', false, true, false, {
    ...server,
    catalog: [],
    tools: [
      ...server.tools,
      {
        ...server.tools[0],
        upstream: 'combo',
        tool: 'aggregate',
        alias: 'aggregate',
        exposedName: 'aggregate',
      },
    ],
    upstreamMetadata: { alpha: { channel: 'MOBILE' } },
  })
  await virtualSection(page, 'capabilities')
  await page.getByRole('button', { name: 'Remove', exact: true }).first().click()
  await expect(page.getByRole('button', { name: 'Configure alpha/lookup' })).toHaveCount(0)
  await virtualSection(page, 'metadata')
  await expect(page.getByLabel('Metadata value', { exact: true })).toHaveValue('MOBILE')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect.poll(() => writes.length).toBe(1)
  expect(writes[0].body.tools).toMatchObject([{ upstream: 'combo', tool: 'aggregate' }])
  expect(writes[0].body).not.toHaveProperty('upstreamMetadata')
})

test('preview and metadata retry the same selection without losing manual values', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectHttpError('/api/v1/tool-catalog/metadata-requirements', 503)
  guard.expectHttpError('/api/v1/tool-catalog/metadata-requirements', 503)
  const writes = await login(page, '/virtual-servers/demo/edit', false, false, 'offline', {
    ...server,
    upstreamMetadata: { ledger: { memo: 'manual' } },
  })
  await virtualSection(page, 'metadata')
  await page.getByRole('button', { name: 'Retry', exact: true }).click()
  await expect(page.getByText(/Could not load metadata requirements/)).toBeVisible()
  await virtualSection(page, 'guidance')
  await page.getByRole('button', { name: 'Agent preview' }).click()
  const dialog = page.getByRole('dialog', { name: 'Agent preview' })
  await expect(dialog).toContainText('Could not load metadata requirements')
  const pending = page.waitForRequest('**/tool-catalog/metadata-requirements')
  let release!: () => void
  const gate = new Promise<void>((done) => {
    release = done
  })
  await page.route('**/tool-catalog/metadata-requirements', async (route) => {
    await gate
    await route.fulfill({
      json: { items: [{ target: 'ledger', fields: [{ name: 'channel', required: true }] }] },
    })
  })
  await dialog.getByRole('button', { name: 'Retry' }).click()
  try {
    expect((await pending).postDataJSON().tools).toEqual([{ upstream: 'alpha', tool: 'lookup' }])
    await expect(dialog).toContainText('Checking metadata requirements')
  } finally {
    release()
  }
  await expect(dialog).toContainText('Missing required metadata: ledger/channel')
  await dialog.getByRole('button', { name: 'Configure metadata' }).click()
  await expect(page.getByLabel('Metadata value', { exact: true }).last()).toHaveValue('manual')
  expect(writes).toHaveLength(0)
})

test('disabled draft saves without submitting untouched required placeholders', async ({
  guard,
  page,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  guard.expectRequest('PATCH', '/api/v1/virtual-servers/demo')
  const writes = await login(page, '/virtual-servers/demo/edit', false, false, true, {
    ...server,
    enabled: false,
  })
  await virtualSection(page, 'metadata')
  await expect(page.getByLabel('Metadata value', { exact: true })).toHaveValue('')
  await virtualSection(page, 'identity')
  await page.getByLabel('Name', { exact: true }).fill('Disabled draft')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect.poll(() => writes.length).toBe(1)
  expect(writes[0].body.name).toBe('Disabled draft')
  expect(writes[0].body).not.toHaveProperty('upstreamMetadata')
})

async function addHeader(page: Page, name: string, value: string) {
  await page.getByLabel('New header name', { exact: true }).fill(name)
  await page.getByLabel('New header value', { exact: true }).fill(value)
  await page.getByRole('button', { name: 'Add', exact: true }).click()
}

test('upstream revert and Cancel discard pending headers and cross-tab edits', async ({
  page,
  guard,
}) => {
  guard.expectHttpError('/api/v1/me', 401)
  const writes = await login(page, '/upstreams/alpha')
  const edit = page.getByRole('button', { name: 'Edit upstream' })
  await edit.click()
  const save = page.getByRole('button', { name: 'Save', exact: true })
  const cancel = page.getByRole('button', { name: 'Cancel', exact: true })
  await expect(save).toBeDisabled()
  await upstreamSection(page, 'security')
  const value = page.getByLabel('New header value', { exact: true })
  await value.fill('pending')
  await save.click()
  await expect(page.getByRole('alert')).toContainText('Add or clear the pending header')
  await value.clear()
  await expect(page.getByRole('alert')).not.toBeVisible()
  await expect(save).toBeDisabled()
  await addHeader(page, 'X-Temporary', 'draft')
  await expect(save).toBeEnabled()
  await page.getByRole('button', { name: 'Remove header' }).click()
  await expect(save).toBeDisabled()
  await upstreamSection(page, 'general')
  const url = page.getByLabel('URL', { exact: true })
  await url.fill('bad-url')
  await upstreamSection(page, 'security')
  await addHeader(page, 'X-Other', 'draft')
  await save.click()
  await expect(url).toBeFocused()
  await expect(url).toHaveAttribute('aria-invalid', 'true')
  await cancel.click()
  await page.getByTestId('cancel-action').click()
  await expect(url).toHaveValue('bad-url')
  await expect(page.getByRole('button', { name: 'Remove header' })).toBeVisible()
  await cancel.click()
  await page.getByTestId('confirm-action').click()
  await edit.click()
  await expect(url).toHaveValue(upstream.url)
  await expect(url).not.toHaveAttribute('aria-invalid', 'true')
  await expect(save).toBeDisabled()
  await upstreamSection(page, 'security')
  await expect(page.getByRole('button', { name: 'Remove header' })).toHaveCount(0)
  await cancel.click()
  await expect(edit).toBeVisible()
  expect(writes).toEqual([])
})

test('virtual publication saves exactly once and survives reload', async ({ page, guard }) => {
  guard.expectHttpError('/api/v1/me', 401)
  const writes = await login(page, '/virtual-servers/demo/edit')
  const publish = page.getByRole('switch', { name: 'Publish through Omni MCP' })
  const save = page.getByRole('button', { name: 'Save', exact: true })
  await expect(publish).not.toBeChecked()
  await publish.check()
  await expect(save).toBeEnabled()
  await publish.uncheck()
  await expect(save).toBeDisabled()
  await publish.check()
  await virtualSection(page, 'capabilities')
  await virtualSection(page, 'identity')
  await expect(publish).toBeChecked()
  const path = '/api/v1/virtual-servers/demo'
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**' + path, async (route) => {
    if (route.request().method() === 'PATCH') await pending
    await route.fallback()
  })
  guard.expectRequest('PATCH', path)
  try {
    await save.dblclick()
    await expect(page.getByRole('button', { name: 'Saving…' })).toBeDisabled()
    await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled()
    await page.keyboard.press('Enter')
  } finally {
    release()
  }
  await expect(page).toHaveURL(/virtual-servers\/demo\/overview$/)
  expect(writes).toEqual([{ path, body: { omniEnabled: true }, version: '"7"' }])
  guard.expectHttpError('/api/v1/me', 401)
  await page.reload()
  await page.getByLabel('Admin token').fill('test-token')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByRole('link', { name: 'Edit configuration' }).click()
  await expect(publish).toBeChecked()
  await expect(save).toBeDisabled()
  expect(writes).toHaveLength(1)
})
