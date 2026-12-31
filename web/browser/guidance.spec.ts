import { virtualSection } from './editor-section'
import { configurationFixture } from './configuration-fixtures'
import { auditSettings } from './audit-fixtures'
import { expect, test } from './guarded-test'
import { server, upstream } from '../src/connections/fixtures'
for (const width of [1440, 390])
  test(`guidance draft, preview and save at ${width}px`, async ({ guard, page }) => {
    guard.expectHttpError('/api/v1/me', 401)
    guard.expectRequest('PATCH', '/api/v1/virtual-servers/demo')
    await page.setViewportSize({ width, height: 900 })
    const writes: Record<string, unknown>[] = []
    const guidance = {
      instructions: 'Start here',
      resources: [],
      prompts: [],
      toolReferences: [],
    }
    await page.route('**/auth/config', (r) => r.fulfill({ json: { oidc: false } }))
    await page.route('**/api/v1/**', (r) => {
      const capability = configurationFixture(r, 'administrator')
      if (capability) return capability

      if (new URL(r.request().url()).pathname.endsWith('/audit-settings'))
        return r.fulfill({ json: auditSettings })

      const req = r.request(),
        path = new URL(req.url()).pathname
      if (path.endsWith('/me'))
        return r.fulfill({
          status: req.headers().authorization ? 200 : 401,
          json: { role: 'admin', name: 'Tester' },
        })
      if (req.method() === 'PATCH') {
        writes.push(req.postDataJSON())
        return r.fulfill({
          json: { ...server, ...req.postDataJSON(), version: server.version + 1 },
        })
      }
      if (path.endsWith('/virtual-servers'))
        return r.fulfill({ json: { items: [{ ...server, hasGuidance: true }] } })
      if (path.endsWith(`/virtual-servers/${server.slug}`))
        return r.fulfill({ json: { ...server, hasGuidance: true, guidance } })
      if (path === '/api/v1/upstreams/' + upstream.slug) return r.fulfill({ json: upstream })
      if (path.endsWith('/upstreams')) return r.fulfill({ json: { items: [upstream] } })
      if (path.endsWith('/tools'))
        return r.fulfill({ json: { items: [{ name: 'lookup', description: 'Find customer' }] } })
      if (path.endsWith('/catalog'))
        return r.fulfill({
          json: {
            resources: [],
            resourceTemplates: [],
            prompts: [],
            capabilities: {},
            instructions: 'Remote guide',
          },
        })
      return r.fulfill({ json: { items: [] } })
    })
    await page.goto(`/virtual-servers/${server.slug}/edit`)
    await page.getByLabel('Admin token').fill('test')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await virtualSection(page, 'guidance')
    await expect(page.getByText('Start here', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Edit instructions' }).click()
    const instructions = page.getByRole('dialog', { name: 'Server instructions' })
    await instructions.getByLabel('Insert tool').selectOption('0')
    await instructions.getByRole('button', { name: 'Cancel' }).click()
    await page.getByRole('button', { name: 'Discard changes' }).click()
    await expect(page.getByText('Advanced · Tool references (0)')).toBeVisible()
    await page.getByRole('button', { name: 'Add resource', exact: true }).click()
    const item = page.getByRole('dialog', { name: 'Add resource', exact: true })
    await item.getByLabel('Identifier', { exact: true }).fill('workflow-guide')
    await item.getByLabel('Title', { exact: true }).fill('Workflow guide')
    const content = item
    await content
      .getByRole('textbox', { name: 'Resource content', exact: true })
      .fill('Detailed instructions. '.repeat(80))
    await item.getByLabel('Insert tool').selectOption('0')
    await content.getByRole('tab', { name: 'Agent preview', exact: true }).click()
    await expect(content.locator('pre')).toContainText('lookup')
    await page.screenshot({
      path: test.info().outputPath(`resource-preview-${width}.png`),
      animations: 'disabled',
    })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    expect(writes).toHaveLength(0)

    await item.getByRole('button', { name: 'Apply to draft', exact: true }).click()
    await expect(page.getByText('Workflow guide', { exact: true })).toBeVisible()
    await page.getByText('Advanced · Tool references (1)').click()
    await page.getByRole('button', { name: 'Add tool reference' }).click()
    await page.getByRole('button', { name: 'Rename tool2' }).click()
    const newKey = page.getByLabel('New name', { exact: true })
    await newKey.fill('tool1')
    await expect(page.getByRole('button', { name: 'Apply name' })).toBeDisabled()
    await newKey.fill('spare')
    await page.getByRole('button', { name: 'Apply name' }).click()
    await page.getByRole('button', { name: 'Remove reference spare' }).click()
    await page.getByRole('button', { name: 'Prompts (0)' }).click()
    await page.getByRole('button', { name: 'Add prompt', exact: true }).click()
    const prompt = page.getByRole('dialog', { name: 'Add prompt', exact: true })
    await page.screenshot({
      animations: 'disabled',
      path: test.info().outputPath('definition-' + width + '.png'),
    })
    const [cancel, apply] = await prompt
      .getByRole('button', { name: /^(Cancel|Apply to draft)$/ })
      .evaluateAll((buttons) => buttons.map((b) => b.getBoundingClientRect().toJSON()))
    expect(apply.x).toBeGreaterThan(cancel.x + cancel.width)
    expect(apply.y).toBe(cancel.y)
    await prompt.getByLabel('Identifier', { exact: true }).fill('triage')
    await prompt.getByRole('button', { name: 'Add argument', exact: true }).click()
    await prompt.getByLabel('Argument name', { exact: true }).fill('topic')
    await prompt.getByLabel('Required argument', { exact: true }).check()
    await expect(prompt.getByRole('combobox', { name: /role/i })).toHaveCount(0)
    const message = prompt.getByRole('textbox', { name: 'Prompt message', exact: true })
    await message.fill('Use ')
    await prompt.getByLabel('Insert tool').selectOption('0')
    await message.press('End')
    await message.pressSequentially(' for ')
    await prompt.getByLabel('Insert argument').selectOption('topic')
    await message.press('End')
    await message.pressSequentially(' ')
    await prompt
      .getByLabel('Insert resource')
      .selectOption('vmcp://guidance/resource/workflow-guide')
    await prompt.getByRole('button', { name: 'Add argument' }).click()
    const names = prompt.getByLabel('Argument name', { exact: true })
    await names.nth(1).fill('topic')
    await expect(names.first()).not.toBeEditable()
    await expect(names.nth(1)).toBeEditable()
    await names.nth(1).fill('extra')
    await prompt.getByRole('button', { name: 'Remove argument' }).nth(1).click()
    const original = await message.inputValue()
    await prompt.getByRole('button', { name: 'Add conversation example' }).click()
    const role = (n: number) => prompt.getByLabel('Message ' + n + ' role', { exact: true })
    const text = (n: number) => prompt.getByLabel('Message ' + n, { exact: true })
    const actions = (n: number) => prompt.getByRole('group', { name: 'Message ' + n + ' actions' })
    await expect(role(1)).toHaveValue('user')
    await expect(role(2)).toHaveValue('assistant')
    await expect(text(3)).toHaveValue(original)
    await text(1).fill('Review order 123')
    await text(2).fill('Order 123 is ready.')
    await actions(2).scrollIntoViewIfNeeded()
    const rects = await actions(2)
      .getByRole('button')
      .evaluateAll((buttons) => buttons.map((b) => b.getBoundingClientRect().toJSON()))
    expect(rects).toHaveLength(3)
    expect(rects.every((r) => r.y === rects[0].y && r.height === rects[0].height)).toBe(true)
    expect(rects[1].left).toBeGreaterThan(rects[0].right)
    expect(rects[2].left).toBeGreaterThan(rects[1].right)
    expect(await prompt.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await page.screenshot({ path: test.info().outputPath('messages-' + width + '.png') })
    await actions(2).getByRole('button', { name: 'Move down' }).click()
    await expect(prompt.getByText(/last message is an assistant/)).toBeVisible()
    await expect(text(3)).toHaveValue('Order 123 is ready.')
    await actions(3).getByRole('button', { name: 'Move up' }).click()
    await prompt.getByRole('tab', { name: 'Definition' }).press('ArrowRight')
    await prompt.getByLabel('topic', { exact: true }).fill('Acme')
    await expect(prompt.locator('pre')).toHaveText([
      'Review order 123',
      'Order 123 is ready.',
      /for Acme/,
    ])
    await page.screenshot({
      path: test.info().outputPath('conversation-preview-' + width + '.png'),
    })
    await prompt.getByRole('tab', { name: 'Agent preview' }).press('ArrowLeft')
    for (const n of [2, 1]) await actions(n).getByRole('button', { name: 'Remove message' }).click()
    await expect(message).toHaveValue(original)
    await expect(prompt.getByRole('combobox', { name: /role/i })).toHaveCount(0)
    await message.scrollIntoViewIfNeeded()
    await page.screenshot({ path: test.info().outputPath('simple-' + width + '.png') })
    await prompt.getByRole('tab', { name: 'Agent preview', exact: true }).click()
    await prompt.getByLabel('topic', { exact: true }).fill('Acme')
    await expect(prompt.locator('pre')).toContainText('for Acme')
    await prompt.getByRole('button', { name: 'Apply to draft', exact: true }).click()
    await expect(page.getByLabel('Upstream source')).toHaveCount(0)
    await page.getByRole('button', { name: 'Duplicate' }).click()
    await expect(prompt.getByLabel('Identifier', { exact: true })).toHaveValue('triage-copy')
    await prompt.getByRole('button', { name: 'Cancel' }).click()
    await page.getByRole('button', { name: 'Agent preview' }).click()
    const preview = page.getByRole('dialog', { name: 'Agent preview' })
    await expect(preview.getByText('vmcp_local__triage')).toBeVisible()
    await expect(preview.getByText('vmcp://guidance/resource/workflow-guide')).toBeVisible()
    await preview.getByRole('button', { name: 'Done' }).click()
    expect(writes).toHaveLength(0)
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect.poll(() => writes.length).toBe(1)
    expect(writes[0].guidance).toMatchObject({
      instructions: guidance.instructions,
      toolReferences: [{ key: 'tool1', upstream: 'alpha', tool: 'lookup' }],
      resources: [{ name: 'workflow-guide', enabled: true }],
      prompts: [
        {
          name: 'triage',
          messages: [
            {
              role: 'user',
              text: 'Use {{tool:tool1}} for {{arg:topic}} vmcp://guidance/resource/workflow-guide',
            },
          ],
        },
      ],
    })
  })
