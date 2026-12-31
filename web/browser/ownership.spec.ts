import { typeGrantReason } from './grant-reason'
import { configurationFixture } from './configuration-fixtures'
import { expect, test, type Page } from './guarded-test'

async function fixture(page: Page, role = 'admin') {
  const teams: Record<string, unknown>[] = [
    {
      slug: 'crm',
      name: 'CRM owners',
      issuer: 'https://idp.example',
      group: 'crm-owners',
      version: 1,
      canManage: true,
    },
  ]
  const projects: Record<string, unknown>[] = [
    { slug: 'default', name: 'Default', ownerTeam: '', version: 1 },
  ]
  const grants: Record<string, unknown>[] = []
  const state = {
    teams,
    projects,
    grants,
    catalogReads: 0,
    failTeams: false,
    failSave: false,
    failSaveStatus: 500,
  }
  await page.route('**/auth/config', (route) => route.fulfill({ json: { oidc: false } }))
  await page.route('**/api/v1/**', (route) => {
    const capability = configurationFixture(
      route,
      role === 'admin' ? 'administrator' : role === 'team' ? 'approver' : 'reader',
    )
    if (capability) return capability

    const request = route.request(),
      path = new URL(request.url()).pathname
    if (path.endsWith('/me')) return route.fulfill({ json: { role, name: 'Platform admin' } })
    const items = path.endsWith('/teams')
      ? teams
      : path.endsWith('/projects')
        ? projects
        : path.endsWith('/tool-grants')
          ? grants
          : null
    if (path.endsWith('/tool-grants/bulk')) {
      const body = request.postDataJSON() as { items: Record<string, unknown>[] }
      const results = body.items.map((item) => {
        const existing = grants.find(
          (g) =>
            g.virtualServer === item.virtualServer &&
            g.upstream === item.upstream &&
            g.tool === item.tool,
        )
        if (existing && existing.version !== item.version)
          return {
            ...item,
            result: 'failed',
            code: 'precondition_failed',
            message: 'Refresh this request',
          }
        if (existing) Object.assign(existing, item, { version: Number(existing.version) + 1 })
        else grants.push({ ...item, version: 1 })
        return { ...item, result: 'changed' }
      })
      return route.fulfill({
        json: {
          items: results,
          changed: results.filter((i) => i.result === 'changed').length,
          unchanged: 0,
          failed: results.filter((i) => i.result === 'failed').length,
        },
      })
    }
    if (path.endsWith('/tool-grants') && request.method() === 'GET') {
      const q = new URL(request.url()).searchParams
      const visible = grants.filter((g) => !q.get('upstream') || g.upstream === q.get('upstream'))
      const counts: Record<string, number> = {}
      for (const g of visible) {
        const key = String(g.status)
        counts[key] = (counts[key] ?? 0) + 1
      }
      const items = visible.filter((g) => !q.get('status') || g.status === q.get('status'))
      const can = role === 'admin' || role === 'team'
      return route.fulfill({
        json: {
          items,
          total: items.length,
          counts,
          decisions: { crm: { approved: can, rejected: can, revoked: can } },
        },
      })
    }
    if (items) {
      if (path.endsWith('/teams') && state.failTeams)
        return route.fulfill({ status: 503, json: { message: 'Team service unavailable' } })
      if (request.method() === 'POST') {
        if (state.failSave)
          return route.fulfill({ status: state.failSaveStatus, json: { message: 'Save failed' } })
        const value = request.postDataJSON(),
          i = items.findIndex((old) =>
            value.slug
              ? old.slug === value.slug
              : old.virtualServer === value.virtualServer &&
                old.tool === value.tool &&
                old.upstream === value.upstream,
          )
        if (i >= 0) items[i] = { ...value, version: Number(value.version) + 1 }
        else items.push({ ...value, version: 1 })
        return route.fulfill({ json: { ok: true } })
      }
      return route.fulfill({ json: { items } })
    }
    if (path.endsWith('/virtual-servers'))
      return route.fulfill({
        json: { items: [{ slug: 'chat', name: 'Customer chat', project: 'customer-chat' }] },
      })
    if (path.endsWith('/tool-catalog')) {
      state.catalogReads++
      return route.fulfill({
        json: {
          items: [
            {
              upstream: 'crm',
              ownerTeam: 'crm',
              name: 'get_customer',
              description: 'Read customer information',
            },
          ],
        },
      })
    }
    return route.fulfill({ json: { items: [] } })
  })
  return state
}
async function expectCenteredModal(page: Page, title: string) {
  const dialog = page.getByRole('dialog', { name: title, exact: true })
  const frame = dialog.locator('.surface-dialog')
  await expect(frame).toBeVisible()
  const box = await frame.boundingBox(),
    viewport = page.viewportSize()!
  expect(box!.x).toBeGreaterThan(0)
  expect(box!.y).toBeGreaterThan(0)
  expect(Math.abs(box!.x + box!.width / 2 - viewport.width / 2)).toBeLessThan(2)
  expect(Math.abs(box!.y + box!.height / 2 - viewport.height / 2)).toBeLessThan(2)
  expect(box!.width).toBeLessThan(viewport.width)
  expect(box!.height).toBeLessThan(viewport.height)
}
const section = (page: Page, name: string) =>
  page
    .getByRole('navigation', { name: 'Ownership sections' })
    .getByRole('button', { name, exact: true })
    .click()

