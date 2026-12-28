import { render } from '../test-utils'
import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { api, type Upstream, type VirtualServer } from '../api'
import VirtualServerEditor from './VirtualServerEditor'
import VirtualServers from './VirtualServers'
import { MemoryRouter } from 'react-router-dom'

const server: VirtualServer = {
  slug: 'demo',
  name: 'Demo server',
  description: '',
  version: 7,
  enabled: true,
  authRequired: true,
  endpoint: '/mcp/v1/virtual/demo',
  policy: { default: 'allow', tools: { first: 'deny', second: 'read_only' } },
  tools: [
    {
      upstream: 'alpha',
      tool: 'one',
      alias: 'first',
      exposedName: 'first',
      upstreamDescription: '',
      descriptionDrift: false,
      orphaned: false,
    },
    {
      upstream: 'alpha',
      tool: 'two',
      alias: 'second',
      exposedName: 'second',
      upstreamDescription: '',
      descriptionDrift: false,
      orphaned: false,
    },
  ],
}
beforeEach(() => {
  vi.stubGlobal(
    'matchMedia',
    vi.fn(() => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() })),
  )
  vi.spyOn(api, 'metadataRequirements').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'listVirtualServers').mockResolvedValue([server])
  vi.spyOn(api, 'getVirtualServer').mockResolvedValue(server)
  vi.spyOn(api, 'listUpstreams').mockResolvedValue([{ slug: 'alpha', name: 'Alpha' }] as Upstream[])
  vi.spyOn(api, 'toolCatalog').mockResolvedValue([])
  vi.spyOn(api, 'listTools').mockResolvedValue([{ name: 'one' }, { name: 'two' }])
  vi.spyOn(api, 'listCatalog').mockResolvedValue({
    resources: [],
    resourceTemplates: [],
    prompts: [],
    capabilities: {},
  })
  vi.spyOn(api, 'patchVirtualServer').mockResolvedValue(server)
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
})
async function open() {
  render(
    <MemoryRouter>
      <VirtualServerEditor initialSelection="demo" />
    </MemoryRouter>,
  )
  fireEvent.click(await screen.findByRole('tab', { name: 'All sections' }))
  fireEvent.click(await screen.findByLabelText('Configure alpha/one'))
  const second = screen.queryByLabelText('Configure alpha/two')
  if (second) fireEvent.click(second)
}
async function save() {
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(api.patchVirtualServer).toHaveBeenCalledTimes(1))
  return vi.mocked(api.patchVirtualServer).mock.calls[0]
}
test('renaming and clearing aliases preserve deny/read-only policies and the original version', async () => {
  await open()
  fireEvent.change(screen.getByLabelText('Alias for alpha/one'), { target: { value: 'renamed' } })
  fireEvent.change(screen.getByLabelText('Alias for alpha/two'), { target: { value: '' } })
  const [slug, body, version] = await save()
  expect(slug).toBe('demo')
  expect(version).toBe(7)
  expect(body.policy).toEqual({
    default: 'allow',
    tools: { renamed: 'deny', alpha__two: 'read_only' },
  })
})
test('temporary duplicates block saving and swapping aliases keeps policies with their tools', async () => {
  await open()
  fireEvent.change(screen.getByLabelText('Alias for alpha/one'), { target: { value: 'second' } })
  expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true)
  fireEvent.change(screen.getByLabelText('Alias for alpha/two'), { target: { value: 'first' } })
  const [, body] = await save()
  expect(body.policy).toEqual({ default: 'allow', tools: { second: 'deny', first: 'read_only' } })
})
test('removing a selection removes its obsolete policy from the saved configuration', async () => {
  await open()
  fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0])
  const [, body] = await save()
  expect(body.tools).toHaveLength(1)
  expect(body.policy).toEqual({ default: 'allow', tools: { second: 'read_only' } })
})
test('shows and copies the configured public gateway endpoint', async () => {
  vi.stubEnv('VITE_PUBLIC_GATEWAY_URL', 'http://localhost:8800')
  const copy = vi.fn().mockResolvedValue(undefined)
  const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: copy } })
  try {
    await open()
    expect(screen.getByText('http://localhost:8800/mcp/v1/virtual/demo')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Copy endpoint' }))
    expect(copy).toHaveBeenCalledWith('http://localhost:8800/mcp/v1/virtual/demo')
  } finally {
    if (original) Object.defineProperty(navigator, 'clipboard', original)
    else Reflect.deleteProperty(navigator, 'clipboard')
  }
})
test('without public gateway configuration only a path is shown and endpoint copying is disabled', async () => {
  vi.stubEnv('VITE_PUBLIC_GATEWAY_URL', '')
  await open()
  expect(screen.getByText('/mcp/v1/virtual/demo')).toBeTruthy()
  expect(screen.getByText(/Public gateway URL is not configured/).textContent).toContain(
    'not configured',
  )
  expect(
    (screen.getByRole('button', { name: 'Copy endpoint' }) as HTMLButtonElement).disabled,
  ).toBe(true)
})
test('failed stale save retains edits until explicit reload, then uses the latest version', async () => {
  const { ApiError } = await import('../api')
  vi.mocked(api.patchVirtualServer).mockRejectedValueOnce(
    new ApiError(412, 'This item changed in another session.'),
  )
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
  await open()
  fireEvent.change(screen.getByLabelText('Alias for alpha/one'), {
    target: { value: 'unsaved-alias' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  const reload = await screen.findByText('Reload latest and discard draft')
  expect((screen.getByLabelText('Alias for alpha/one') as HTMLInputElement).value).toBe(
    'unsaved-alias',
  )
  vi.mocked(api.getVirtualServer).mockResolvedValue({ ...server, version: 8 })
  fireEvent.click(reload)
  await waitFor(() =>
    expect((screen.getByLabelText('Alias for alpha/one') as HTMLInputElement).value).toBe('first'),
  )
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(screen.getByRole('button', { name: 'Save' })).toHaveProperty('disabled', true)
  fireEvent.change(screen.getByRole('textbox', { name: 'Description' }), {
    target: { value: 'Updated description' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(api.patchVirtualServer).toHaveBeenCalledTimes(2))
  expect(vi.mocked(api.patchVirtualServer).mock.calls[1][2]).toBe(8)
})
test('the virtual server inventory does not depend on upstream discovery', async () => {
  vi.mocked(api.listUpstreams).mockRejectedValue(new Error('catalog offline'))
  render(
    <MemoryRouter>
      <VirtualServers />
    </MemoryRouter>,
  )
  expect(await screen.findByRole('link', { name: 'Demo server' })).toBeTruthy()
  expect(api.listUpstreams).not.toHaveBeenCalled()
  expect(screen.getByRole('article', { name: 'Demo server' })).toBeTruthy()
})
test('successful save announces the saved server without retaining a dirty draft', async () => {
  await open()
  expect(screen.getByRole('button', { name: 'Save' })).toHaveProperty('disabled', true)
  fireEvent.change(screen.getByRole('textbox', { name: 'Description' }), {
    target: { value: 'Updated description' },
  })
  await save()
  expect(
    await screen.findByText('Saved Demo server. Refreshing the saved configuration.'),
  ).toBeTruthy()
  expect(screen.queryByText(/Unsaved changes/)).toBeNull()
})
test('card links open saved details and search/status filters do not open an editor', async () => {
  vi.mocked(api.listVirtualServers).mockResolvedValue([
    server,
    { ...server, slug: 'disabled', name: 'Offline server', enabled: false },
  ])
  render(
    <MemoryRouter>
      <VirtualServers />
    </MemoryRouter>,
  )
  const link = await screen.findByRole('link', { name: 'Demo server' })
  expect(link.getAttribute('href')).toBe('/virtual-servers/demo/overview')
  expect(screen.queryByLabelText('Name')).toBeNull()
  fireEvent.change(screen.getByLabelText('Search virtual servers'), {
    target: { value: 'Offline' },
  })
  expect(screen.queryByRole('link', { name: 'Demo server' })).toBeNull()
  expect(screen.getByRole('link', { name: 'Offline server' })).toBeTruthy()
  fireEvent.change(screen.getByLabelText('Virtual server status'), { target: { value: 'enabled' } })
  expect(screen.getByText('No virtual servers match your filters.')).toBeTruthy()
})

test('tool upstream and description filters keep exposed tools and their policies intact', async () => {
  vi.mocked(api.listUpstreams).mockResolvedValue([
    { slug: 'alpha', name: 'Alpha' },
    { slug: 'beta', name: 'Beta' },
  ] as Upstream[])
  vi.mocked(api.listTools).mockImplementation(async (slug) =>
    slug === 'alpha'
      ? [{ name: 'one', description: 'Find customer records' }, { name: 'two' }]
      : [{ name: 'external', description: 'Other tool' }],
  )
  await open()
  fireEvent.change(screen.getByLabelText('Tool upstream'), { target: { value: 'beta' } })
  expect(
    await screen.findByRole('checkbox', { name: 'external', description: 'Other tool' }),
  ).toBeTruthy()
  expect(
    screen.queryByRole('checkbox', { name: 'one', description: 'Find customer records' }),
  ).toBeNull()
  expect((screen.getByLabelText('Alias for alpha/one') as HTMLInputElement).value).toBe('first')
  fireEvent.change(screen.getByLabelText('Tool upstream'), { target: { value: 'alpha' } })
  fireEvent.change(screen.getByLabelText('Filter tools'), { target: { value: 'customer' } })
  expect(
    screen.getByRole('checkbox', { name: 'one', description: 'Find customer records' }),
  ).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Save' })).toHaveProperty('disabled', true)
  fireEvent.change(screen.getByRole('textbox', { name: 'Description' }), {
    target: { value: 'Updated description' },
  })
  const [, body] = await save()
  expect(body).not.toHaveProperty('policy')
})

test('loads full guidance before editing and preserves it on unrelated saves', async () => {
  const guidance = {
    instructions: 'Keep this guide',
    resources: [
      {
        name: 'guide',
        title: 'Guide',
        description: '',
        text: 'Long reference material',
        mimeType: 'text/plain' as const,
        enabled: true,
      },
    ],
    prompts: [],
    toolReferences: [],
  }
  vi.mocked(api.listVirtualServers).mockResolvedValue([{ ...server, hasGuidance: true }])
  vi.mocked(api.getVirtualServer).mockResolvedValue({ ...server, hasGuidance: true, guidance })
  await open()
  expect(api.getVirtualServer).toHaveBeenCalledWith('demo', expect.any(AbortSignal))
  expect(screen.getByRole('button', { name: 'Save' })).toHaveProperty('disabled', true)
  fireEvent.change(screen.getByRole('textbox', { name: 'Description' }), {
    target: { value: 'Updated description' },
  })
  const [, body] = await save()
  expect(body).not.toHaveProperty('guidance')
})

test('a filtered edit and a cross-page move preserve the entire selection and its policies', async () => {
  const tools = Array.from({ length: 85 }, (_, i) => ({
    ...server.tools[0],
    tool: 'tool_' + i,
    alias: 'alias_' + i,
    exposedName: 'alias_' + i,
    descriptionDrift: i === 84,
  }))
  vi.mocked(api.getVirtualServer).mockResolvedValue({
    ...server,
    tools,
    policy: { default: 'allow', tools: { alias_84: 'deny' } },
  })
  render(
    <MemoryRouter>
      <VirtualServerEditor sourceView="capabilities" initialSelection="demo" />
    </MemoryRouter>,
  )
  const search = await screen.findByLabelText('Search exposed tools')
  expect(screen.getAllByRole('button', { name: /^Configure alpha\// })).toHaveLength(20)
  fireEvent.change(screen.getByLabelText('Exposed tool filter'), { target: { value: 'attention' } })
  fireEvent.change(search, { target: { value: 'alias_84' } })
  fireEvent.click(screen.getByRole('button', { name: 'Configure alpha/tool_84' }))
  fireEvent.change(screen.getByLabelText('Alias for alpha/tool_84'), {
    target: { value: 'renamed' },
  })
  expect(screen.getByDisplayValue('renamed')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Clear tool filters' }))
  for (let i = 0; i < 4; i++) fireEvent.click(screen.getByRole('button', { name: 'Next' }))
  fireEvent.change(screen.getByLabelText('Move alpha/tool_84 to position'), {
    target: { value: '0' },
  })
  const [, body] = await save()
  expect(body.tools).toHaveLength(85)
  expect((body.tools as VirtualServer['tools'])[0]).toMatchObject({
    tool: 'tool_84',
    alias: 'renamed',
  })
  expect((body.tools as VirtualServer['tools'])[1]).toMatchObject({ tool: 'tool_0' })
  expect(body.policy).toEqual({ default: 'allow', tools: { renamed: 'deny' } })
})
test('filters cards by project', async () => {
  vi.mocked(api.listVirtualServers).mockResolvedValue([
    { ...server, project: 'billing' },
    { ...server, slug: 'other', name: 'Other', project: 'ops' },
  ])
  render(
    <MemoryRouter>
      <VirtualServers />
    </MemoryRouter>,
  )
  await screen.findByText('Project · billing')
  fireEvent.change(screen.getByLabelText('Project'), { target: { value: 'ops' } })
  expect(screen.queryByText('Project · billing')).toBeNull()
  expect(screen.getByText('Project · ops')).toBeTruthy()
})
test('shortens new names, protects saved aliases and optionally prefixes additions', async () => {
  vi.mocked(api.listTools).mockResolvedValue([
    { name: 'first' },
    { name: 'lookup' },
    { name: 'extra' },
  ])
  await open()
  fireEvent.change(screen.getByLabelText('Tool upstream'), { target: { value: 'alpha' } })
  for (const name of ['first', 'lookup', 'extra']) {
    if (name === 'extra') {
      fireEvent.click(screen.getByText(/Naming options/))
      fireEvent.click(screen.getByLabelText('Add upstream prefix to new tools'))
    }
    fireEvent.click(await screen.findByRole('checkbox', { name }))
  }
  const [, body] = await save()
  expect((body.tools as VirtualServer['tools']).map((t) => t.alias)).toEqual([
    'first',
    'second',
    undefined,
    'lookup',
    undefined,
  ])
})
test('prefixes both new matches until a manual alias resolves the collision', async () => {
  vi.mocked(api.listUpstreams).mockResolvedValue([
    { slug: 'alpha', name: 'Alpha' },
    { slug: 'beta', name: 'Beta' },
  ] as Upstream[])
  vi.mocked(api.listTools).mockResolvedValue([{ name: 'lookup' }])
  await open()
  for (const value of ['alpha', 'beta']) {
    fireEvent.change(screen.getByLabelText('Tool upstream'), { target: { value } })
    fireEvent.click(await screen.findByRole('checkbox', { name: 'lookup' }))
  }
  const row = (slug: string) => screen.getByLabelText('Configure ' + slug + '/lookup')
  expect(row('alpha').textContent).toContain('alpha__lookup')
  expect(row('beta').textContent).toContain('beta__lookup')
  fireEvent.click(row('beta'))
  fireEvent.change(screen.getByLabelText('Alias for beta/lookup'), { target: { value: 'custom' } })
  const [, body] = await save()
  expect((body.tools as VirtualServer['tools']).map((t) => t.alias)).toEqual([
    'first',
    'second',
    'lookup',
    'custom',
  ])
})

test('saves readable metadata before the upstream mapping exists', async () => {
  vi.mocked(api.listUpstreams).mockResolvedValue([
    { slug: 'alpha', kind: 'rest', name: 'Alpha' },
  ] as Upstream[])
  await open()
  fireEvent.click(screen.getByText('Upstream metadata'))
  fireEvent.click(screen.getByRole('button', { name: 'Add upstream' }))
  fireEvent.change(screen.getByLabelText('Field name'), { target: { value: 'channelCode' } })
  fireEvent.change(screen.getByLabelText('Metadata value'), { target: { value: 'MOBILE' } })
  const [, body] = await save()
  expect(body.upstreamMetadata).toEqual({ alpha: { channelCode: 'MOBILE' } })
})

test('keeps matching field names on separate targets and uses mapped field suggestions', async () => {
  vi.mocked(api.getVirtualServer).mockResolvedValue({
    ...server,
    tools: [server.tools[0], { ...server.tools[1], upstream: 'beta' }],
  })
  vi.mocked(api.listUpstreams).mockResolvedValue([
    {
      slug: 'alpha',
      name: 'Alpha',
      kind: 'rest',
      callerContext: {
        enabled: true,
        namespaces: [
          {
            metaKey: 'vmcp/internal',
            fields: [{ name: 'channelCode', header: 'X-Channel', required: true }],
          },
        ],
      },
    },
    { slug: 'beta', name: 'Beta', kind: 'rest' },
  ] as Upstream[])
  await open()
  fireEvent.click(screen.getByText('Upstream metadata'))
  fireEvent.change(screen.getByLabelText('REST upstream'), { target: { value: 'alpha' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add upstream' }))
  fireEvent.click(screen.getByRole('button', { name: 'Add channelCode (required)' }))
  fireEvent.change(screen.getByLabelText('Metadata value'), { target: { value: 'WEB' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add upstream' }))
  expect(screen.queryByLabelText('REST upstream')).toBeNull()
  fireEvent.change(screen.getAllByLabelText('Field name')[1], { target: { value: 'channelCode' } })
  fireEvent.change(screen.getAllByLabelText('Metadata value')[1], { target: { value: 'APP' } })
  const [, body] = await save()
  expect(body.upstreamMetadata).toEqual({
    alpha: { channelCode: 'WEB' },
    beta: { channelCode: 'APP' },
  })
})

function sharedRequirements() {
  vi.mocked(api.listUpstreams).mockResolvedValue([])
  vi.mocked(api.metadataRequirements).mockResolvedValue({
    items: [
      {
        target: 'ledger',
        fields: [
          { name: 'channel', required: true },
          { name: 'memo', required: false },
        ],
      },
    ],
  })
}
test('shared tools discover required and optional dependency fields without provider access', async () => {
  sharedRequirements()
  await open()
  fireEvent.click(screen.getByText('Upstream metadata'))
  await screen.findByDisplayValue('channel')
  expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true)
  fireEvent.change(screen.getByLabelText('Metadata value'), { target: { value: 'APP' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add memo' }))
  fireEvent.change(screen.getAllByLabelText('Metadata value')[1], { target: { value: 'demo' } })
  const [, body] = await save()
  expect(body.upstreamMetadata).toEqual({ ledger: { channel: 'APP', memo: 'demo' } })
})
test('untouched required placeholders do not become metadata on disabled drafts', async () => {
  sharedRequirements()
  vi.mocked(api.getVirtualServer).mockResolvedValue({ ...server, enabled: false })
  await open()
  fireEvent.click(screen.getByText('Upstream metadata'))
  await screen.findByDisplayValue('channel')
  fireEvent.change(screen.getByLabelText('Alias for alpha/one'), { target: { value: 'renamed' } })
  const [, body] = await save()
  expect(body.upstreamMetadata ?? {}).toEqual({})
})
test('only removing the last reference prompts to drop shared dependency values', async () => {
  sharedRequirements()
  vi.mocked(api.getVirtualServer).mockResolvedValue({
    ...server,
    upstreamMetadata: { ledger: { channel: 'APP' } },
  })
  await open()
  fireEvent.click(screen.getByText('Upstream metadata'))
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  await screen.findByRole('button', { name: 'Add memo' })
  fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0])
  await waitFor(() => expect(screen.queryByLabelText('Alias for alpha/one')).toBeNull())
  expect(screen.getByDisplayValue('APP')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining('ledger'))
  expect(screen.getByDisplayValue('APP')).toBeTruthy()
})

test('catalog searches shared descriptions without requesting private tool lists', async () => {
  vi.mocked(api.toolCatalog).mockResolvedValue([
    { upstream: 'cards', name: 'balance', description: 'Available credit', ownerTeam: 'retail' },
    { upstream: 'alpha', name: 'one', description: 'Find customers', ownerTeam: 'operations' },
  ])
  render(
    <MemoryRouter>
      <VirtualServerEditor sourceView="capabilities" initialSelection="demo" />
    </MemoryRouter>,
  )
  await screen.findByLabelText('Configure alpha/one')
  fireEvent.change(screen.getByLabelText('Filter tools'), { target: { value: 'credit' } })
  fireEvent.click(await screen.findByRole('checkbox', { name: 'balance' }))
  const configure = screen.getByLabelText('Configure cards/balance')
  expect(configure.getAttribute('aria-expanded')).toBe('false')
  fireEvent.click(configure)
  expect(screen.getAllByText('Available credit').length).toBeGreaterThan(1)
  fireEvent.change(screen.getByLabelText('Filter tools'), { target: { value: 'customers' } })
  expect(screen.getAllByRole('checkbox', { name: 'one' })).toHaveLength(1)
  expect(api.listTools).not.toHaveBeenCalled()
  expect(api.toolCatalog).toHaveBeenCalledTimes(1)
})

test('bulk removal confirms once and only clears metadata and policy for filtered tools', async () => {
  // Both targets are known REST upstreams, so beta cannot depend on alpha.
  vi.mocked(api.listUpstreams).mockResolvedValue([
    { slug: 'alpha', name: 'Alpha', kind: 'rest' },
    { slug: 'beta', name: 'Beta', kind: 'rest' },
  ] as Upstream[])
  const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValue(true)
  vi.mocked(api.getVirtualServer).mockResolvedValue({
    ...server,
    tools: [
      ...server.tools,
      { ...server.tools[0], upstream: 'beta', alias: 'other', exposedName: 'other' },
    ],
    upstreamMetadata: { alpha: { channel: 'WEB' }, beta: { channel: 'APP' } },
  })
  await open()
  fireEvent.change(screen.getByLabelText('Exposed tool upstream'), { target: { value: 'alpha' } })
  const remove = screen.getByRole('button', { name: 'Remove matching tools (2)' })
  fireEvent.click(remove)
  await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1))
  expect(confirm.mock.calls[0][0]).toContain('alpha')
  expect(screen.getByLabelText('Configure alpha/one')).toBeTruthy()
  fireEvent.click(remove)
  await waitFor(() => expect(screen.queryByLabelText('Configure alpha/one')).toBeNull())
  expect(confirm).toHaveBeenCalledTimes(2)
  const [, body] = await save()
  expect(body.tools).toHaveLength(1)
  expect(body.upstreamMetadata).toEqual({ beta: { channel: 'APP' } })
  expect(body.policy).toEqual({ default: 'allow', tools: {} })
})

test('bulk removal keeps edited manual fields when the remaining shared dependency is unknown', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
  vi.mocked(api.getVirtualServer).mockResolvedValue({
    ...server,
    tools: [
      ...server.tools,
      { ...server.tools[0], upstream: 'beta', alias: 'other', exposedName: 'other' },
    ],
    upstreamMetadata: { alpha: { channel: 'WEB' } },
  })
  await open()
  fireEvent.click(screen.getByText('Upstream metadata'))
  fireEvent.change(screen.getByDisplayValue('WEB'), { target: { value: 'APP' } })
  fireEvent.change(screen.getByLabelText('Exposed tool upstream'), { target: { value: 'alpha' } })
  fireEvent.click(screen.getByRole('button', { name: 'Remove matching tools (2)' }))
  await waitFor(() => expect(screen.queryByLabelText('Configure alpha/one')).toBeNull())
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(confirm.mock.calls[0][0]).not.toContain('Remove metadata')
  const [, body] = await save()
  expect(body.tools).toHaveLength(1)
  expect(body.upstreamMetadata).toEqual({ alpha: { channel: 'APP' } })
})
