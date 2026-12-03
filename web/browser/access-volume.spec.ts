import { test, expect } from '@playwright/test'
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
    let posts = 0,
      tools = 0,
      catalogs = 0
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: true } }))
    await page.route('**/api/v1/**', (r) => {
      const path = new URL(r.request().url()).pathname.slice(7)
      if (path === '/me') return r.fulfill({ json: { name: 'Admin', role: 'admin', via: 'oidc' } })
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
    console.log({ screen, posts, tools, catalogs })
    await expect(page.getByText('Unexpected Application Error!')).toHaveCount(0)
    expect(errors).toEqual([])
    expect(posts).toBeGreaterThan(0)
    const budgets: Record<string, number> = {
      'virtual-servers/new': 6,
      'virtual-servers/demo/edit': 8,
      'virtual-servers': 5,
      upstreams: 5,
      'agent-keys': 8,
      identities: 8,
      settings: 11,
    }
    expect(posts).toBeLessThanOrEqual(budgets[screen])
    expect(catalogs).toBe(screen.endsWith('/edit') ? 1 : 0)
    expect(tools).toBe(screen.endsWith('/edit') ? 1 : 0)
  })
}
