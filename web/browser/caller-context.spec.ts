import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect, test } from './guarded-test'
import { upstream } from '../src/connections/fixtures'
for (const kind of ['rest', 'mcp'] as const)
  for (const width of [390, 1440])
    test(`caller context ${kind} save and reload at ${width}px`, async ({ guard, page }) => {
      guard.expectRequest('PATCH', '/api/v1/upstreams/context')
      await page.setViewportSize({ width, height: 900 })
      let saved = {
        ...upstream,
        slug: 'context',
        name: 'Context',
        kind,
        rest: {
          auth: { type: 'none' },
          forwardIdentity: false,
          requireIdentity: false,
          allowInsecureHttp: false,
          timeoutSeconds: 30,
          operations: [],
        },
      } as Record<string, unknown>
      const writes: Record<string, unknown>[] = []
      await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
      await page.route('**/api/v1/**', (r) => {
        const capability = configurationFixture(r, 'administrator')
        if (capability) return capability

        const req = r.request(),
          path = new URL(req.url()).pathname
        if (path.endsWith('/audit-settings')) return r.fulfill({ json: auditSettings })
        if (path.endsWith('/me')) return r.fulfill({ json: { role: 'admin', name: 'Tester' } })
        if (path.endsWith('/upstreams/context') && req.method() === 'PATCH') {
          const body = req.postDataJSON()
          writes.push(body)
          saved = { ...saved, ...body, version: 2 }
          return r.fulfill({ json: saved })
        }
        if (path.endsWith('/upstreams/context')) return r.fulfill({ json: saved })
        if (path === '/api/v1/upstreams/' + saved.slug) return r.fulfill({ json: saved })
        if (path.endsWith('/upstreams')) return r.fulfill({ json: { items: [saved] } })
        if (path.endsWith('/catalog'))
          return r.fulfill({
            json: { resources: [], resourceTemplates: [], prompts: [], capabilities: {} },
          })
        return r.fulfill({ json: { items: [] } })
      })
      await page.goto('/upstreams/context')
      await page.getByRole('button', { name: 'Edit upstream', exact: true }).click()
      await page.locator('summary').filter({ hasText: 'Metadata & header mappings' }).click()
      await page.getByLabel('Forward caller context', { exact: true }).check()
      await page.getByLabel('Metadata namespace', { exact: true }).fill('com.bank/caller-context')
      const panel = page.getByRole('region', { name: 'Caller context' })
      const spacing = await panel.evaluate(
        (el) =>
          el.getBoundingClientRect().top -
          el.previousElementSibling!.getBoundingClientRect().bottom,
      )
      expect(spacing).toBeGreaterThan(0)
      await panel.getByRole('button', { name: 'Configure fields (0)' }).click()
      const modal = page.getByRole('dialog', { name: 'Configure context fields' })
      await page.getByRole('button', { name: 'Add context field', exact: true }).click()
      await page.getByLabel('Context field 1', { exact: true }).fill('token')
      if (kind === 'rest') {
        await page.getByLabel('Context header 1', { exact: true }).fill('Authorization')
        await page.getByLabel('Bearer prefix for field 1', { exact: true }).check()
      }
      await page.getByLabel('Require context field 1', { exact: true }).check()
      await modal.getByRole('button', { name: 'Add context field' }).click()
      const nextField = modal.getByLabel('Context field 2', { exact: true })
      await nextField.fill('channelCode')
      if (kind === 'rest') await modal.getByLabel('Context header 2').fill('X-Channel')
      const removeField = modal.getByRole('button', { name: 'Remove context field 2' })
      if (width === 1440) {
        const field = (await nextField.boundingBox())!
        const action = (await removeField.boundingBox())!
        expect(Math.abs(field.y + field.height / 2 - action.y - action.height / 2)).toBeLessThan(5)
      }
      expect(await modal.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
      await modal.screenshot({ path: test.info().outputPath('context.png') })
      await removeField.click()
      await page.getByRole('button', { name: 'Cancel', exact: true }).last().click()
      await expect(nextField).toHaveValue('channelCode')
      await removeField.click()
      await page.getByRole('button', { name: 'Remove field', exact: true }).click()
      await expect(nextField).toHaveCount(0)
      await modal.getByRole('button', { name: 'Use fields' }).click()
      await panel.getByRole('button', { name: 'Remove namespace 1' }).click()
      await expect(page.getByText('Remove namespace?', { exact: true })).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(panel.getByText('token', { exact: true })).toBeVisible()
      await page.getByRole('button', { name: 'Add namespace' }).click()
      const second = page.getByRole('group', { name: 'Namespace 2' })
      await second.getByLabel('Metadata namespace 2').fill('acme/organization')
      await second.getByRole('button', { name: 'Configure fields (0)' }).click()
      await modal.getByRole('button', { name: 'Add context field' }).click()
      await modal.getByLabel('Context field 1', { exact: true }).fill('token')
      if (kind === 'rest') await modal.getByLabel('Context header 1').fill('X-Org')
      await modal.getByRole('button', { name: 'Use fields' }).click()
      await panel.screenshot({ path: test.info().outputPath('summary.png') })
      expect(writes).toHaveLength(0)
      await page.getByRole('button', { name: 'Save', exact: true }).click()
      await expect.poll(() => writes.length).toBe(1)
      expect(writes[0]).toMatchObject({
        callerContext: {
          enabled: true,
          namespaces: [
            {
              metaKey: 'com.bank/caller-context',
              fields: [
                {
                  name: 'token',
                  required: true,
                  ...(kind === 'rest' ? { header: 'Authorization', bearer: true } : {}),
                },
              ],
            },
            {
              metaKey: 'acme/organization',
              fields: [{ name: 'token', ...(kind === 'rest' ? { header: 'X-Org' } : {}) }],
            },
          ],
        },
      })
      await page.reload()
      await expect(second.getByLabel('Metadata namespace 2')).toHaveValue('acme/organization')
      const first = page.getByRole('group', { name: 'Namespace 1' })
      await expect(first.getByText('token', { exact: true })).toBeVisible()
      await expect(first.getByRole('button', { name: /Configure fields/ })).toHaveCount(0)
      if (kind === 'rest')
        await expect(first.getByText('Authorization', { exact: true })).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      await page.getByRole('region', { name: 'Caller context' }).scrollIntoViewIfNeeded()
      await page.screenshot({ path: test.info().outputPath(`caller-context-${kind}-${width}.png`) })
    })