for (const kind of ['team', 'project']) {
  test(`typing in the new ${kind} keeps focus without access requests`, async ({ page }) => {
    await fixture(page)
    await page.goto(`/ownership?section=${kind}s`)
    await page.getByRole('button', { name: `New ${kind}`, exact: true }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('button', { name: `Save ${kind}` })).toBeEnabled()
    const requests: string[] = []
    page.on('request', (request) => {
      if (new URL(request.url()).pathname.endsWith('/configuration-access'))
        requests.push(request.url())
    })
    const labels = ['Name', 'Identifier']
    if (kind === 'team') labels.push('OIDC issuer', 'Group claim value')
    for (const label of labels) {
      const field = dialog.getByLabel(label, { exact: true })
      await field.click()
      if (label === 'Identifier') {
        await expect(field).toHaveValue('chat-ops')
        await field.selectText()
      }
      const typed = label === 'Identifier' ? 'custom-id' : 'chat-ops'
      for (const key of typed) {
        await page.keyboard.press(key)
        await expect(field).toBeFocused()
      }
      await expect(field).toHaveValue(typed)
    }
    expect(requests).toHaveLength(0)
  })
}

for (const width of [390, 1440])
  test(`ownership workflow and shared responsive components ${width}`, async ({ guard, page }) => {
    guard.expectRequest('POST', '/api/v1/teams')
    guard.expectRequest('POST', '/api/v1/projects')
    guard.expectRequest('POST', '/api/v1/tool-grants')
    guard.expectRequest('POST', '/api/v1/tool-grants')
    guard.expectRequest('POST', '/api/v1/tool-grants')
    // This scenario covers team/project creation and the full grant approval/revocation
    // lifecycle with screenshots. Give the complete workflow a bounded CI budget;
    // individual Playwright assertions retain their normal timeouts.
    test.setTimeout(60_000)
    await page.setViewportSize({ width, height: 1000 })
    const state = await fixture(page)
    await page.goto('/ownership')
    await expect(page.getByRole('table', { name: 'Configured teams', exact: true })).toBeVisible()
    expect(state.catalogReads).toBe(0)
    await page.screenshot({ path: test.info().outputPath(`teams-${width}.png`), fullPage: true })
    await page.getByRole('button', { name: 'New team', exact: true }).click()
    const team = page.getByRole('dialog', { name: 'New team', exact: true })
    await expectCenteredModal(page, 'New team')
    await team.locator('.surface-card').getByLabel('Name', { exact: true }).fill('Chat owners')
    const teamId = team.getByLabel('Identifier', { exact: true })
    await expect(teamId).toHaveValue('chat-owners')
    await teamId.fill('manual-id')
    await team.getByLabel('Name', { exact: true }).fill('Updated name')
    await expect(teamId).toHaveValue('manual-id')
    await teamId.clear()
    await team.getByLabel('Name', { exact: true }).fill('Chat owners')
    await expect(teamId).toHaveValue('chat-owners')
    await team.getByLabel('OIDC issuer', { exact: true }).fill('https://idp.example')
    await team.getByLabel('Group claim value', { exact: true }).fill('customer-chat-owners')
    await team.getByRole('button', { name: 'Save team', exact: true }).click()
    await expect(team).toHaveCount(0)
    await expect.poll(() => state.teams.length).toBe(2)
    await section(page, 'Projects')
    await page.getByRole('button', { name: 'New project', exact: true }).click()
    const project = page.getByRole('dialog', { name: 'New project', exact: true })
    await expectCenteredModal(page, 'New project')
    await project.locator('.surface-card').getByLabel('Name', { exact: true }).fill('Customer chat')
    const projectId = project.getByLabel('Identifier', { exact: true })
    await expect(projectId).toHaveValue('customer-chat')
    await projectId.fill('manual-id')
    await project.getByLabel('Name', { exact: true }).fill('Updated name')
    await expect(projectId).toHaveValue('manual-id')
    await projectId.clear()
    await project.getByLabel('Name', { exact: true }).fill('Customer chat')
    await expect(projectId).toHaveValue('customer-chat')
    // Newly created teams appear without a page reload.
    await project.getByLabel('Owner team', { exact: true }).selectOption('chat-owners')
    await page.screenshot({
      path: test.info().outputPath(`project-editor-${width}.png`),
      fullPage: true,
    })
    await project.getByRole('button', { name: 'Save project', exact: true }).click()
    await expect(project).toHaveCount(0)
    await expect.poll(() => state.projects.length).toBe(2)
    await page.screenshot({ path: test.info().outputPath(`projects-${width}.png`), fullPage: true })
    if (width === 390) await page.getByRole('button', { name: 'Open navigation' }).click()
    await page.getByRole('link', { name: 'Tool access', exact: true }).click()
    await page.getByRole('button', { name: 'Request access', exact: true }).first().click()
    const request = page.getByRole('dialog', { name: 'Request tool access', exact: true })
    await expectCenteredModal(page, 'Request tool access')
    await request
      .locator('.surface-card')
      .getByLabel('Virtual server', { exact: true })
      .selectOption('chat')
    await request.getByLabel('Search available tools', { exact: true }).fill('get_customer')
    await request
      .getByLabel('Tool', { exact: true })
      .selectOption(JSON.stringify(['crm', 'get_customer']))
    const submitRequest = request.getByRole('button', { name: 'Submit request', exact: true })
    await typeGrantReason(
      request.getByLabel('Reason', { exact: true }),
      submitRequest,
      'Customer support',
    )
    await submitRequest.click()
    await expect(request).toHaveCount(0)
    await expect.poll(() => state.grants[0]?.status).toBe('pending')
    expect(state.grants[0].reason).toBe('Customer support')
    await page.getByRole('button', { name: 'Review request', exact: true }).click()
    await expectCenteredModal(page, 'Tool access request')
    await expect(page.getByRole('dialog').locator('.surface-card textarea')).toBeVisible()
    await page.screenshot({
      path: test.info().outputPath(`access-review-${width}.png`),
      fullPage: true,
    })
    await page
      .getByRole('dialog', { name: 'Tool access request', exact: true })
      .getByRole('button', { name: 'Approve', exact: true })
      .click()
    await page
      .getByRole('dialog', { name: 'Approve tool access?', exact: true })
      .getByRole('button', { name: 'Approve access', exact: true })
      .click()
    await expect.poll(() => state.grants[0]?.status).toBe('approved')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await page.getByRole('button', { name: 'Review request', exact: true }).click()
    await page
      .getByRole('dialog', { name: 'Tool access request', exact: true })
      .getByRole('textbox')
      .fill('Access no longer needed')
    await page
      .getByRole('dialog', { name: 'Tool access request', exact: true })
      .getByRole('button', { name: 'Revoke', exact: true })
      .click()
    await page
      .getByRole('dialog', { name: 'Revoke tool access?', exact: true })
      .getByRole('button', { name: 'Revoke access', exact: true })
      .click()
    await expect.poll(() => state.grants[0]?.status).toBe('revoked')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await page.getByRole('button', { name: /^Pending / }).click()
    await expect(page.getByText('No matching results', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Clear filters', exact: true }).first().click()
    await expect(
      page
        .getByRole('table', { name: 'Tool access requests', exact: true })
        .getByText('Revoked', { exact: true }),
    ).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.screenshot({
      path: test.info().outputPath(`tool-access-${width}.png`),
      fullPage: true,
    })
  })

test('validation, failed saves and dirty dismissal retain entered values', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/teams')
  guard.expectHttpError('/api/v1/teams', 500)
  const state = await fixture(page)
  await page.goto('/ownership')
  await page.getByRole('button', { name: 'New team', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'New team', exact: true })
  await dialog.getByRole('button', { name: 'Save team', exact: true }).click()
  await expect(dialog.getByLabel('Identifier', { exact: true })).toHaveAttribute(
    'aria-invalid',
    'true',
  )
  // Validation moves focus on the next animation frame. Wait for that transition
  // before typing into another field so it cannot redirect Playwright's input.
  await expect(dialog.getByLabel('Identifier', { exact: true })).toBeFocused()
  await dialog.getByLabel('Name', { exact: true }).fill('My team')
  await expect(dialog.getByLabel('Identifier', { exact: true })).toHaveValue('my-team')
  await expect(dialog.getByLabel('Identifier', { exact: true })).not.toHaveAttribute(
    'aria-invalid',
    'true',
  )
  await dialog.getByLabel('OIDC issuer').fill('https://idp.example')
  await dialog.getByLabel('Group claim value').fill('my-group')
  state.failSave = true
  const failedSave = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/v1/teams') && response.request().method() === 'POST',
  )
  await dialog.getByRole('button', { name: 'Save team', exact: true }).click()
  expect((await failedSave).status()).toBe(500)
  await expect(dialog.getByRole('alert')).toContainText('Internal Server Error')
  await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('My team')
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
  const confirm = page.getByRole('dialog', { name: 'Discard unsaved changes?', exact: true })
  await confirm.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('My team')
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
  await confirm.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  expect(state.teams.length).toBe(1)
})

