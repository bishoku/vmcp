import { accessFixture, ids } from '../authorization/fixtures'
import * as permissions from '../configuration-access'
import { RoleContext } from '../interaction'
import { render as renderWithProviders } from '../test-utils'
import { MemoryRouter } from 'react-router-dom'
import type { ReactNode } from 'react'
const render = (ui: ReactNode, path = '/settings/tokens') =>
  renderWithProviders(<MemoryRouter initialEntries={[path]}>{ui}</MemoryRouter>)
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { api, ApiError, type AdminToken } from '../api'
import Settings from './Settings'

beforeEach(() => {
  vi.spyOn(api, 'admissionSettings').mockResolvedValue({
    revision: 1,
    total: 1024,
    perServer: 128,
    perPrincipal: 16,
  })
  vi.spyOn(api, 'auditSettings').mockResolvedValue({
    mode: '',
    retentionDays: 7,
    maxPayloadBytes: 65536,
    revision: 1,
    scopes: {},
    rules: [],
    virtualServers: {},
    upstreams: {},
    exportPayloads: {},
  })

  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
    configurable: true,
    value: function (this: HTMLDialogElement) {
      this.open = true
    },
  })
  Object.defineProperty(HTMLDialogElement.prototype, 'close', {
    configurable: true,
    value: function (this: HTMLDialogElement) {
      this.open = false
    },
  })
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'close')
})

test('viewers can download both specifications using the authenticated API', async () => {
  vi.spyOn(api, 'listAdminTokens').mockResolvedValue([])
  vi.spyOn(api, 'info').mockResolvedValue({ version: 'test', configRevision: 1 })
  const download = vi.spyOn(api, 'downloadOpenAPI').mockResolvedValue(new Blob(['spec']))
  const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:spec')
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  render(
    <RoleContext.Provider value="viewer">
      <Settings role="viewer" />
    </RoleContext.Provider>,
    '/settings/gateway',
  )
  fireEvent.click(await screen.findByRole('button', { name: 'Download OpenAPI JSON' }))
  await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(
      (screen.getByRole('button', { name: 'Download OpenAPI YAML' }) as HTMLButtonElement).disabled,
    ).toBe(false),
  )
  fireEvent.click(screen.getByRole('button', { name: 'Download OpenAPI YAML' }))
  await waitFor(() => expect(download.mock.calls).toEqual([['json'], ['yaml']]))
})

const token: AdminToken = {
  slug: 'pipeline',
  version: 4,
  description: 'Build pipeline',
  scope: 'read',
  tokenPrefix: 'vmcp_admin_',
  expiresAt: null,
  revokedAt: null,
  lastUsedAt: null,
  status: 'active',
  createdAt: '2026-01-01T00:00:00Z',
}
function setupTokens() {
  vi.spyOn(api, 'accessRoles').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'accessPermissions').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'listAdminTokens').mockResolvedValue([
    token,
    { ...token, slug: 'expired-admin', scope: 'admin', expiresAt: '2020-01-01T00:00:00Z' },
  ])
  vi.spyOn(api, 'info').mockResolvedValue({
    version: 'test',
    configRevision: 0,
    tenantId: 'test-tenant',
  })
}

test.each(['viewer', 'editor'] as const)(
  '%s can inspect token metadata without admin mutations',
  async (role) => {
    setupTokens()
    render(
      <RoleContext.Provider value={role}>
        <Settings role={role} />
      </RoleContext.Provider>,
    )
    fireEvent.click(await screen.findByRole('button', { name: 'pipeline' }))
    const detail = screen.getByRole('dialog', { name: 'pipeline' })
    expect(within(detail).getByText('vmcp_admin_…')).toBeTruthy()
    expect(within(detail).getByRole('region', { name: 'Token metadata' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'New token' })).toBeNull()
    for (const button of screen.queryAllByRole('button', { name: 'Rotate' }))
      expect((button as HTMLButtonElement).disabled).toBe(true)
    for (const button of screen.queryAllByRole('button', { name: 'Revoke' }))
      expect((button as HTMLButtonElement).disabled).toBe(true)
    for (const button of screen.queryAllByRole('button', { name: 'Delete' }))
      expect((button as HTMLButtonElement).disabled).toBe(true)
  },
)

