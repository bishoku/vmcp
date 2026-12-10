import { render as renderEditor, cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { render } from '../test-utils'
import { api, ApiError, type PluginVersion, type CompositeDraft } from '../api'
import { upstream } from '../connections/fixtures'
import Plugins from './Plugins'
import { UpstreamViews } from './UpstreamViews'
import { CompositeDetails, CompositeEditor } from './CompositeEditor'

const plugin: PluginVersion = {
  id: 'id',
  name: 'customers',
  version: '1.2',
  sha256: 'a'.repeat(64),
  scope: 'tenant',
  enabled: true,
  repository: 'https://git.example/org/project',
  revision: 3,
  settingsRevision: 2,
  sourceCheck: 'go-stateless-c0',
  minPages: 1,
  abi: 'c1',
  bindingEligible: true,
  uploadedBy: { id: 'admin' },
  uploadedAt: '2026-01-01',
  settings: {
    pool: { retainMiB: 0, idleSeconds: 60, lifetimeSeconds: 1800, uses: 10000 },
    memoryMiB: 64,
    calls: 4,
    parallel: 2,
    timeoutMs: 2000,
    bytes: 1024,
  },
  tools: ['account', 'overview'].map((name) => ({
    name,
    dependencies: ['lookup'],
    inputSchema: {},
    outputSchema: {},
  })),
}
const options = { items: [plugin], targets: [{ upstream: 'crm', operations: ['first', 'second'] }] }
const saved: CompositeDraft = {
  enabled: false,
  version: 7,
  sha256: plugin.sha256,
  needsReview: true,
  definition: {
    slug: 'summary',
    name: 'Summary',
    pluginId: 'id',
    tools: [
      {
        name: 'account',
        bindings: [{ dependency: 'lookup', upstream: 'crm', operation: 'removed' }],
      },
    ],
  },
  issues: [{ tool: 'account', dependency: 'lookup', reason: 'Provider configuration changed' }],
  selections: [
    { tool: 'account', server: 'sales', exposed: 'customer', status: 'Composite disabled' },
  ],
}
const change = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } })
beforeEach(() => {
  vi.spyOn(api, 'teams').mockResolvedValue({
    items: [{ slug: 'crm', name: 'CRM', issuer: 'issuer', group: 'owners', version: 1 }],
  })
  vi.spyOn(api, 'plugins').mockResolvedValue({
    items: [plugin],
    defaults: plugin.settings,
    uses: [
      {
        pluginId: 'id',
        upstream: 'summary',
        tool: 'account',
        enabled: true,
        server: 'sales',
        exposed: 'customer',
      },
    ],
  })
  vi.spyOn(api, 'compositeOptions').mockResolvedValue(options)
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})
test('admin can upload a team package with explicit limits', async () => {
  const upload = vi.spyOn(api, 'uploadPlugin').mockResolvedValue(plugin)
  render(
    <MemoryRouter>
      <Plugins />
    </MemoryRouter>,
  )
  await screen.findByText('View version')
  fireEvent.click(screen.getByText('Upload plugin'))
  change(screen.getByLabelText('Repository URL'), plugin.repository)
  change(screen.getByLabelText('Available to'), 'crm')
  fireEvent.click(screen.getByText(/Execution limits and instance pool/))
  change(screen.getByLabelText('Memory (MiB)'), '32')
  const file = new File(['binary'], 'test.vmcp')
  fireEvent.change(screen.getByLabelText(/CLI package \(/), { target: { files: [file] } })
  fireEvent.submit(screen.getByText('Upload package').closest('form')!)
  await waitFor(() =>
    expect(upload).toHaveBeenCalledWith(file, {
      repository: plugin.repository,
      scope: 'team',
      team: 'crm',
      settings: { ...plugin.settings, memoryMiB: 32 },
    }),
  )
})
test('pool overrides distinguish explicit zero from inheritance and survive conflicts', async () => {
  const update = vi
    .spyOn(api, 'updatePlugin')
    .mockRejectedValue(new ApiError(412, 'Reload this version'))
  render(
    <MemoryRouter>
      <Plugins />
    </MemoryRouter>,
  )
  fireEvent.click(await screen.findByText('View version'))
  expect((screen.getByText('Delete version').closest('button') as HTMLButtonElement).disabled).toBe(
    true,
  )
  expect(screen.getByText(/sales \/ customer/)).toBeTruthy()
  expect(screen.queryByLabelText('Memory (MiB)')).toBeNull()
  fireEvent.click(screen.getByText('Edit settings'))
  expect(screen.queryByLabelText(/Instance mode/)).toBeNull()
  const inherit = screen.getByLabelText(/Use the gateway minimum/)
  fireEvent.click(inherit)
  const idle = screen.getByLabelText('Minimum idle instances')
  change(idle, '2')
  expect(screen.getByText(/Warm target: 128 MiB/)).toBeTruthy()
  change(idle, '0')
  change(screen.getByLabelText(/Retained memory/), '32')
  fireEvent.click(screen.getByText('Save version'))
  await screen.findByText('Reload this version')
  expect(update).toHaveBeenCalledWith(
    'id',
    3,
    expect.objectContaining({
      settings: {
        ...plugin.settings,
        pool: { ...plugin.settings.pool, minIdle: 0, retainMiB: 32 },
      },
    }),
  )
  expect(idle).toHaveProperty('value', '0')
  fireEvent.click(inherit)
  expect(screen.queryByLabelText('Minimum idle instances')).toBeNull()
})
test('warm memory estimate uses saved selections and editable per-pod assumptions', async () => {
  render(
    <MemoryRouter>
      <Plugins />
    </MemoryRouter>,
  )
  fireEvent.click(await screen.findByText('Estimate warm memory per gateway pod'))
  change(screen.getByLabelText(/Gateway minimum idle/), '2')
  expect(screen.getByText(/Estimated warm target: 128 MiB/)).toBeTruthy()
  change(screen.getByLabelText(/Pools for customers/), '3')
  change(screen.getByLabelText(/Pod WASM budget/), '256')
  expect(
    screen.getByText(/Estimated warm target: 384 MiB per pod. Exceeds budget by 128 MiB/),
  ).toBeTruthy()
})
test('the same dependency can select different operations per tool, and scope changes clear both', async () => {
  const save = vi.spyOn(api, 'saveComposite').mockRejectedValue(new Error('Review mappings'))
  render(
    <MemoryRouter>
      <CompositeEditor />
    </MemoryRouter>,
  )
  await screen.findByText(/customers · 1.2/)
  change(screen.getByLabelText('Identifier'), 'summary')
  change(screen.getByLabelText('Name'), 'Summary')
  change(screen.getByRole('combobox', { name: 'Plugin version' }), 'id')
  for (const name of ['account', 'overview']) fireEvent.click(screen.getByLabelText(name))
  for (const select of screen.getAllByLabelText(/REST upstream for/)) change(select, 'crm')
  change(screen.getAllByLabelText(/Operation for/)[0], 'first')
  expect(screen.getByRole('button', { name: 'Save' })).toHaveProperty('disabled', true)
  change(screen.getAllByLabelText(/Operation for/)[1], 'second')
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Review mappings')
  expect(save.mock.calls[0][0].tools.map((t) => t.bindings[0].operation)).toEqual([
    'first',
    'second',
  ])
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  change(screen.getByLabelText(/Owner scope/), 'crm')
  await waitFor(() =>
    expect(api.compositeOptions).toHaveBeenLastCalledWith('', 'crm', expect.any(AbortSignal)),
  )
  expect(screen.queryByLabelText('account')).toBeNull()
})
test('review identifies stale operations and aliases, activation and replacement use saved revisions', async () => {
  const parent = {
    ...upstream,
    slug: 'summary',
    kind: 'composite_rest' as const,
    transport: 'none' as const,
  }
  vi.spyOn(api, 'getUpstream').mockResolvedValue(parent)
  vi.spyOn(api, 'getCompositeDraft').mockResolvedValue(saved)
  const patch = vi.spyOn(api, 'patchUpstream').mockRejectedValue(new Error('Activation conflict'))
  const save = vi.spyOn(api, 'saveComposite').mockRejectedValue(new Error('Mapping conflict'))
  render(
    <MemoryRouter>
      <UpstreamViews slug={parent.slug} history={false} create={false}>
        <CompositeDetails upstream={parent} />
      </UpstreamViews>
    </MemoryRouter>,
  )
  fireEvent.click(await screen.findByRole('link', { name: 'Tools' }))
  await screen.findByText('Provider configuration changed')
  expect(screen.getByText('sales / customer')).toBeTruthy()
  const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValue(true)
  fireEvent.click(await screen.findByText('Edit upstream'))
  const toggle = screen.getByRole('switch', { name: 'Enabled' })
  fireEvent.click(toggle)
  expect(patch).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(confirm).toHaveBeenCalled())
  expect(patch).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Activation conflict')
  expect(patch).toHaveBeenCalledWith('summary', { enabled: true }, 7)
  fireEvent.click(toggle)
  await screen.findByText('removed (unavailable)')
  expect(screen.getByRole('button', { name: 'Save' })).toHaveProperty('disabled', true)
  change(screen.getByLabelText(/Operation for/), 'first')
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Mapping conflict')
  expect(save).toHaveBeenCalledWith(expect.objectContaining({ slug: 'summary' }), 7)
})

