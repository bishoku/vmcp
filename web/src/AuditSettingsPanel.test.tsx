import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { render } from './test-utils'
import { api, type AuditSettings } from './api'
import AuditSettingsPanel from './AuditSettingsPanel'
const settings: AuditSettings = {
  mode: 'strict',
  retentionDays: 7,
  maxPayloadBytes: 65536,
  revision: 3,
  scopes: { virtual: { request: true, response: true } },
  rules: [{ name: 'email', pattern: 'example' }],
  virtualServers: { support: [{ name: 'customer', pattern: 'CUST-[0-9]+' }] },
  upstreams: { crm: [{ name: 'employee', pattern: 'EMP-[0-9]+' }] },
  exportPayloads: {},
}
beforeEach(() => {
  vi.spyOn(api, 'localAuditSettings').mockImplementation(async (path) => ({
    revision: 3,
    rules: structuredClone(
      path.includes('/support/') ? settings.virtualServers.support : settings.upstreams.crm,
    ),
  }))
  vi.spyOn(api, 'auditSettings').mockResolvedValue(structuredClone(settings))
  vi.spyOn(api, 'listVirtualServers').mockResolvedValue([])
  vi.spyOn(api, 'listUpstreams').mockResolvedValue([])
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})
test('local helper submits only own unsaved rules and samples without downloading global settings', async () => {
  const preview = vi.spyOn(api, 'previewLocalAudit').mockResolvedValue({
    state: 'redacted',
    content: { text: '[REDACTED]' },
    originalBytes: 30,
    storedBytes: 20,
    redactions: 1,
    revision: 3,
    matches: [{ source: 'global', name: 'email', count: 1 }],
  })
  const save = vi.spyOn(api, 'saveAuditSettings')
  render(<AuditSettingsPanel scope="virtual" slug="support" />)
  await screen.findByDisplayValue('CUST-[0-9]+')
  fireEvent.change(screen.getByLabelText('Audit rule 1 regex'), {
    target: { value: 'CUST-[A-Z]+' },
  })
  fireEvent.click(screen.getByText('Test request / response audit payload'))
  fireEvent.click(screen.getByRole('button', { name: 'Preview audit payloads' }))
  await waitFor(() => expect(preview).toHaveBeenCalledTimes(2))
  for (const [path, body] of preview.mock.calls) {
    expect(path).toBe('/virtual-servers/support/audit-settings')
    expect(body.rules[0].pattern).toBe('CUST-[A-Z]+')
    expect(body).not.toHaveProperty('settings')
  }
  expect(preview.mock.calls.map(([, b]) => b.direction)).toEqual(['request', 'response'])
  expect(save).not.toHaveBeenCalled()
  expect(api.auditSettings).not.toHaveBeenCalled()
  expect(api.listUpstreams).not.toHaveBeenCalled()
  expect(api.listVirtualServers).not.toHaveBeenCalled()
})
test('save conflicts keep the unsaved global policy', async () => {
  vi.spyOn(api, 'saveAuditSettings').mockRejectedValue(
    new Error('Reload audit settings before saving'),
  )
  render(<AuditSettingsPanel />)
  await screen.findByLabelText('Audit mode')
  fireEvent.change(screen.getByLabelText('Audit mode'), { target: { value: 'relax' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save audit settings' }))
  await screen.findByText('Reload audit settings before saving')
  expect((screen.getByLabelText('Audit mode') as HTMLSelectElement).value).toBe('relax')
})
test('sample JSON errors do not call the preview API', async () => {
  const preview = vi.spyOn(api, 'previewLocalAudit')
  render(<AuditSettingsPanel scope="upstream" slug="crm" />)
  await screen.findByDisplayValue('EMP-[0-9]+')
  fireEvent.click(screen.getByText('Test request / response audit payload'))
  fireEvent.change(screen.getByLabelText('Example audit response'), {
    target: { value: 'invalid JSON' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Preview audit payloads' }))
  await waitFor(() => expect(within(screen.getByRole('alert')).getByText(/JSON/)).toBeTruthy())
  expect(preview).not.toHaveBeenCalled()
})

test('Omni capture and bounded discovery details save independently of model payload capture', async () => {
  const save = vi.spyOn(api, 'saveAuditSettings').mockImplementation(async (s) => s)
  render(<AuditSettingsPanel />)
  await screen.findByLabelText('Audit mode')
  fireEvent.click(screen.getByRole('button', { name: 'Payload capture' }))
  fireEvent.click(screen.getByRole('checkbox', { name: 'Omni MCP calls request capture' }))
  fireEvent.click(
    screen.getByRole('checkbox', { name: 'Omni discovery pipeline response capture' }),
  )
  fireEvent.click(screen.getByRole('button', { name: 'Omni diagnostics' }))
  fireEvent.click(screen.getByLabelText('Include candidate identities, rankings and scores'))
  fireEvent.click(
    screen.getByLabelText(
      'Include unauthorized candidate samples (administrator payload access only)',
    ),
  )
  fireEvent.change(screen.getByLabelText('Maximum Omni candidate samples'), {
    target: { value: '50' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save audit settings' }))
  await waitFor(() => expect(save).toHaveBeenCalledOnce())
  const draft = save.mock.calls[0][0]
  expect(draft.scopes.omni.request).toBe(true)
  expect(draft.scopes.omni_diagnostics.response).toBe(true)
  expect(draft.scopes.omni_embedding?.response ?? false).toBe(false)
  expect(draft.omni).toEqual({ candidates: true, includeDenied: true, maxCandidates: 50 })
})

test('regex editor applies a tested zero-match draft only to the pattern field', async () => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function () {
    this.open = false
  }
  try {
    const preview = vi
      .spyOn(api, 'previewRegex')
      .mockResolvedValue({ parts: [], count: 0, masked: '' })
    const save = vi.spyOn(api, 'saveAuditSettings')
    render(<AuditSettingsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: 'Masking rules' }))
    const field = (await screen.findByLabelText('Audit rule 1 regex')) as HTMLInputElement
    const open = screen.getByRole('button', { name: 'Edit and test' })
    fireEvent.click(open)
    fireEvent.change(within(screen.getByRole('dialog')).getByLabelText('RE2 pattern'), {
      target: { value: 'TEST' },
    })
    fireEvent.click(screen.getByText('Cancel', { selector: 'button' }))
    expect(field.value).toBe('example')
    fireEvent.click(open)
    fireEvent.change(within(screen.getByRole('dialog')).getByLabelText('RE2 pattern'), {
      target: { value: 'TEST' },
    })
    fireEvent.click(screen.getByText('Test pattern'))
    await screen.findByText('0 matches')
    expect(preview).toHaveBeenCalledWith('audit', 'email', 'TEST', '', expect.any(AbortSignal))
    expect(field.value).toBe('example')
    fireEvent.click(screen.getByText('Use pattern'))
    expect(field.value).toBe('TEST')
    expect(save).not.toHaveBeenCalled()
  } finally {
    cleanup()
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'close')
  }
})

test('one draft spans sections, loads preview context on demand and discards only on confirmation', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
  render(<AuditSettingsPanel />)
  fireEvent.change(await screen.findByLabelText('Payload retention days'), {
    target: { value: '30' },
  })
  const select = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
  select('Masking rules')
  fireEvent.change(screen.getByLabelText('Audit rule 1 name'), { target: { value: 'changed' } })
  expect(screen.getByText(/Unsaved · Storage & durability, Masking rules/)).toBeTruthy()
  expect(api.listUpstreams).not.toHaveBeenCalled()
  select('Test current draft')
  await waitFor(() => expect(api.listUpstreams).toHaveBeenCalledOnce())
  fireEvent.change(screen.getByLabelText('Example audit response'), { target: { value: 'bad' } })
  select('Preview audit payloads')
  await screen.findByText(/Response JSON is invalid/)
  select('Masking rules')
  select('Discard changes')
  expect(screen.getByDisplayValue('changed')).toBeTruthy()
  select('Discard changes')
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(await screen.findByDisplayValue('email')).toBeTruthy()
  select('Storage & durability')
  expect(screen.getByDisplayValue('7')).toBeTruthy()
  expect(api.auditSettings).toHaveBeenCalledOnce()
})