test('token scope and expiry filters combine without loading gateway metadata', async () => {
  setupTokens()
  render(<Settings role="admin" />)
  await screen.findByRole('button', { name: 'pipeline' })
  fireEvent.change(screen.getByLabelText('Admin token scope'), { target: { value: 'admin' } })
  fireEvent.change(screen.getByLabelText('Admin token status'), { target: { value: 'expired' } })
  expect(screen.getByRole('button', { name: 'expired-admin' })).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'pipeline' })).toBeNull()
  expect(api.info).not.toHaveBeenCalled()
  fireEvent.change(screen.getByLabelText('Search admin tokens'), { target: { value: 'no match' } })
  expect(screen.getByText('No matching admin tokens')).toBeTruthy()
})

test('token creation defaults to read scope, converts local expiry and shows the secret once', async () => {
  setupTokens()
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const create = vi
    .spyOn(api, 'createAdminToken')
    .mockResolvedValue({ ...token, slug: 'new-token', token: 'created-secret' })
  render(<Settings role="admin" />)
  await screen.findByRole('button', { name: 'pipeline' })
  fireEvent.click(screen.getByRole('button', { name: 'New token' }))
  expect((screen.getByLabelText('Access level') as HTMLSelectElement).value).toBe('read')
  fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'New Token' } })
  fireEvent.change(screen.getByLabelText('Expires at'), { target: { value: '2027-04-05T06:07' } })
  fireEvent.click(screen.getByRole('button', { name: 'Create' }))
  const secret = await screen.findByRole('dialog', { name: 'Admin token created' })
  expect(create).toHaveBeenCalledWith(
    expect.objectContaining({
      slug: 'new-token',
      scope: 'read',
      expiresAt: new Date('2027-04-05T06:07').toISOString(),
    }),
  )
  expect(within(secret).getByText('created-secret')).toBeTruthy()
  fireEvent.click(within(secret).getByRole('button', { name: 'I have saved it' }))
  expect(screen.queryByText('created-secret')).toBeNull()
})

test('rotation requires confirmation and retains the token version precondition', async () => {
  setupTokens()
  const rotate = vi
    .spyOn(api, 'rotateAdminToken')
    .mockResolvedValue({ ...token, token: 'rotated-secret' })
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  render(<Settings role="admin" />)
  await screen.findByRole('button', { name: 'pipeline' })
  const row = screen
    .getByRole('table', { name: 'Configured admin API tokens' })
    .querySelector('tbody tr')!
  fireEvent.click(within(row as HTMLElement).getByRole('button', { name: 'Rotate' }))
  expect(rotate).not.toHaveBeenCalled()
  confirm.mockReturnValue(true)
  fireEvent.click(within(row as HTMLElement).getByRole('button', { name: 'Rotate' }))
  await screen.findByRole('dialog', { name: 'Token rotated' })
  expect(rotate).toHaveBeenCalledWith('pipeline', 4)
})

test('creation errors retain the form instead of displaying a secret', async () => {
  setupTokens()
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  vi.spyOn(api, 'createAdminToken').mockRejectedValue(new ApiError(422, 'Name already exists'))
  render(<Settings role="admin" />)
  await screen.findByRole('button', { name: 'pipeline' })
  fireEvent.click(screen.getByRole('button', { name: 'New token' }))
  fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'duplicate' } })
  fireEvent.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() =>
    expect(screen.getByRole('alert').textContent).toContain('Name already exists'),
  )
  expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('duplicate')
  expect(screen.queryByRole('dialog', { name: 'Admin token created' })).toBeNull()
})

test('only permitted sections are listed and denied deep links never load credentials', async () => {
  setupTokens()
  vi.spyOn(permissions, 'useConfigurationChecks').mockImplementation((checks) => ({
    ready: true,
    allowed: checks.map((c) => c.path === '/admission-settings'),
  }))
  const hub = render(<Settings role="custom" />, '/settings')
  expect(await screen.findByRole('link', { name: 'Runtime protection' })).toBeTruthy()
  expect(screen.queryByRole('link', { name: 'Admin API tokens' })).toBeNull()
  expect(api.admissionSettings).not.toHaveBeenCalled()
  hub.unmount()
  render(<Settings role="custom" />)
  expect(await screen.findByText('Configuration access denied')).toBeTruthy()
  expect(api.listAdminTokens).not.toHaveBeenCalled()
})