test('version links preserve inventory filters and missing versions never open the uploader', async () => {
  const first = render(
    <MemoryRouter initialEntries={['/plugins?q=customers&status=enabled']}>
      <Plugins />
    </MemoryRouter>,
  )
  const link = await screen.findByRole('link', { name: 'View customers 1.2' })
  expect(link.getAttribute('href')).toBe('/plugins/versions/id?q=customers&status=enabled')
  fireEvent.click(link)
  expect(screen.getByRole('link', { name: 'Edit settings' }).getAttribute('href')).toContain(
    '/versions/id/edit',
  )
  fireEvent.click(screen.getByText('All plugin versions'))
  expect(screen.getByLabelText('Search versions')).toHaveProperty('value', 'customers')
  first.unmount()
  render(
    <MemoryRouter initialEntries={['/plugins/versions/missing/edit']}>
      <Plugins />
    </MemoryRouter>,
  )
  await screen.findByText(/This version is unavailable/)
  expect(screen.queryByLabelText('Repository URL')).toBeNull()
})

test('disabling is confirmed and saved first, a failed mapping can retry with the new revision', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValue(true)
  const patch = vi
    .spyOn(api, 'patchUpstream')
    .mockResolvedValue({ ...upstream, enabled: false, version: 8 })
  const save = vi.spyOn(api, 'saveComposite').mockRejectedValue(new Error('Mapping conflict'))
  const initial = { ...saved, enabled: true }
  const partial = vi.fn()
  const view = (d: CompositeDraft) => (
    <MemoryRouter>
      <CompositeEditor saved={d} canToggle onPartial={partial} />
    </MemoryRouter>
  )
  const { rerender } = renderEditor(view(initial))
  await screen.findByText('removed (unavailable)')
  change(screen.getByLabelText(/Operation for/), 'first')
  fireEvent.click(screen.getByRole('switch', { name: 'Enabled' }))
  const submit = screen.getByRole('button', { name: 'Save' })
  fireEvent.click(submit)
  await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1))
  expect(patch).not.toHaveBeenCalled()
  expect(save).not.toHaveBeenCalled()
  fireEvent.click(submit)
  await screen.findByText('Availability saved. Mapping conflict')
  expect(patch).toHaveBeenCalledWith('summary', { enabled: false }, 7)
  expect(save).toHaveBeenCalledWith(expect.anything(), 8)
  rerender(view(partial.mock.calls[0][0]))
  fireEvent.click(submit)
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2))
  expect(save).toHaveBeenLastCalledWith(expect.anything(), 8)
  expect(patch).toHaveBeenCalledTimes(1)
})

