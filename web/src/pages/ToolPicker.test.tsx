import { fireEvent, render, screen, cleanup } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import ToolPicker from './ToolPicker'
import type { ToolSelection } from '../api'

beforeEach(() =>
  vi.stubGlobal(
    'matchMedia',
    vi.fn(() => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() })),
  ),
)
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
const tools = Array.from({ length: 60 }, (_, i) => ({
  name: `tool-${i}`,
  description: i < 3 ? 'Customer lookup' : 'Other operation',
}))
function Picker() {
  const [selected, setSelected] = useState<ToolSelection[]>([{ upstream: 'alpha', tool: 'tool-0' }])
  return (
    <>
      <p data-testid="selected">{selected.length}</p>
      <ToolPicker
        groups={[
          { slug: 'alpha', name: 'Alpha', team: 'mine', shared: false, count: 60, tools },
          {
            slug: 'shared',
            name: 'shared',
            team: 'other',
            shared: true,
            count: 1,
            tools: [{ name: 'shared-lookup', description: 'Customer lookup' }],
          },
          { slug: 'later', name: 'Later', shared: false, count: 12, tools: [] },
        ]}
        onBrowse={() => {}}
        onRemove={(items) =>
          setSelected((prev) =>
            prev.filter((t) => !items.some((i) => i.upstream === t.upstream && i.tool === t.tool)),
          )
        }
        selected={selected}
        disabled={false}
        loading={false}
        onAdd={(items) => setSelected((previous) => [...previous, ...items])}
      />
    </>
  )
}
test('starts grouped, preserves unloaded counts and adds beyond the visible page', () => {
  render(<Picker />)
  expect(screen.getByRole('option', { name: 'Later · 12 tools' })).toBeTruthy()
  expect(screen.queryByRole('checkbox', { name: 'tool-0' })).toBeNull()
  fireEvent.change(screen.getByLabelText('Tool upstream'), { target: { value: 'alpha' } })
  expect(screen.getByRole('checkbox', { name: 'tool-24' })).toBeTruthy()
  expect(screen.queryByRole('checkbox', { name: 'tool-25' })).toBeNull()
  fireEvent.click(screen.getByText('Show 25 more tools'))
  expect(screen.getByRole('checkbox', { name: 'tool-25' })).toBeTruthy()
  fireEvent.click(screen.getByText('Add all 59 remaining tools'))
  expect(screen.getByTestId('selected').textContent).toBe('60')
  expect(screen.getByText('All matching tools are already selected.')).toBeTruthy()
})
test('search covers both sources and selection toggles work in each group', () => {
  render(<Picker />)
  fireEvent.change(screen.getByLabelText('Filter tools'), { target: { value: 'customer' } })
  fireEvent.click(screen.getByText('Add 2 matching tools'))
  expect(screen.getByTestId('selected').textContent).toBe('3')
  fireEvent.click(screen.getByRole('checkbox', { name: 'shared-lookup' }))
  fireEvent.click(screen.getByRole('checkbox', { name: 'tool-0' }))
  expect(screen.getByTestId('selected').textContent).toBe('3')
  fireEvent.change(screen.getByLabelText('Tool source'), { target: { value: 'shared' } })
  expect(screen.queryByRole('checkbox', { name: 'tool-0' })).toBeNull()
  fireEvent.change(screen.getByLabelText('Tool team'), { target: { value: 'mine' } })
  expect(screen.getByText(/No matching tools/)).toBeTruthy()
  fireEvent.click(screen.getByText('Clear picker filters'))
  expect(screen.getByRole('option', { name: 'shared · 1 tool' })).toBeTruthy()
})