test('project owner changes need confirmation and Default ownership stays locked', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/projects')
  const state = await fixture(page)
  state.projects.push({ slug: 'chat', name: 'Chat', ownerTeam: 'crm', version: 4 })
  await page.goto('/ownership?section=projects')
  await page.getByRole('button', { name: 'Default', exact: true }).click()
  await page.getByRole('button', { name: 'Edit project', exact: true }).click()
  await expect(page.getByLabel('Owner team', { exact: true })).toBeDisabled()
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel', exact: true }).click()
  await page.getByRole('button', { name: 'Chat', exact: true }).click()
  await page.getByRole('button', { name: 'Edit project', exact: true }).click()
  await page.getByLabel('Owner team', { exact: true }).selectOption('')
  await page.getByRole('button', { name: 'Save project', exact: true }).click()
  const confirm = page.getByRole('dialog', { name: 'Change project ownership?', exact: true })
  await expect(confirm).toContainText('grants')
  await confirm.getByRole('button', { name: 'Cancel', exact: true }).click()
  expect(state.projects[1].ownerTeam).toBe('crm')
  await page.getByRole('button', { name: 'Save project', exact: true }).click()
  await confirm.getByRole('button', { name: 'Change owner', exact: true }).click()
  await expect.poll(() => state.projects[1].ownerTeam).toBe('')
  expect(state.projects[1].version).toBe(5)
})

