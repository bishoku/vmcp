import { useState } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test } from 'vitest'
import ConfirmationProvider from '../ConfirmationProvider'
import CallerContextEditor from './CallerContextEditor'
import type { CallerContextConfig } from '../api'
beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function () {
    this.open = false
  }
})
afterEach(() => {
  cleanup()
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'close')
})
function Draft({ kind = 'rest' }: { kind?: 'rest' | 'mcp' }) {
  const [value, setValue] = useState<CallerContextConfig>({
    enabled: false,
    namespaces: [{ metaKey: 'bank/context', fields: [] }],
  })
  return (
    <ConfirmationProvider>
      <CallerContextEditor value={value} kind={kind} onChange={setValue} />
      <output data-testid="config">{JSON.stringify(value)}</output>
    </ConfirmationProvider>
  )
}
test('configures REST metadata headers and persists field options in draft', async () => {
  render(<Draft />)
  fireEvent.click(screen.getByLabelText('Forward caller context'))
  fireEvent.click(screen.getByText('Configure fields (0)'))
  fireEvent.click(screen.getByRole('button', { name: 'Add context field' }))
  fireEvent.change(screen.getByLabelText('Context field 1'), { target: { value: 'token' } })
  fireEvent.change(screen.getByLabelText('Context header 1'), {
    target: { value: 'Authorization' },
  })
  fireEvent.click(screen.getByLabelText('Bearer prefix for field 1'))
  fireEvent.click(screen.getByLabelText('Require context field 1'))
  expect(JSON.parse(screen.getByTestId('config').textContent!).namespaces[0].fields).toEqual([])
  fireEvent.click(screen.getByText('Use fields'))
  expect(JSON.parse(screen.getByTestId('config').textContent!)).toEqual({
    enabled: true,
    namespaces: [
      {
        metaKey: 'bank/context',
        fields: [{ name: 'token', header: 'Authorization', bearer: true, required: true }],
      },
    ],
  })
  fireEvent.click(screen.getByText('Configure fields (1)'))
  const remove = screen.getByRole('button', { name: 'Remove context field 1' })
  fireEvent.click(remove)
  expect(screen.getByText('Remove context field?')).toBeTruthy()
  fireEvent.click(screen.getByTestId('cancel-action'))
  expect(remove.isConnected).toBe(true)
  fireEvent.click(remove)
  fireEvent.click(screen.getByRole('button', { name: 'Remove field' }))
  await waitFor(() => expect(screen.queryByLabelText('Context field 1')).toBeNull())
  fireEvent.click(screen.getByText('Use fields'))
  expect(JSON.parse(screen.getByTestId('config').textContent!).namespaces[0].fields).toEqual([])
})
test('MCP has metadata field selection without HTTP mapping', () => {
  render(<Draft kind="mcp" />)
  fireEvent.click(screen.getByLabelText('Forward caller context'))
  fireEvent.click(screen.getByText('Configure fields (0)'))
  fireEvent.click(screen.getByRole('button', { name: 'Add context field' }))
  expect(screen.getByLabelText('Context field 1')).toBeTruthy()
  expect(screen.queryByLabelText('Context header 1')).toBeNull()
  expect(screen.queryByLabelText('Bearer prefix for field 1')).toBeNull()
  fireEvent.click(screen.getByText('Cancel'))
  expect(screen.getByText('Configure fields (0)')).toBeTruthy()
})
test('read-only settings cannot be changed', () => {
  render(
    <CallerContextEditor
      kind="rest"
      value={{
        enabled: true,
        namespaces: [
          { metaKey: 'bank/context', fields: [{ name: 'token', header: 'Authorization' }] },
        ],
      }}
    />,
  )
  expect(screen.getByLabelText('Metadata namespace').closest('fieldset')?.disabled).toBe(true)
})

test('groups survive the global switch and can be removed independently', async () => {
  render(<Draft />)
  const toggle = screen.getByLabelText('Forward caller context')
  fireEvent.click(toggle)
  fireEvent.click(screen.getByText('Add namespace'))
  fireEvent.change(screen.getByLabelText('Metadata namespace 2'), {
    target: { value: 'com.acme/user' },
  })
  fireEvent.click(toggle)
  fireEvent.click(toggle)
  const remove = screen.getByRole('button', { name: 'Remove namespace 1' })
  fireEvent.click(remove)
  expect(screen.getByText('Remove namespace?')).toBeTruthy()
  fireEvent.click(screen.getByTestId('cancel-action'))
  expect(remove.isConnected).toBe(true)
  fireEvent.click(remove)
  fireEvent.click(screen.getByRole('button', { name: 'Remove namespace' }))
  await waitFor(() => expect(screen.queryByText('Remove namespace?')).toBeNull())
  expect(JSON.parse(screen.getByTestId('config').textContent!).namespaces).toEqual([
    { metaKey: 'com.acme/user', fields: [] },
  ])
})

test('adds one virtual server namespace and preserves client mappings', () => {
  render(<Draft />)
  fireEvent.click(screen.getByText('Add virtual server metadata'))
  expect(JSON.parse(screen.getByTestId('config').textContent!)).toEqual({
    enabled: true,
    namespaces: [
      { metaKey: 'bank/context', fields: [] },
      { metaKey: 'vmcp/internal', fields: [] },
    ],
  })
  expect(screen.queryByText('Add virtual server metadata')).toBeNull()
})
