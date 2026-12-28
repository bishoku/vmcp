import { test, expect } from '@playwright/test'
import { virtualSection } from './editor-section'
import { server, upstream, key, binding } from '../src/connections/fixtures'
const lists: Record<string, object> = {
  '/upstreams': upstream,
  '/virtual-servers': server,
  '/agent-keys': key,
  '/identity-bindings': binding,
  '/admin-tokens': { ...key, role: 'viewer' },
}
for (const screen of [
  'virtual-servers/new',
  'virtual-servers/demo/edit',
  'virtual-servers',
  'upstreams',
  'agent-keys',
  'identities',
  'settings',
]) {
  test('permission traffic ' + screen, async ({ page }) => {
    let summaries = 0,
      resolutions = 0,
      posts = 0,
      metadataLookups = 0,
      tools = 0,
      catalogs = 0
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: true } }))
    await page.route('**/api/v1/**', (r) => {
      const path = new URL(r.request().url()).pathname.slice(7)
      if (path === '/me')
        return r.fulfill({
          json: { name: 'Admin', role: 'admin', via: 'oidc', permissionDiscovery: true },
        })
      if (path === '/me/permissions') {
        summaries++
        const names = [
          'certificates',
          'upstreams',
          'virtual_servers',
          'agent_keys',
          'identity_bindings',
          'control_tokens',
          'teams',
          'projects',
          'tool_grants',
          'platform',
          'config',
          'omni',
          'tool_catalog',
          'invocation_security',
        ]
        return r.fulfill({
          json: {
            authorizationRevision: 1,
            readable: {
              ...Object.fromEntries(names.map((n) => [n, true])),
              plugins: true,
              audit: false,
              admission: false,
            },
            permissions: Object.fromEntries(
              names.map((n) => [n, ['read', 'create', 'update', 'delete']]),
            ),
          },
        })
      }
      if (path === '/me/permissions/resolve') {
        resolutions++
        const { targets, actions } = r.request().postDataJSON()
        return r.fulfill({
          json: {
            authorizationRevision: 1,
            readable: {},
            permissions: Object.fromEntries(targets.map((t: string) => [t, actions])),
          },
        })
      }
      if (path === '/configuration-access') {
        posts++
        return r.fulfill({
          json: {
            authorizationRevision: 1,
            allowed: r
              .request()
              .postDataJSON()
              .checks.map(
                (c: { path: string }) =>
                  !['/audit-settings', '/admission-settings'].includes(c.path),
              ),
          },
        })
      }
      if (path.endsWith('/catalog')) catalogs++
      if (path.endsWith('/catalog'))
        return r.fulfill({
          json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
        })
      if (path === '/tool-catalog/metadata-requirements') metadataLookups++
      if (path.endsWith('/tools')) tools++
      if (path === '/virtual-servers/demo') return r.fulfill({ json: server })
      const item = lists[path]
      return r.fulfill({
        json: {
          items: item
            ? Array.from({ length: 200 }, (_, i) => (i ? { ...item, slug: 'item-' + i } : item))
            : [],
        },
      })
    })
    await page.goto('/' + screen)
    await page.waitForLoadState('networkidle')
    expect(tools).toBe(0)
    if (screen.endsWith('/edit')) {
      await virtualSection(page, 'capabilities')
      const configure = page.getByRole('button', { name: 'Configure alpha/lookup', exact: true })
      expect(tools).toBe(0)
      await configure.click()
      await expect.poll(() => tools).toBe(1)
      await configure.click()
      await configure.click()
      await page.waitForLoadState('networkidle')
    }
    expect(metadataLookups).toBe(screen.endsWith('/edit') ? 1 : 0)
    console.log({ screen, summaries, resolutions, posts, tools, catalogs })
    await expect(page.getByText('Unexpected Application Error!')).toHaveCount(0)
    expect(errors).toEqual([])
    expect(summaries).toBe(1)
    const budgets: Record<string, number> = {
      'virtual-servers/new': 2,
      'virtual-servers/demo/edit': 5,
      'virtual-servers': 2,
      upstreams: 2,
      'agent-keys': 4,
      identities: 4,
      settings: 6,
    }
    expect(summaries + resolutions + posts).toBeLessThanOrEqual(budgets[screen])
    expect(catalogs).toBe(screen.endsWith('/edit') ? 1 : 0)
    expect(tools).toBe(screen.endsWith('/edit') ? 1 : 0)
  })
}