for (const role of ['viewer', 'editor'])
  test(`${role} sees permitted actions only`, async ({ page }) => {
    const state = await fixture(page, role)
    state.teams[0].etag = 'example.1'
    state.grants.push({
      virtualServer: 'chat',
      upstream: 'crm',
      tool: 'get_customer',
      status: 'pending',
      reason: 'Support',
      version: 1,
      canDecide: false,
    })
    await page.goto('/ownership')
    await expect(page.getByRole('button', { name: 'New team', exact: true })).toHaveCount(0)
    await page.getByRole('button', { name: 'CRM owners', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Edit team', exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Delete team', exact: true })).toHaveCount(0)
    await page
      .getByRole('dialog')
      .getByRole('button', { name: 'Close', exact: true })
      .last()
      .click()
    await page.getByRole('link', { name: 'Tool access', exact: true }).click()
    await page.getByRole('button', { name: 'View request', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0)
    await expect(page.getByRole('dialog')).toContainText(
      'Each decision requires its own scoped permission.',
    )
  })

test('partial read failure preserves other panels and retry recovers', async ({ guard, page }) => {
  guard.expectHttpError('/api/v1/teams', 503)
  const state = await fixture(page)
  state.failTeams = true
  await page.goto('/ownership?section=projects')
  await expect(page.getByRole('alert')).toContainText('Saved configuration could not be loaded')
  await expect(page.getByRole('button', { name: 'Default', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'New project', exact: true })).toBeDisabled()
  state.failTeams = false
  await page.getByRole('button', { name: 'Try again', exact: true }).click()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await section(page, 'Teams')
  await page.getByLabel('Search teams').fill('not-present')
  await expect(page.getByText('No matching results', { exact: true })).toBeVisible()
})