test('two existing roles share one selected upstream without direct grants', async () => {
  setupTokens()
  vi.mocked(api.accessRoles).mockResolvedValue({ items: accessFixture.roles })
  vi.mocked(api.accessPermissions).mockResolvedValue({ items: accessFixture.permissions })
  vi.spyOn(api, 'accessScopes').mockResolvedValue({
    items: [{ id: ids.resource, slug: 'crm', name: 'CRM' }],
  })
  const create = vi.spyOn(api, 'createAdminToken').mockResolvedValue({ ...token, token: 'once' })
  render(<Settings role="admin" />)
  await screen.findByRole('button', { name: 'pipeline' })
  fireEvent.click(screen.getByRole('button', { name: 'New token' }))
  fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'deploy' } })
  fireEvent.click(await screen.findByText('Add assignment'))
  fireEvent.click(screen.getByLabelText('Observer'))
  fireEvent.click(screen.getByLabelText('Request reader'))
  fireEvent.click(screen.getByLabelText('control'))
  fireEvent.change(screen.getByLabelText('Assignment scope'), { target: { value: 'upstream' } })
  fireEvent.change(await screen.findByLabelText('Resource'), { target: { value: ids.resource } })
  fireEvent.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() =>
    expect(create).toHaveBeenCalledWith(
      expect.objectContaining({
        assignments: [
          {
            roleIds: [ids.observer, ids.custom],
            scope: { kind: 'upstream', id: ids.resource },
            captureScopes: ['control'],
            enabled: true,
          },
        ],
        roleVersions: { [ids.observer]: 1, [ids.custom]: 1 },
      }),
    ),
  )
})

test('removing the last assignment requires confirmation and uses the snapshot ETag', async () => {
  setupTokens()
  vi.mocked(api.accessRoles).mockResolvedValue({ items: accessFixture.roles })
  vi.mocked(api.accessPermissions).mockResolvedValue({ items: accessFixture.permissions })
  vi.spyOn(api, 'tokenAssignments').mockResolvedValue({
    items: [
      {
        id: ids.assignment,
        version: 3,
        roleIds: [ids.observer],
        principal: { kind: 'control_token', id: ids.token },
        scope: { kind: 'tenant' },
        captureScopes: [],
        enabled: true,
      },
    ],
    etag: 'first',
  })
  const edit = vi
    .spyOn(api, 'editTokenAssignments')
    .mockResolvedValue({ items: [], etag: 'second' })
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  render(<Settings role="admin" />)
  fireEvent.click(await screen.findByRole('button', { name: 'pipeline' }))
  fireEvent.click(await screen.findByText('Edit access'))
  fireEvent.click(screen.getByText('Remove'))
  fireEvent.click(screen.getByText('Save access'))
  expect(confirm).toHaveBeenCalled()
  expect(edit).not.toHaveBeenCalled()
  confirm.mockReturnValue(true)
  fireEvent.click(screen.getByText('Save access'))
  await waitFor(() =>
    expect(edit).toHaveBeenCalledWith(
      'pipeline',
      { remove: [{ id: ids.assignment, version: 3 }], add: [], update: [], roleVersions: {} },
      'first',
    ),
  )
})

test('only administrators can edit named role access for management MCP', async () => {
  const read = vi.spyOn(api, 'managementMCP').mockResolvedValue({
    enabled: false,
    roles: [{ id: 'r', name: 'Reader' }],
    version: 3,
    grants: { r: ['inspect'] },
  })
  const save = vi.spyOn(api, 'saveManagementMCP').mockResolvedValue()
  const path = '/settings/management-mcp'
  const viewer = render(<Settings role="viewer" />, path)
  await screen.findByText('Settings unavailable')
  expect(read).not.toHaveBeenCalled()
  viewer.unmount()
  render(<Settings role="admin" />, path)
  fireEvent.click(await screen.findByLabelText('Reader search'))
  fireEvent.click(screen.getByRole('button', { name: 'Save access' }))
  await waitFor(() => expect(save).toHaveBeenCalledWith({ r: ['inspect', 'search'] }, 3))
})