test('activation failure keeps saved mappings and retries only activation', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const patch = vi.spyOn(api, 'patchUpstream').mockRejectedValue(new Error('Activation conflict'))
  const next = { ...saved, version: 8, needsReview: false }
  const save = vi.spyOn(api, 'saveComposite').mockResolvedValue(next)
  const partial = vi.fn()
  const view = (d: CompositeDraft) => (
    <MemoryRouter>
      <CompositeEditor saved={d} canToggle onPartial={partial} />
    </MemoryRouter>
  )
  const { rerender } = renderEditor(view(saved))
  await screen.findByText('removed (unavailable)')
  change(screen.getByLabelText(/Operation for/), 'first')
  fireEvent.click(screen.getByRole('switch', { name: 'Enabled' }))
  const submit = screen.getByRole('button', { name: 'Save' })
  fireEvent.click(submit)
  await screen.findByText('Mappings saved. Activation conflict')
  expect(patch).toHaveBeenCalledWith('summary', { enabled: true }, 8)
  rerender(view(partial.mock.calls[0][0]))
  fireEvent.click(submit)
  await waitFor(() => expect(patch).toHaveBeenCalledTimes(2))
  expect(save).toHaveBeenCalledTimes(1)
})

test('deleting an unused version requires confirmation and its revision', async () => {
  vi.mocked(api.plugins).mockResolvedValue({ items: [plugin], defaults: plugin.settings, uses: [] })
  const remove = vi.spyOn(api, 'deletePlugin').mockResolvedValue(undefined)
  render(
    <MemoryRouter>
      <Plugins />
    </MemoryRouter>,
  )
  fireEvent.click(await screen.findByText('View version'))
  const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
  fireEvent.click(screen.getByText('Delete version'))
  expect(confirm).toHaveBeenCalledOnce()
  expect(remove).not.toHaveBeenCalled()
  fireEvent.click(screen.getByText('Delete version'))
  await waitFor(() => expect(remove).toHaveBeenCalledWith(plugin.id, plugin.revision))
})