test('stale project reload uses the latest ownership and version for subsequent confirmation', async ({
  guard,
  page,
}) => {
  guard.expectRequest('POST', '/api/v1/projects')
  guard.expectHttpError('/api/v1/projects', 412)
  guard.expectRequest('POST', '/api/v1/projects')
  const state = await fixture(page)
  state.projects.push({ slug: 'chat', name: 'Chat', ownerTeam: 'crm', version: 4 })
  await page.goto('/ownership?section=projects')
  await page.getByRole('button', { name: 'Chat', exact: true }).click()
  await page.getByRole('button', { name: 'Edit project', exact: true }).click()
  await page.getByLabel('Name', { exact: true }).fill('My draft')
  state.projects[1] = { slug: 'chat', name: 'Updated remotely', ownerTeam: '', version: 5 }
  state.failSave = true
  state.failSaveStatus = 412
  await page.getByRole('button', { name: 'Save project', exact: true }).click()
  await expect(page.getByText('A newer version is available', { exact: true })).toBeVisible()
  state.failSave = false
  await page.getByRole('button', { name: 'Reload latest and discard draft', exact: true }).click()
  await page
    .getByRole('dialog', { name: 'Discard this draft and load the latest version?', exact: true })
    .getByRole('button', { name: 'Load latest and discard', exact: true })
    .click()
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Updated remotely')
  await expect(page.getByLabel('Owner team', { exact: true })).toHaveValue('')
  await page.getByLabel('Owner team', { exact: true }).selectOption('crm')
  await page.getByRole('button', { name: 'Save project', exact: true }).click()
  await page
    .getByRole('dialog', { name: 'Change project ownership?', exact: true })
    .getByRole('button', { name: 'Change owner', exact: true })
    .click()
  await expect.poll(() => state.projects[1].version).toBe(6)
  expect(state.projects[1].ownerTeam).toBe('crm')
})

