import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { render } from '../test-utils'
import { api, ApiError, type PluginVersion, type CompositeDraft } from '../api'
import { upstream } from '../connections/fixtures'
import Plugins from './Plugins'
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
  await screen.findByText('Manage version')
  fireEvent.click(screen.getByText('Upload plugin'))
  change(screen.getByLabelText('Repository URL'), plugin.repository)
  change(screen.getByLabelText(/Owner scope/), 'crm')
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
  fireEvent.click(await screen.findByText('Manage version'))
  expect(screen.getByText(/sales \/ customer/)).toBeTruthy()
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
  change(screen.getByLabelText(/Plugin version/), 'id')
  for (const name of ['account', 'overview']) fireEvent.click(screen.getByLabelText(name))
  for (const select of screen.getAllByLabelText(/REST upstream for/)) change(select, 'crm')
  change(screen.getAllByLabelText(/Operation for/)[0], 'first')
  expect(screen.getByText('Create composite')).toHaveProperty('disabled', true)
  change(screen.getAllByLabelText(/Operation for/)[1], 'second')
  fireEvent.click(screen.getByText('Create composite'))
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
      <CompositeDetails upstream={parent} />
    </MemoryRouter>,
  )
  await screen.findByText('Provider configuration changed')
  expect(screen.getByText('sales / customer')).toBeTruthy()
  fireEvent.click(screen.getByText('Enable upstream'))
  await screen.findByText('Activation conflict')
  expect(patch).toHaveBeenCalledWith('summary', { enabled: true }, 7)
  fireEvent.click(screen.getByText('Edit mappings'))
  await screen.findByText('removed (unavailable)')
  expect(screen.getByText('Save and pin mappings')).toHaveProperty('disabled', true)
  change(screen.getByLabelText(/Operation for/), 'first')
  fireEvent.click(screen.getByText('Save and pin mappings'))
  await screen.findByText('Mapping conflict')
  expect(save).toHaveBeenCalledWith(expect.objectContaining({ slug: 'summary' }), 7)
})