for (const width of [390, 1440])
  test(`bulk owner review preserves conflicts and fits viewport ${width}`, async ({
    guard,
    page,
  }) => {
    guard.expectRequest('POST', '/api/v1/tool-grants/bulk')
    await page.setViewportSize({ width, height: 1000 })
    const state = await fixture(page, 'team')
    state.grants.push(
      ...['get_customer', 'list_accounts'].map((tool) => ({
        virtualServer: 'chat',
        upstream: 'crm',
        tool,
        status: 'pending',
        reason: 'Customer support',
        version: 1,
        canDecide: true,
        consumerProject: 'customer-chat',
        consumerTeam: 'support',
        upstreamOwnerTeam: 'crm',
      })),
    )
    await page.goto('/ownership?section=access')
    await page.getByRole('checkbox', { name: 'chat → crm · 2 requests' }).check()
    await page.getByRole('button', { name: 'Approve selected (2)' }).click()
    const dialog = page.getByRole('dialog', { name: 'Approve access', exact: true })
    await expectCenteredModal(page, 'Approve access')
    await expect(dialog.locator('.surface-card').getByText(/Project: customer-chat/)).toBeVisible()
    // Concurrent decision after opening the review must not be overwritten.
    state.grants[1].version = 2
    await dialog.getByRole('button', { name: 'Approve access (2)' }).click()
    await expect(dialog.getByRole('status')).toContainText('1 updated · 0 unchanged · 1 failed')
    await expect(dialog.getByText(/list_accounts: precondition_failed/)).toBeVisible()
    expect(state.grants[0].status).toBe('approved')
    expect(state.grants[1].status).toBe('pending')
    await expect(dialog.getByRole('button', { name: 'Approve access (2)' })).toHaveCount(0)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.screenshot({
      path: test.info().outputPath(`bulk-review-${width}.png`),
      fullPage: true,
    })
    await dialog.getByRole('button', { name: 'Close', exact: true }).last().click()
    await expect(page.getByRole('button', { name: 'Approve selected (0)' })).toBeDisabled()
  })

test('team creation uses one write check even when another list is unavailable', async ({
  page,
}) => {
  await fixture(page, 'custom')
  const checks: unknown[] = []
  await page.route('**/api/v1/configuration-access', (route) => {
    const body = route.request().postDataJSON() as {
      checks: { method: string; path: string; body?: unknown }[]
    }
    checks.push(...body.checks.filter((c) => c.method === 'POST' && c.path === '/teams' && c.body))
    return route.fulfill({
      json: { authorizationRevision: 1, allowed: body.checks.map((c) => c.path !== '/projects') },
    })
  })
  await page.goto('/ownership?section=teams')
  await expect(page.getByRole('alert')).toContainText('Saved configuration could not be loaded')
  await page.getByRole('button', { name: 'New team', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByLabel('OIDC issuer', { exact: true })).toBeEnabled()
  await expect(dialog.getByLabel('Group claim value', { exact: true })).toBeEnabled()
  expect(checks).toHaveLength(1)
})

test('an approver can review without downloading team, project, upstream or server lists', async ({
  page,
}) => {
  const state = await fixture(page, 'team')
  state.grants.push({
    virtualServer: 'chat',
    upstream: 'crm',
    tool: 'lookup',
    status: 'pending',
    reason: 'Support',
    version: 1,
  })
  const unrelated: string[] = []
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname
    if (/^\/api\/v1\/(teams|projects|upstreams|virtual-servers)$/.test(path)) unrelated.push(path)
  })
  await page.route('**/api/v1/configuration-access', (route) => {
    const { checks } = route.request().postDataJSON() as {
      checks: { path: string; permission?: string }[]
    }
    return route.fulfill({
      json: {
        authorizationRevision: 1,
        allowed: checks.map(
          (c) => c.path.split('?')[0] === '/tool-grants' && c.permission !== 'tool_grants.request',
        ),
      },
    })
  })
  await page.goto('/ownership?section=access')
  await expect(page).toHaveURL(/\/tool-grants/)
  await page.getByRole('button', { name: 'Review request' }).click()
  await expect(page.getByRole('button', { name: 'Approve', exact: true })).toBeEnabled()
  expect(unrelated).toEqual([])
})

for (const kind of ['team', 'project'] as const) {
  test(`${kind} deletion requires confirmation and preserves the record on conflict`, async ({
    guard,
    page,
  }) => {
    const state = await fixture(page)
    const rows = kind === 'team' ? state.teams : state.projects
    const name = kind === 'team' ? 'CRM owners' : 'Chat'
    const slug = kind === 'team' ? 'crm' : 'chat'
    const endpoint = `/api/v1/${kind}s/${slug}`
    guard.expectRequest('DELETE', endpoint)
    guard.expectHttpError(endpoint, 409)
    guard.expectRequest('DELETE', endpoint)
    if (kind === 'project') rows.push({ slug, name, ownerTeam: 'crm', version: 1 })
    rows.forEach((row) => (row.etag = 'example.1'))
    let requests = 0
    await page.route(`**/api/v1/${kind}s/${slug}`, (route) => {
      expect(route.request().method()).toBe('DELETE')
      expect(route.request().headers()['if-match']).toBe('"example.1"')
      if (++requests === 1)
        return route.fulfill({
          status: 409,
          json: { code: 'in_use', detail: 'Remove or reassign dependencies first.' },
        })
      rows.splice(
        rows.findIndex((row) => row.slug === slug),
        1,
      )
      return route.fulfill({ status: 204 })
    })
    await page.goto('/ownership?section=' + kind + 's')
    const button = page.getByRole('button', { name: `Delete ${kind}`, exact: true })
    if (kind === 'project') {
      await page.getByRole('button', { name: 'Default', exact: true }).click()
      await expect(page.getByRole('button', { name: 'Edit project' })).toBeVisible()
      await expect(button).toHaveCount(0)
      await page
        .getByRole('dialog')
        .getByRole('button', { name: 'Close', exact: true })
        .last()
        .click()
    }
    const item = page.getByRole('button', { name, exact: true })
    await item.click()
    const dialog = page.getByRole('dialog', { name: `Delete ${kind}?`, exact: true })
    await button.click()
    await expect(dialog).toContainText(`${name} (${slug})`)
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    expect(requests).toBe(0)
    await button.click()
    await dialog.getByRole('button', { name: `Delete ${kind}` }).click()
    await expect(page.getByRole('alert')).toContainText('Remove or reassign')
    await button.click()
    await dialog.getByRole('button', { name: `Delete ${kind}` }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(item).toHaveCount(0)
    expect(requests).toBe(2)
  })
}

for (const [action, label, status] of [
  ['Approve', 'Approve access', 'approved'],
  ['Reject', 'Reject requests', 'rejected'],
  ['Revoke', 'Revoke access', 'revoked'],
]) {
  test(`bulk ${action} preserves the reason without repeating grant checks`, async ({
    guard,
    page,
  }) => {
    guard.expectRequest('POST', '/api/v1/tool-grants/bulk')
    const state = await fixture(page, 'team')
    state.grants.push({
      virtualServer: 'chat',
      upstream: 'crm',
      tool: 'get_customer',
      status: status === 'revoked' ? 'approved' : 'pending',
      reason: 'Original request',
      version: 1,
    })
    await page.goto('/tool-grants')
    await page.getByRole('checkbox', { name: 'Select chat crm get_customer' }).check()
    await page.getByRole('button', { name: `${action} selected (1)` }).click()
    const dialog = page.getByRole('dialog', { name: label, exact: true })
    const submit = dialog.getByRole('button', { name: `${label} (1)` })
    const reason = dialog.getByRole('textbox')
    if (status !== 'approved') {
      await reason.fill('   ')
      await expect(submit).toBeDisabled()
      await reason.fill('Policy')
    }
    await typeGrantReason(reason, submit, ' review')
    await submit.click()
    await expect(dialog.getByRole('status')).toContainText('1 updated')
    expect(state.grants[0]).toMatchObject({
      status,
      reason: status === 'approved' ? 'review' : 'Policy review',
    })
  })
}
